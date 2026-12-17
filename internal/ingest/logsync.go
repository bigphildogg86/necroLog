package ingest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"strconv"
	"time"

	"github.com/Dmetrikx/necrolog/internal/ingest/files"
	"github.com/Dmetrikx/necrolog/internal/ingest/logs"
	"github.com/Dmetrikx/necrolog/internal/learning"
	"github.com/Dmetrikx/necrolog/internal/notify"
	sqlitedb "github.com/Dmetrikx/necrolog/internal/repository/sqlite"
	"github.com/Dmetrikx/necrolog/internal/survivor"
	"github.com/Dmetrikx/necrolog/internal/telemetry"
)

// LogSyncer pulls new log lines and applies them to the projections.
type LogSyncer struct {
	source files.Source
	dir    string
	loc    *time.Location
	store  *Store
	logger *slog.Logger

	failAfter      int
	VehicleHitLogs bool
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
	completed := false
	var firstErr error
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		family, ok := logs.FamilyForFile(entry.Name)
		if !ok || (family == logs.FamilyDebugServer && !s.VehicleHitLogs) {
			continue // catalogued in docs/DATA-SOURCES.md, not consumed
		}

		n, err := s.syncFile(ctx, entry, family)
		if err != nil {
			// One unreadable file must not stop the others: a truncated
			// PerkLog should not also cost us the session history.
			s.logger.Error("log file sync failed", "file", entry.Name, "err", err)
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", entry.Name, err)
			}
			continue
		}
		completed = true
		total += n
	}
	if !completed && firstErr != nil {
		return total, fmt.Errorf("no recognized log files could be synced: %w", firstErr)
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

	restarted := offset > entry.Size
	if restarted {
		s.logger.Warn("log file shrank, restarting from offset 0", "file", entry.Name)
		offset = 0
	} else if offset == entry.Size {
		return 0, nil // nothing new
	}

	var buf bytes.Buffer
	filePath := path.Join(s.dir, entry.Name)
	_, err = s.source.ReadRange(ctx, filePath, offset, &buf)
	if errors.Is(err, files.ErrFileShrank) {
		// The host truncated or replaced the file in place. Start over rather
		// than reading from a stale offset forever; the events table's unique
		// key makes re-reading the head harmless.
		s.logger.Warn("log file shrank, restarting from offset 0", "file", entry.Name)
		buf.Reset()
		restarted = true
		offset = 0
		_, err = s.source.ReadRange(ctx, filePath, 0, &buf)
	}
	if err != nil {
		return 0, err
	}

	// Stop at the last complete line. A log file is being written to while we
	// read it, so the tail is very likely a partial line — consuming it would
	// both mis-parse and advance the checkpoint past bytes we never saw whole.
	data := buf.Bytes()
	lastNL := bytes.LastIndexByte(data, '\n')
	if lastNL < 0 && !restarted {
		return 0, nil
	}
	// Persist offset 0 even if a truncated file has no complete lines yet.
	consumed := lastNL + 1
	checkpointUpdate := sqlitedb.UpsertIngestFileParams{
		Name:        entry.Name,
		Family:      string(family),
		Size:        entry.Size,
		ByteOffset:  offset + int64(consumed),
		FirstSeenAt: firstSeen,
		LastReadAt:  time.Now().UnixMilli(),
	}
	return s.store.applyLogLines(ctx, logProjection{}, s.loc, family, entry.Name, offset, data[:consumed],
		func(q *sqlitedb.Queries) error { return q.UpsertIngestFile(ctx, checkpointUpdate) })
}

// A historical projection always names its destination and records deaths
// outside the announcement queue. The zero value projects into the live world.
type logProjection struct {
	archiveWorld sql.NullString
}

func (s *Store) applyLogLines(
	ctx context.Context, projection logProjection, loc *time.Location, family logs.Family,
	filename string, baseOffset int64, data []byte, saveCheckpoint func(*sqlitedb.Queries) error,
) (int, error) {
	applied := 0

	err := s.tx(ctx, func(q *sqlitedb.Queries, _ *sql.Tx) error {
		lineStart := baseOffset
		for line := range bytes.Lines(data) {
			if err := ctx.Err(); err != nil {
				return err
			}
			// The byte offset of the line within its file is what makes
			// source_ref stable across replays.
			ref := filename + ":" + strconv.FormatInt(lineStart, 10)
			lineStart += int64(len(line))

			e, ok := logs.ParseLine(family, string(line[:len(line)-1]), loc)
			if !ok || s.excludedPlayers[PlayerID(e.Name)] {
				continue
			}

			n, err := projection.applyEvent(ctx, q, e, filename, ref)
			if err != nil {
				return err
			}
			applied += n
		}
		if err := saveCheckpoint(q); err != nil {
			return fmt.Errorf("save checkpoint: %w", err)
		}
		return nil
	})

	if err != nil {
		return 0, err
	}
	return applied, nil
}

// applyEvent records one parsed line and updates the projections it affects.
func (p logProjection) applyEvent(
	ctx context.Context, q *sqlitedb.Queries, e logs.Event, filename, ref string,
) (int, error) {
	if e.Name == "" && e.Kind != telemetry.KindWeather {
		return 0, nil
	}
	id := PlayerID(e.Name)
	atMs := e.At.UnixMilli()
	switch e.Kind {
	case logs.KindSkillLevelChanged:
		ref = fmt.Sprintf("skill-level:%x", sha256.Sum256([]byte(e.Line)))
	case logs.KindVehicleZombieHit:
		ref = fmt.Sprintf("vehicle-hit:%s:%d", id, atMs)
		if e.Fields["zombie_id"] != "" {
			ref = fmt.Sprintf("observed-vehicle-hit:%x", sha256.Sum256([]byte(e.Line)))
		}
	case logs.KindZombieKillSnapshot:
		if e.Fields["driver_sample"] != "" {
			ref = fmt.Sprintf("driver-sample:%x", sha256.Sum256([]byte(e.Line)))
		}
	case logs.KindZombieAttack:
		// Rotated and staged copies may have different byte offsets.
		ref = fmt.Sprintf("zombie-attack:%x", sha256.Sum256([]byte(e.Line)))
	case telemetry.KindWeather:
		id = ""
		ref = fmt.Sprintf("weather:%x", sha256.Sum256([]byte(e.Line)))
	case survivor.KindInjury, survivor.KindTravel, survivor.KindXP, survivor.KindRecipe, survivor.KindOccupation, survivor.KindMedia:
		ref = fmt.Sprintf("survivor:%x", sha256.Sum256([]byte(e.Line)))
	case learning.KindReading, learning.KindTV:
		ref = fmt.Sprintf("learning:%x", sha256.Sum256([]byte(e.Line)))
	}

	isNew, err := recordEvent(ctx, q, EventRecord{
		ArchiveWorld: p.archiveWorld,
		At:           e.At,
		Kind:         e.Kind,
		Actor:        id,
		Source:       SourceLogs,
		SourceRef:    ref,
		Payload:      eventPayload(e),
	})
	if err != nil {
		return 0, err
	}
	if !isNew {
		return 0, nil // already applied on an earlier run
	}
	if e.Kind == logs.KindZombieAttack || e.Kind == logs.KindVehicleZombieHit || e.Kind == telemetry.KindWeather {
		return 1, nil // Observations do not change player or session state.
	}

	if err := q.UpsertPlayer(ctx, sqlitedb.UpsertPlayerParams{
		TargetWorld: p.archiveWorld,
		ID:          id,
		DisplayName: e.Name,
		SteamID:     e.SteamID,
		FirstSeenAt: atMs,
		LastSeenAt:  atMs,
	}); err != nil {
		return 0, fmt.Errorf("upsert player %s: %w", e.Name, err)
	}

	switch e.Kind {
	case logs.KindPlayerConnected:
		var archiveLog string
		if p.archiveWorld.Valid {
			archiveLog = filename
		}
		if _, err := q.OpenSession(ctx, sqlitedb.OpenSessionParams{
			TargetWorld: p.archiveWorld,
			ArchiveLog:  archiveLog,
			PlayerID:    id, StartedAt: atMs,
		}); err != nil {
			return 0, fmt.Errorf("open session: %w", err)
		}
		if p.archiveWorld.Valid {
			if err := p.recomputePlayer(ctx, q, id); err != nil {
				return 0, err
			}
		}

	case logs.KindPlayerDisconnected:
		// GetOpenSessionBefore, not GetOpenSession: a disconnect line from
		// yesterday must not close the session the RCON poller opened this
		// minute, which would record a negative duration.
		sess, err := q.GetOpenSessionBefore(ctx, sqlitedb.GetOpenSessionBeforeParams{
			TargetWorld: p.archiveWorld,
			LogName:     filename,
			PlayerID:    id,
			At:          atMs,
		})
		if err == nil {
			if err := q.CloseSession(ctx, sqlitedb.CloseSessionParams{
				TargetWorld: p.archiveWorld,
				EndedAt:     sql.NullInt64{Int64: atMs, Valid: true},
				EndReason:   "disconnect",
				ID:          sess.ID,
			}); err != nil {
				return 0, fmt.Errorf("close session: %w", err)
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return 0, fmt.Errorf("get open session: %w", err)
		}
		if err := p.recomputePlayer(ctx, q, id); err != nil {
			return 0, err
		}

	case logs.KindPlayerDied:
		if err := p.applyDeath(ctx, q, e, id, atMs); err != nil {
			return 0, err
		}

	case logs.KindSkillSnapshot, logs.KindSkillLevelChanged:
		if err := p.applySkills(ctx, q, e, id, atMs); err != nil {
			return 0, err
		}
	}

	return 1, nil
}

func (p logProjection) recomputePlayer(ctx context.Context, q *sqlitedb.Queries, id string) error {
	return q.RecomputePlayerTotals(ctx, sqlitedb.RecomputePlayerTotalsParams{TargetWorld: p.archiveWorld, ID: id})
}

// DeathMergeWindow is how far apart two death records for the same player can
// be and still be the same death.
//
// Observed spread between the user.txt and PerkLog.txt records of a single
// death was up to 3 seconds. 10s is comfortably above that and far below any
// plausible respawn-and-die-again interval — a player has to load a new
// character first.
//
// It is exported because it is also the settling time the obituary job waits
// out: writing an obituary before the window closes means writing it from
// whichever half of the record happened to arrive first.
const DeathMergeWindow = 10 * time.Second

// applyDeath writes the death row. It does NOT announce it.
//
// The same death appears in both user.txt (with the pvp flag, no Steam ID)
// and PerkLog.txt (with hours survived and the Steam ID) seconds apart. A
// UNIQUE(player_id, died_at) constraint does not catch that because the
// timestamps genuinely differ, so the records are merged by proximity into a
// single obituary carrying both sources' facts.
//
// Announcement lives in the obituary-generate job instead, for two reasons.
// Writing an alert here means writing it from whichever log file arrived
// first, which is a half-record — the pvp flag without the hours survived, or
// the reverse. And an LLM-written obituary is a network call, which must never
// happen on this goroutine: the predecessor project ran notify callbacks
// inline under the sync lock and one slow webhook wedged ingestion for good.
//
// The deaths table is the queue. It is durable, written in this transaction,
// and itself derivable from events.
func (p logProjection) applyDeath(
	ctx context.Context, q *sqlitedb.Queries, e logs.Event, id string, atMs int64,
) error {
	isPvP := e.Fields["pvp"] == "true"
	zombieKills := sql.NullInt64{}
	if kills, err := strconv.ParseUint(e.Fields["zombie_kills"], 10, 31); err == nil {
		zombieKills = sql.NullInt64{Int64: int64(kills), Valid: true}
	}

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
		TargetWorld: p.archiveWorld,
		PlayerID:    id,
		FromTs:      atMs - DeathMergeWindow.Milliseconds(),
		ToTs:        atMs + DeathMergeWindow.Milliseconds(),
	})
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("find death: %w", err)
	}

	if err == nil {
		if err := q.EnrichDeath(ctx, sqlitedb.EnrichDeathParams{
			TargetWorld: p.archiveWorld,
			Cause:       e.Fields["cause"],
			Killer:      e.Fields["killer"],
			IsPvp:       boolInt(isPvP),
			X:           nullFloat(x),
			Y:           nullFloat(y),
			Z:           nullFloat(z),
			SurvivedMs:  nullInt(survivedMs),
			HoursAlive:  nullFloat(hoursAlive),
			ZombieKills: zombieKills,
			ID:          existing.ID,
		}); err != nil {
			return fmt.Errorf("enrich death: %w", err)
		}
		// No announcement here either: the obituary job keys off the death
		// row, which this call has just completed rather than duplicated.
		return nil
	}

	if _, err := q.InsertDeath(ctx, sqlitedb.InsertDeathParams{
		TargetWorld: p.archiveWorld,
		Historical:  boolInt(p.archiveWorld.Valid),
		PlayerID:    id,
		DiedAt:      atMs,
		Cause:       e.Fields["cause"],
		Killer:      e.Fields["killer"],
		IsPvp:       boolInt(isPvP),
		X:           nullFloat(x),
		Y:           nullFloat(y),
		Z:           nullFloat(z),
		SurvivedMs:  nullInt(survivedMs),
		HoursAlive:  nullFloat(hoursAlive),
		ZombieKills: zombieKills,
	}); err != nil {
		return fmt.Errorf("insert death: %w", err)
	}
	return p.recomputePlayer(ctx, q, id)
}

// applySkills writes the latest levels and records observed skill levels.
//
// Skills are only logged as full snapshots at login and character creation
// (see docs/DATA-SOURCES.md), so "leveled up" has to be derived by diffing
// against what we last stored.
func (p logProjection) applySkills(
	ctx context.Context, q *sqlitedb.Queries, e logs.Event, id string, atMs int64,
) error {
	for perk, level := range e.Skills {
		prior, err := q.GetSkillLevel(ctx, sqlitedb.GetSkillLevelParams{TargetWorld: p.archiveWorld, PlayerID: id, Perk: perk})
		noLevel := errors.Is(err, sql.ErrNoRows)
		if err != nil && !noLevel {
			return fmt.Errorf("get skill level: %w", err)
		}
		// A later snapshot cannot tell us if this historical level was an
		// increase. Keep the positive observation with its actual timestamp.
		olderArchive := p.archiveWorld.Valid && prior.UpdatedAt > atMs
		if e.Kind == logs.KindSkillLevelChanged || (level > 0 && (noLevel || olderArchive || int64(level) > prior.Level)) {
			if _, err := q.InsertSkillEvent(ctx, sqlitedb.InsertSkillEventParams{
				TargetWorld: p.archiveWorld, PlayerID: id, Perk: perk, Level: int64(level), Ts: atMs,
			}); err != nil {
				return fmt.Errorf("insert skill event: %w", err)
			}
		}

		if err := q.UpsertSkillLevel(ctx, sqlitedb.UpsertSkillLevelParams{
			TargetWorld: p.archiveWorld, PlayerID: id, Perk: perk, Level: int64(level), UpdatedAt: atMs,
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
