// Package ingest turns the two data sources into database rows.
//
// The shape is the same for both: a scheduled job produces facts, and every
// fact goes into the append-only events table before any projection is
// touched. Projections (players, sessions, deaths, skill_levels) are
// therefore always rebuildable, which is what makes a parser fix applicable
// retroactively instead of only going forward.
package ingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Dmetrikx/necrolog/internal/notify"
	sqlitedb "github.com/Dmetrikx/necrolog/internal/repository/sqlite"
)

// Source names, used for the events table and ingest_runs.
const (
	SourceRCON = "rcon"
	SourceLogs = "logs"

	// SourceArchive is the raw log mirror. It produces no events — it only
	// preserves bytes — but it reports into ingest_runs so a silently failing
	// archive is visible on the admin page rather than only in the logs.
	SourceArchive = "archive"

	SourceArchiveImport = "archive-import"
)

// Store wraps the generated queries with the transaction handling ingest
// needs. It holds the raw *sql.DB because a sync applies many statements
// atomically — a partially applied log batch would leave the checkpoint and
// the projections disagreeing.
type Store struct {
	db              *sql.DB
	q               *sqlitedb.Queries
	outbox          *notify.Outbox
	excludedPlayers map[string]bool
}

func NewStore(db *sql.DB, outbox *notify.Outbox, excludedIDs ...string) *Store {
	excluded := make(map[string]bool, len(excludedIDs))
	for _, id := range excludedIDs {
		if id != "" {
			excluded[id] = true
		}
	}
	return &Store{db: db, q: sqlitedb.New(db), outbox: outbox, excludedPlayers: excluded}
}

// tx runs fn inside a transaction, rolling back on any error.
func (s *Store) tx(ctx context.Context, fn func(*sqlitedb.Queries, *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful commit

	if err := fn(s.q.WithTx(tx), tx); err != nil {
		return err
	}
	return tx.Commit()
}

// recordEvent appends to the event log. It returns false when the event was
// already present, which is how callers avoid re-applying a projection or
// re-enqueueing an alert on a replayed log line.
func recordEvent(ctx context.Context, q *sqlitedb.Queries, e EventRecord) (bool, error) {
	payload := "{}"
	if e.Payload != nil {
		b, err := json.Marshal(e.Payload)
		if err != nil {
			return false, fmt.Errorf("marshal event payload: %w", err)
		}
		payload = string(b)
	}

	rows, err := q.InsertEvent(ctx, sqlitedb.InsertEventParams{
		TargetWorld: e.ArchiveWorld,
		Ts:          e.At.UnixMilli(),
		Kind:        e.Kind,
		Actor:       e.Actor,
		Payload:     payload,
		Source:      e.Source,
		SourceRef:   e.SourceRef,
	})
	if err != nil {
		return false, fmt.Errorf("insert event %s: %w", e.Kind, err)
	}
	if rows == 0 && e.ArchiveWorld.Valid {
		stored, err := q.GetLogEventByRef(ctx, sqlitedb.GetLogEventByRefParams{
			WorldID: e.ArchiveWorld.String, SourceRef: e.SourceRef,
		})
		if err != nil {
			return false, err
		}
		if stored.Ts != e.At.UnixMilli() || stored.Kind != e.Kind || stored.Actor != e.Actor || stored.Payload != payload {
			return false, fmt.Errorf("archived log conflicts with the stored event at %s; check the log file and PZ_LOG_TZ", e.SourceRef)
		}
	}
	return rows > 0, nil
}

// EventRecord is one row destined for the events table.
type EventRecord struct {
	ArchiveWorld sql.NullString
	At           time.Time
	Kind         string
	Actor        string
	Source       string

	// SourceRef must uniquely identify this fact within Source. For log lines
	// it is "<filename>:<byte offset>"; for RCON-derived facts it is built
	// from the thing observed, never from time.Now().
	SourceRef string

	Payload any
}

// startRun opens an ingest_runs row and returns its id.
func (s *Store) startRun(ctx context.Context, source, trigger string) (int64, error) {
	return s.q.StartIngestRun(ctx, sqlitedb.StartIngestRunParams{
		Source:        source,
		TriggerSource: trigger,
		StartedAt:     time.Now().UnixMilli(),
	})
}

// finishRun closes an ingest_runs row. A nil err records success.
func (s *Store) finishRun(ctx context.Context, id int64, events int, err error) error {
	status, msg := "ok", ""
	if err != nil {
		status, msg = "error", truncate(err.Error(), 500)
	}
	return s.q.FinishIngestRun(ctx, sqlitedb.FinishIngestRunParams{
		FinishedAt:     sql.NullInt64{Int64: time.Now().UnixMilli(), Valid: true},
		Status:         status,
		Error:          msg,
		EventsIngested: int64(events),
		ID:             id,
	})
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max-3] + "..."
}

func nullFloat(f *float64) sql.NullFloat64 {
	if f == nil {
		return sql.NullFloat64{}
	}
	return sql.NullFloat64{Float64: *f, Valid: true}
}

func nullInt(i *int64) sql.NullInt64 {
	if i == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: *i, Valid: true}
}

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}
