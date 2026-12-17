package ingest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Dmetrikx/necrolog/internal/notify"
	"github.com/Dmetrikx/necrolog/internal/rcon"
	sqlitedb "github.com/Dmetrikx/necrolog/internal/repository/sqlite"
)

// staleSessionAge is how long an unclosed session may sit before it's assumed
// the disconnect was never observed (server crash, missed log line). Without
// this, one lost disconnect accrues playtime forever.
const staleSessionAge = 12 * time.Hour

// RCONPoller keeps live server state up to date.
//
// It is the source of truth for "is the server up" and "who is online right
// now". Session history comes primarily from the logs, but the poller closes
// the loop for players who are online between log syncs.
type RCONPoller struct {
	client    *rcon.Client
	store     *Store
	logger    *slog.Logger
	downAfter int
}

func NewRCONPoller(client *rcon.Client, store *Store, downAfter int, logger *slog.Logger) *RCONPoller {
	return &RCONPoller{client: client, store: store, downAfter: downAfter, logger: logger}
}

// Poll queries the server once and records what it found.
//
// A failed dial is not an error to swallow — it is the observation that the
// server is down, and it gets its own row in server_pings. Poll therefore
// returns nil for an unreachable server; only a database failure is a job
// failure.
func (p *RCONPoller) Poll(ctx context.Context) error {
	runID, err := p.store.startRun(ctx, SourceRCON, "schedule")
	if err != nil {
		return err
	}

	players, latency, queryErr := p.client.Players(ctx)
	now := time.Now()

	applied, err := p.apply(ctx, now, players, latency, queryErr)
	if err != nil {
		_ = p.store.finishRun(ctx, runID, 0, err)
		return err
	}

	// The run itself succeeded even when the server was unreachable — we
	// successfully learned that it is down.
	return p.store.finishRun(ctx, runID, applied, nil)
}

func (p *RCONPoller) apply(
	ctx context.Context,
	now time.Time,
	players []rcon.Player,
	latency time.Duration,
	queryErr error,
) (int, error) {
	nowMs := now.UnixMilli()
	online := queryErr == nil
	applied := 0

	err := p.store.tx(ctx, func(q *sqlitedb.Queries, tx *sql.Tx) error {
		errMsg := ""
		if queryErr != nil {
			errMsg = truncate(queryErr.Error(), 500)
		}
		trackedCount := 0
		for _, player := range players {
			if !p.store.excludedPlayers[PlayerID(player.Name)] {
				trackedCount++
			}
		}
		if err := q.InsertServerPing(ctx, sqlitedb.InsertServerPingParams{
			Ts:          nowMs,
			Online:      boolInt(online),
			PlayerCount: int64(trackedCount),
			LatencyMs:   sql.NullInt64{Int64: latency.Milliseconds(), Valid: online},
			Error:       errMsg,
		}); err != nil {
			return fmt.Errorf("insert ping: %w", err)
		}

		if !online {
			// Nobody is online if we cannot reach the server. Leaving the
			// flags set would show a roster of "online" players indefinitely.
			if err := q.ClearAllOnline(ctx); err != nil {
				return fmt.Errorf("clear online: %w", err)
			}
			return p.checkHealth(ctx, q, tx, now, false)
		}

		seen := make(map[string]bool, len(players))
		for _, pl := range players {
			if p.store.excludedPlayers[PlayerID(pl.Name)] {
				continue
			}
			seen[pl.Name] = true
			n, err := p.observeOnline(ctx, q, tx, pl.Name, nowMs)
			if err != nil {
				return err
			}
			applied += n
		}

		if err := p.reconcileOffline(ctx, q, seen, nowMs); err != nil {
			return err
		}

		// Sessions left open by a crash would otherwise accrue playtime
		// forever.
		cutoff := now.Add(-staleSessionAge).UnixMilli()
		if err := q.CloseStaleSessions(ctx, sqlitedb.CloseStaleSessionsParams{
			EndedAt:   sql.NullInt64{Int64: nowMs, Valid: true},
			OlderThan: cutoff,
		}); err != nil {
			return fmt.Errorf("close stale sessions: %w", err)
		}
		// Closing a stale session changes someone's playtime, so the derived
		// totals have to catch up in the same transaction — otherwise the
		// roster shows a duration the sessions table disagrees with.
		if err := q.RecomputeAllPlayerTotals(ctx); err != nil {
			return fmt.Errorf("recompute totals: %w", err)
		}

		return p.checkHealth(ctx, q, tx, now, true)
	})

	return applied, err
}

// observeOnline records that a player is currently connected, opening a
// session if we did not already have one open for them.
func (p *RCONPoller) observeOnline(
	ctx context.Context, q *sqlitedb.Queries, tx *sql.Tx, name string, nowMs int64,
) (int, error) {
	// RCON reports display names only — no Steam ID. Log ingest fills the
	// Steam ID in later; the empty string here never overwrites a known one
	// (see the UpsertPlayer ON CONFLICT clause).
	id := PlayerID(name)
	if err := q.UpsertPlayer(ctx, sqlitedb.UpsertPlayerParams{
		ID:          id,
		DisplayName: name,
		SteamID:     "",
		FirstSeenAt: nowMs,
		LastSeenAt:  nowMs,
	}); err != nil {
		return 0, fmt.Errorf("upsert player %s: %w", name, err)
	}
	if err := q.SetPlayerOnline(ctx, sqlitedb.SetPlayerOnlineParams{
		Online: 1,
		SeenAt: nowMs,
		ID:     id,
	}); err != nil {
		return 0, fmt.Errorf("set online %s: %w", name, err)
	}

	if _, err := q.GetOpenSession(ctx, id); err == nil {
		return 0, nil // already tracked
	} else if !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("get open session %s: %w", name, err)
	}

	if _, err := q.OpenSession(ctx, sqlitedb.OpenSessionParams{
		PlayerID:  id,
		StartedAt: nowMs,
	}); err != nil {
		return 0, fmt.Errorf("open session %s: %w", name, err)
	}

	// The dedupe ref is the observation, not the clock: re-polling within the
	// same minute must not create a second join event.
	ok, err := recordEvent(ctx, q, EventRecord{
		At:        time.UnixMilli(nowMs),
		Kind:      notify.KindPlayerJoin,
		Actor:     id,
		Source:    SourceRCON,
		SourceRef: fmt.Sprintf("join:%s:%d", id, nowMs/60000),
		Payload:   map[string]string{"name": name},
	})
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, nil
	}

	if _, err := p.store.outbox.EnqueueTx(ctx, tx, notify.Event{
		Kind:       notify.KindPlayerJoin,
		Level:      notify.LevelInfo,
		DedupeKey:  fmt.Sprintf("join:%s:%d", id, nowMs/60000),
		Title:      name + " joined the server",
		URL:        "/players/" + id,
		OccurredAt: time.UnixMilli(nowMs),
	}); err != nil {
		return 0, err
	}
	return 1, nil
}

// reconcileOffline closes sessions for players who were online last poll but
// are not in the current roster.
func (p *RCONPoller) reconcileOffline(
	ctx context.Context, q *sqlitedb.Queries, seen map[string]bool, nowMs int64,
) error {
	// Page through the roster rather than assuming it fits in one query.
	const pageSize = 200
	for offset := int64(0); ; offset += pageSize {
		rows, err := q.ListPlayers(ctx, sqlitedb.ListPlayersParams{Limit: pageSize, Offset: offset})
		if err != nil {
			return fmt.Errorf("list players: %w", err)
		}
		if len(rows) == 0 {
			return nil
		}
		for _, r := range rows {
			if r.Online == 0 || seen[r.DisplayName] {
				continue
			}
			if err := p.closeSession(ctx, q, r.ID, nowMs, "rcon"); err != nil {
				return err
			}
		}
		if int64(len(rows)) < pageSize {
			return nil
		}
	}
}

func (p *RCONPoller) closeSession(
	ctx context.Context, q *sqlitedb.Queries, playerID string, atMs int64, reason string,
) error {
	if err := q.SetPlayerOnline(ctx, sqlitedb.SetPlayerOnlineParams{
		Online: 0, SeenAt: atMs, ID: playerID,
	}); err != nil {
		return fmt.Errorf("set offline %s: %w", playerID, err)
	}

	sess, err := q.GetOpenSession(ctx, playerID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get open session %s: %w", playerID, err)
	}

	if err := q.CloseSession(ctx, sqlitedb.CloseSessionParams{
		EndedAt:   sql.NullInt64{Int64: atMs, Valid: true},
		EndReason: reason,
		ID:        sess.ID,
	}); err != nil {
		return fmt.Errorf("close session %s: %w", playerID, err)
	}

	return q.RecomputePlayerTotals(ctx, sqlitedb.RecomputePlayerTotalsParams{ID: playerID})
}

// checkHealth decides whether the server has crossed the down or up
// threshold, and enqueues at most one alert per transition.
//
// Both the failure count and the dedupe key are derived from the server_pings
// table rather than an in-memory counter. That is what makes a deploy in the
// middle of an outage silent: the outage's identity is when it started, which
// survives a restart.
func (p *RCONPoller) checkHealth(
	ctx context.Context, q *sqlitedb.Queries, tx *sql.Tx, now time.Time, online bool,
) error {
	lastUp, err := q.LastOnlinePingTs(ctx)
	if err != nil {
		return fmt.Errorf("last online ping: %w", err)
	}

	if online {
		if lastUp == 0 {
			return nil // first ever successful poll, nothing to recover from
		}
		failures, err := q.CountFailedPingsSince(ctx, lastUp)
		if err != nil {
			return fmt.Errorf("count failed pings: %w", err)
		}
		if int(failures) < p.downAfter {
			return nil // never alerted, so nothing to recover from
		}
		_, err = p.store.outbox.EnqueueTx(ctx, tx, notify.Event{
			Kind:       notify.KindServerUp,
			Level:      notify.LevelInfo,
			DedupeKey:  fmt.Sprintf("server.up:%d", lastUp),
			Title:      "Server is back up",
			Body:       fmt.Sprintf("Recovered after %d failed checks.", failures),
			OccurredAt: now,
		})
		return err
	}

	failures, err := q.CountFailedPingsSince(ctx, lastUp)
	if err != nil {
		return fmt.Errorf("count failed pings: %w", err)
	}
	if int(failures) < p.downAfter {
		return nil
	}

	// Keyed on when the outage started, not on now — otherwise every poll
	// during a long outage would be a fresh alert.
	_, err = p.store.outbox.EnqueueTx(ctx, tx, notify.Event{
		Kind:      notify.KindServerDown,
		Level:     notify.LevelCritical,
		DedupeKey: fmt.Sprintf("server.down:%d", lastUp),
		Title:     "Server is unreachable",
		Body:      fmt.Sprintf("%d consecutive checks have failed.", failures),
		Fields: []notify.Field{
			{Name: "Last seen up", Value: formatTime(lastUp), Inline: true},
		},
		OccurredAt: now,
	})
	return err
}

func formatTime(ms int64) string {
	if ms == 0 {
		return "never"
	}
	return time.UnixMilli(ms).UTC().Format("2006-01-02 15:04 MST")
}
