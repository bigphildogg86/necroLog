package ingest

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/Dmetrikx/necrolog/internal/ingest/files"
	"github.com/Dmetrikx/necrolog/internal/ingest/logs"
	"github.com/Dmetrikx/necrolog/internal/notify"
	sqlitedb "github.com/Dmetrikx/necrolog/internal/repository/sqlite"
)

// LogSyncer pulls new log lines and applies them to the projections.
type LogSyncer struct {
	source files.Source
	dir    string
	loc    *time.Location
	store  *Store
	logger *slog.Logger

	failAfter int
}

func NewLogSyncer(
	source files.Source, dir string, loc *time.Location, store *Store, failAfter int, logger *slog.Logger,
) *LogSyncer {
	if loc == nil {
		loc = time.UTC
	}
	return &LogSyncer{
		source: source, dir: dir, loc: loc, store: store,
		failAfter: failAfter, logger: logger,
	}
}

// Sync reads every log file past its checkpoint and applies the new lines.
func (s *LogSyncer) Sync(ctx context.Context) error {
	runID, err := s.store.startRun(ctx, SourceLogs, "schedule")
	if err != nil {
		return err
	}

	applied, err := s.sync(ctx)
	if finErr := s.store.finishRun(ctx, runID, applied, err); finErr != nil {
		s.logger.Error("failed to record ingest run", "err", finErr)
	}
	if err != nil {
		if alertErr := s.alertOnRepeatedFailure(ctx, err); alertErr != nil {
			s.logger.Error("failed to enqueue ingest failure alert", "err", alertErr)
		}
		return err
	}
	return nil
}

func (s *LogSyncer) sync(ctx context.Context) (int, error) {
	entries, err := s.source.List(ctx, s.dir)
	if err != nil {
		return 0, fmt.Errorf("list %s: %w", s.dir, err)
	}

	total := 0
	for _, entry := range entries {
		family, ok := logs.FamilyForFile(entry.Name)
		if !ok {
			continue // catalogued in docs/DATA-SOURCES.md, not consumed
		}

		n, err := s.syncFile(ctx, entry, family)
		if err != nil {
			// One unreadable file must not stop the others: a truncated
			// PerkLog should not also cost us the session history.
			s.logger.Error("log file sync failed", "file", entry.Name, "err", err)
			continue
		}
		total += n
	}
	return total, nil
}

func (s *LogSyncer) syncFile(ctx context.Context, entry files.FileInfo, family logs.Family) (int, error) {
	checkpoint, err := s.store.q.GetIngestFile(ctx, entry.Name)
	offset := int64(0)
	firstSeen := time.Now().UnixMilli()
	switch {
	case err == nil:
		offset = checkpoint.ByteOffset
		firstSeen = checkpoint.FirstSeenAt
	case !errors.Is(err, sql.ErrNoRows):
		return 0, fmt.Errorf("get checkpoint: %w", err)
	}

	if offset >= entry.Size {
		return 0, nil // nothing new
	}

	var buf bytes.Buffer
	remote := path.Join(s.dir, entry.Name)
	read, err := s.source.ReadRange(ctx, remote, offset, &buf)
	if errors.Is(err, files.ErrFileShrank) {
		// The host truncated or replaced the file in place. Start over rather
		// than reading from a stale offset forever; the events table's unique
		// key makes re-reading the head harmless.
		s.logger.Warn("log file shrank, restarting from offset 0", "file", entry.Name)
		buf.Reset()
		offset = 0
		read, err = s.source.ReadRange(ctx, remote, 0, &buf)
	}
	if err != nil {
		return 0, err
	}
	if read == 0 {
		return 0, nil
	}

	// Stop at the last complete line. A log file is being written to while we
	// read it, so the tail is very likely a partial line — consuming it would
	// both mis-parse and advance the checkpoint past bytes we never saw whole.
	data := buf.Bytes()
	lastNL := bytes.LastIndexByte(data, '\n')
	if lastNL < 0 {
		return 0, nil // no complete line yet; leave the checkpoint alone
	}
	consumed := int64(lastNL + 1)
	data = data[:lastNL]

	applied, err := s.applyLines(ctx, entry, family, offset, data)
	if err != nil {
		return 0, err
	}

	// The checkpoint advances in the same transaction as the events, so a
	// crash mid-batch replays the batch rather than skipping it.
	if err := s.store.q.UpsertIngestFile(ctx, sqlitedb.UpsertIngestFileParams{
		Name:        entry.Name,
		Family:      string(family),
		Size:        entry.Size,
		ByteOffset:  offset + consumed,
		FirstSeenAt: firstSeen,
		LastReadAt:  time.Now().UnixMilli(),
	}); err != nil {
		return applied, fmt.Errorf("save checkpoint: %w", err)
	}

	return applied, nil
}

func (s *LogSyncer) applyLines(
	ctx context.Context, entry files.FileInfo, family logs.Family, baseOffset int64, data []byte,
) (int, error) {
	applied := 0

	err := s.store.tx(ctx, func(q *sqlitedb.Queries, tx *sql.Tx) error {
		lineStart := baseOffset
		for _, raw := range bytes.Split(data, []byte("\n")) {
			// The byte offset of the line within its file is what makes
			// source_ref stable across replays.
			ref := entry.Name + ":" + strconv.FormatInt(lineStart, 10)
			lineStart += int64(len(raw)) + 1

			e, ok := logs.ParseLine(family, string(raw), s.loc)
			if !ok {
				continue
			}

			n, err := s.applyEvent(ctx, q, tx, e, ref)
			if err != nil {
				return err
			}
			applied += n
		}
		return nil
	})

	return applied, err
}

// applyEvent records one parsed line and updates the projections it affects.
func (s *LogSyncer) applyEvent(
	ctx context.Context, q *sqlitedb.Queries, tx *sql.Tx, e logs.Event, ref string,
) (int, error) {
	if e.Name == "" {
		return 0, nil
	}
	id := PlayerID(e.Name)
	atMs := e.At.UnixMilli()

	if err := q.UpsertPlayer(ctx, sqlitedb.UpsertPlayerParams{
		ID:          id,
		DisplayName: e.Name,
		SteamID:     e.SteamID,
		FirstSeenAt: atMs,
		LastSeenAt:  atMs,
	}); err != nil {
		return 0, fmt.Errorf("upsert player %s: %w", e.Name, err)
	}

	isNew, err := recordEvent(ctx, q, EventRecord{
		At:        e.At,
		Kind:      e.Kind,
		Actor:     id,
		Source:    SourceLogs,
		SourceRef: ref,
		Payload:   eventPayload(e),
	})
	if err != nil {
		return 0, err
	}
	if !isNew {
		return 0, nil // already applied on an earlier run
	}

	switch e.Kind {
	case logs.KindPlayerConnected:
		if _, err := q.OpenSession(ctx, sqlitedb.OpenSessionParams{
			PlayerID: id, StartedAt: atMs,
		}); err != nil {
			return 0, fmt.Errorf("open session: %w", err)
		}

	case logs.KindPlayerDisconnected:
		// GetOpenSessionBefore, not GetOpenSession: a disconnect line from
		// yesterday must not close the session the RCON poller opened this
		// minute, which would record a negative duration.
		sess, err := q.GetOpenSessionBefore(ctx, sqlitedb.GetOpenSessionBeforeParams{
			PlayerID: id,
			At:       atMs,
		})
		if err == nil {
			if err := q.CloseSession(ctx, sqlitedb.CloseSessionParams{
				EndedAt:   sql.NullInt64{Int64: atMs, Valid: true},
				EndReason: "disconnect",
				ID:        sess.ID,
			}); err != nil {
				return 0, fmt.Errorf("close session: %w", err)
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return 0, fmt.Errorf("get open session: %w", err)
		}
		if err := q.RecomputePlayerTotals(ctx, id); err != nil {
			return 0, err
		}

	case logs.KindPlayerDied:
		if err := s.applyDeath(ctx, q, tx, e, id, atMs); err != nil {
			return 0, err
		}

	case logs.KindSkillSnapshot:
		if err := s.applySkills(ctx, q, e, id, atMs); err != nil {
			return 0, err
		}
	}

	return 1, nil
}

// deathMergeWindow is how far apart two death records for the same player can
// be and still be the same death.
//
// Observed spread between the user.txt and PerkLog.txt records of a single
// death was up to 3 seconds. 10s is comfortably above that and far below any
// plausible respawn-and-die-again interval — a player has to load a new
// character first.
const deathMergeWindow = 10 * time.Second

// applyDeath writes the obituary and enqueues its announcement.
//
// The same death appears in both user.txt (with the pvp flag, no Steam ID)
// and PerkLog.txt (with hours survived and the Steam ID) seconds apart. A
// UNIQUE(player_id, died_at) constraint does not catch that because the
// timestamps genuinely differ, so the records are merged by proximity into a
// single obituary carrying both sources' facts.
func (s *LogSyncer) applyDeath(
	ctx context.Context, q *sqlitedb.Queries, tx *sql.Tx, e logs.Event, id string, atMs int64,
) error {
	isPvP := e.Fields["pvp"] == "true"

	var hoursAlive *float64
	var survivedMs *int64
	if h, ok := e.Fields["hours_survived"]; ok {
		if v, err := strconv.ParseFloat(h, 64); err == nil {
			hoursAlive = &v
			ms := int64(v * float64(time.Hour/time.Millisecond))
			survivedMs = &ms
		}
	}

	var x, y, z *float64
	if e.Pos != nil {
		x, y, z = &e.Pos.X, &e.Pos.Y, &e.Pos.Z
	}

	// The same death arrives twice, from user.txt and PerkLog.txt, up to a few
	// seconds apart. Merge into whichever record landed first rather than
	// inserting a second obituary.
	existing, err := q.FindDeathNear(ctx, sqlitedb.FindDeathNearParams{
		PlayerID: id,
		FromTs:   atMs - deathMergeWindow.Milliseconds(),
		ToTs:     atMs + deathMergeWindow.Milliseconds(),
	})
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("find death: %w", err)
	}

	if err == nil {
		if err := q.EnrichDeath(ctx, sqlitedb.EnrichDeathParams{
			Cause:      e.Fields["cause"],
			Killer:     e.Fields["killer"],
			IsPvp:      boolInt(isPvP),
			X:          nullFloat(x),
			Y:          nullFloat(y),
			Z:          nullFloat(z),
			SurvivedMs: nullInt(survivedMs),
			HoursAlive: nullFloat(hoursAlive),
			ID:         existing.ID,
		}); err != nil {
			return fmt.Errorf("enrich death: %w", err)
		}
		// The alert was already enqueued against the first record's timestamp
		// and its dedupe key. Re-enqueueing under this line's timestamp would
		// announce the same death twice.
		return nil
	}

	if _, err := q.InsertDeath(ctx, sqlitedb.InsertDeathParams{
		PlayerID:   id,
		DiedAt:     atMs,
		Cause:      e.Fields["cause"],
		Killer:     e.Fields["killer"],
		IsPvp:      boolInt(isPvP),
		X:          nullFloat(x),
		Y:          nullFloat(y),
		Z:          nullFloat(z),
		SurvivedMs: nullInt(survivedMs),
		HoursAlive: nullFloat(hoursAlive),
	}); err != nil {
		return fmt.Errorf("insert death: %w", err)
	}
	if err := q.RecomputePlayerTotals(ctx, id); err != nil {
		return err
	}

	title := e.Name + " has died"
	if isPvP {
		title = e.Name + " was killed by another player"
	}

	fields := []notify.Field{}
	if hoursAlive != nil {
		fields = append(fields, notify.Field{
			Name:   "Survived",
			Value:  formatSurvival(*hoursAlive),
			Inline: true,
		})
	}
	if e.Pos != nil {
		fields = append(fields, notify.Field{
			Name:   "Location",
			Value:  fmt.Sprintf("%.0f, %.0f", e.Pos.X, e.Pos.Y),
			Inline: true,
		})
	}

	_, err = s.store.outbox.EnqueueTx(ctx, tx, notify.Event{
		Kind:       notify.KindPlayerDeath,
		Level:      notify.LevelInfo,
		DedupeKey:  fmt.Sprintf("death:%s:%d", id, atMs),
		Title:      title,
		Fields:     fields,
		URL:        "/players/" + id,
		OccurredAt: e.At,
	})
	return err
}

// applySkills writes the current levels and records a skill_event for each
// perk that actually changed.
//
// Skills are only logged as full snapshots at login and character creation
// (see docs/DATA-SOURCES.md), so "leveled up" has to be derived by diffing
// against what we last stored.
func (s *LogSyncer) applySkills(
	ctx context.Context, q *sqlitedb.Queries, e logs.Event, id string, atMs int64,
) error {
	for perk, level := range e.Skills {
		prior, err := q.GetSkillLevel(ctx, sqlitedb.GetSkillLevelParams{PlayerID: id, Perk: perk})
		switch {
		case errors.Is(err, sql.ErrNoRows):
			// First time we've seen this perk. Only record an event if it is
			// above zero, or a new player's 35 zeroed perks would each
			// produce a "level up".
			if level > 0 {
				if _, err := q.InsertSkillEvent(ctx, sqlitedb.InsertSkillEventParams{
					PlayerID: id, Perk: perk, Level: int64(level), Ts: atMs,
				}); err != nil {
					return fmt.Errorf("insert skill event: %w", err)
				}
			}
		case err != nil:
			return fmt.Errorf("get skill level: %w", err)
		case int64(level) > prior.Level:
			if _, err := q.InsertSkillEvent(ctx, sqlitedb.InsertSkillEventParams{
				PlayerID: id, Perk: perk, Level: int64(level), Ts: atMs,
			}); err != nil {
				return fmt.Errorf("insert skill event: %w", err)
			}
		}

		if err := q.UpsertSkillLevel(ctx, sqlitedb.UpsertSkillLevelParams{
			PlayerID: id, Perk: perk, Level: int64(level), UpdatedAt: atMs,
		}); err != nil {
			return fmt.Errorf("upsert skill level: %w", err)
		}
	}
	return nil
}

// alertOnRepeatedFailure enqueues an ingest.failed alert once a run of
// consecutive failures crosses the configured threshold.
func (s *LogSyncer) alertOnRepeatedFailure(ctx context.Context, cause error) error {
	// Scoped to this source. Taking the last N runs across every source and
	// skipping non-matching rows shrinks the window as jobs are added: with
	// rcon-poll and log-archive also writing here, a single failed log-sync can
	// be the only log-sync row among the last 3 and read as a sustained outage.
	runs, err := s.store.q.ListIngestRunsBySource(ctx, sqlitedb.ListIngestRunsBySourceParams{
		Source: SourceLogs,
		Limit:  int64(s.failAfter),
	})
	if err != nil {
		return err
	}
	if len(runs) < s.failAfter {
		return nil
	}

	firstFailure := runs[len(runs)-1].StartedAt
	for _, r := range runs {
		if r.Status != "error" {
			return nil // a success inside the window: not a sustained outage
		}
	}

	// Keyed on the start of the failure run so a sustained outage alerts once.
	_, err = s.store.outbox.Enqueue(ctx, notify.Event{
		Kind:       notify.KindIngestFailed,
		Level:      notify.LevelWarning,
		DedupeKey:  fmt.Sprintf("ingest.failed:%d", firstFailure),
		Title:      "Log ingest is failing",
		Body:       truncate(cause.Error(), 500),
		OccurredAt: time.Now(),
	})
	return err
}

func eventPayload(e logs.Event) any {
	p := map[string]any{"name": e.Name}
	if e.SteamID != "" {
		p["steam_id"] = e.SteamID
	}
	if e.Pos != nil {
		p["x"], p["y"], p["z"] = e.Pos.X, e.Pos.Y, e.Pos.Z
	}
	for k, v := range e.Fields {
		p[k] = v
	}
	if len(e.Skills) > 0 {
		p["skills"] = e.Skills
	}
	return p
}

func formatSurvival(hours float64) string {
	if hours < 24 {
		return fmt.Sprintf("%.0f hours", hours)
	}
	days := int(hours / 24)
	rem := int(hours) % 24
	var b strings.Builder
	fmt.Fprintf(&b, "%d day", days)
	if days != 1 {
		b.WriteString("s")
	}
	if rem > 0 {
		fmt.Fprintf(&b, ", %d hour", rem)
		if rem != 1 {
			b.WriteString("s")
		}
	}
	return b.String()
}
