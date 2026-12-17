package obituary

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Dmetrikx/necrolog/internal/ingest"
	"github.com/Dmetrikx/necrolog/internal/llm"
	"github.com/Dmetrikx/necrolog/internal/notify"
	"github.com/Dmetrikx/necrolog/internal/repository"
	sqlitedb "github.com/Dmetrikx/necrolog/internal/repository/sqlite"
)

// Obituary row statuses. These match the CHECK-free status column in
// migration 0002; see its comment for what each means.
const (
	statusPending   = "pending"
	statusGenerated = "generated"
	statusFailed    = "failed"
)

// Options configures the job.
type Options struct {
	// MaxPerRun caps deaths handled per tick -- the cost ceiling. A backlog
	// drains at this rate rather than all at once.
	MaxPerRun int

	// MaxAttempts is how many generation failures a death tolerates before it
	// gives up and falls back to the plain embed.
	MaxAttempts int

	// MaxDeathAge is how old a death may be and still be announced. Older ones
	// are retired as skipped -- see the comment on Run.
	MaxDeathAge time.Duration
}

// Job announces settled deaths, writing an obituary first where it can.
//
// This is where announcement lives now, rather than in ingest. Two reasons,
// both load-bearing:
//
//   - A death is logged twice by two files, seconds apart, and only the merged
//     row carries both the pvp flag and the hours survived. Waiting out
//     ingest.DeathMergeWindow means writing from a whole record.
//   - Generating an obituary is a network call. Nothing on the ingest
//     goroutine may block on a remote service; the predecessor project ran
//     notify callbacks inline under the sync lock and one slow webhook wedged
//     ingestion permanently.
//
// The deaths table is the queue, which is why there is no claim step: it is
// durable, written in the ingest transaction, and the scheduler already
// guarantees one run at a time. A crash mid-generation costs a wasted model
// call and nothing else.
type Job struct {
	db     *sql.DB
	q      *sqlitedb.Queries
	outbox *notify.Outbox
	gen    *Generator
	opts   Options
	logger *slog.Logger
}

func NewJob(
	db *sql.DB, outbox *notify.Outbox, gen *Generator, opts Options, logger *slog.Logger,
) *Job {
	if opts.MaxPerRun < 1 {
		opts.MaxPerRun = 5
	}
	if opts.MaxAttempts < 1 {
		opts.MaxAttempts = 3
	}
	if opts.MaxDeathAge <= 0 {
		opts.MaxDeathAge = 24 * time.Hour
	}
	return &Job{db: db, q: sqlitedb.New(db), outbox: outbox, gen: gen, opts: opts, logger: logger}
}

// Run processes one batch of settled deaths.
//
// A failure on one death never stops the others: an unwritable obituary for
// one player must not hold up the announcement of everyone else's.
//
// Deaths older than MaxDeathAge are retired first, and never announced. That
// bound exists because migration 0002's backfill guard only protects a database
// that already holds the history it is seeding as skipped -- an empty one has
// nothing to seed, so the first log sync re-ingests months of deaths that all
// look like fresh work. Retiring by age holds regardless of how the database got
// that way: a restored backup, a lost volume, or an outage longer than the
// window.
func (j *Job) Run(ctx context.Context) error {
	announceAfter := time.Now().Add(-j.opts.MaxDeathAge).UnixMilli()

	skipped, err := j.q.SkipStaleDeaths(ctx, sqlitedb.SkipStaleDeathsParams{
		AnnounceAfter: announceAfter,
		Reason: fmt.Sprintf("older than OBITUARY_MAX_DEATH_AGE (%s) when first seen",
			j.opts.MaxDeathAge),
		Now: time.Now().UnixMilli(),
	})
	if err != nil {
		return fmt.Errorf("skip stale deaths: %w", err)
	}
	if skipped > 0 {
		// Worth a line: on a fresh database this is the difference between a
		// quiet start and replaying the entire death history into Discord.
		j.logger.Info("retired deaths too old to announce",
			"count", skipped, "max_age", j.opts.MaxDeathAge)
	}

	rows, err := j.q.ListDeathsAwaitingObituary(ctx, sqlitedb.ListDeathsAwaitingObituaryParams{
		SettledBefore: time.Now().Add(-ingest.DeathMergeWindow).UnixMilli(),
		AnnounceAfter: announceAfter,
		MaxAttempts:   int64(j.opts.MaxAttempts),
		MaxRows:       int64(j.opts.MaxPerRun),
	})
	if err != nil {
		return fmt.Errorf("list deaths awaiting obituary: %w", err)
	}
	if len(rows) == 0 {
		return nil
	}

	// One persona lookup for the batch. Changing personas mid-batch would
	// only make a run's output inconsistent for no benefit.
	persona, hasPersona, err := j.activePersona(ctx)
	if err != nil {
		return err
	}

	var errs []error
	for _, row := range rows {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := j.announce(ctx, DeathFromRow(row), persona, hasPersona); err != nil {
			j.logger.Error("obituary failed",
				"death_id", row.ID, "player", row.PlayerID, "err", err)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (j *Job) activePersona(ctx context.Context) (Persona, bool, error) {
	row, err := j.q.GetActivePersona(ctx)
	switch {
	case err == nil:
		return PersonaFromRow(row), true, nil
	case errors.Is(err, sql.ErrNoRows):
		// No persona configured. Not an error: deaths get the plain embed,
		// the same degradation an unset API key produces.
		return Persona{}, false, nil
	default:
		return Persona{}, false, fmt.Errorf("get active persona: %w", err)
	}
}

// announce writes up one death, or falls back to the plain embed.
func (j *Job) announce(ctx context.Context, d Death, persona Persona, hasPersona bool) error {
	character, err := repository.DeathCharacterName(ctx, j.db, d.WorldID, d.PlayerID, d.DiedAt.UnixMilli(), ingest.DeathMergeWindow.Milliseconds())
	if err != nil {
		return err
	}
	d.DisplayName = repository.SurvivorName(d.DisplayName, character)
	if !j.gen.Enabled() || !hasPersona {
		// The feature is off. This is the path an operator with no API key
		// takes on every death, and it must behave exactly as necroLog did
		// before obituaries existed.
		return j.fallback(ctx, d, "")
	}

	profile, err := LoadProfile(ctx, j.q, d)
	if err != nil {
		return err
	}

	result, err := j.gen.Generate(ctx, persona, profile)
	if err != nil {
		return j.recordFailure(ctx, d, err)
	}

	// The obituary row and the outbox row commit together. A crash between
	// them would either announce a death with nothing recorded, or record one
	// that is never announced.
	return j.tx(ctx, func(q *sqlitedb.Queries, tx *sql.Tx) error {
		now := time.Now().UnixMilli()
		if err := q.UpsertObituaryForWorld(ctx, sqlitedb.UpsertObituaryForWorldParams{
			WorldID:     d.WorldID,
			DeathID:     d.ID,
			PersonaID:   sql.NullInt64{Int64: persona.ID, Valid: persona.ID != 0},
			Status:      statusGenerated,
			Title:       result.Title,
			Body:        result.Body,
			Provider:    result.Provider,
			Model:       result.Model,
			Now:         now,
			GeneratedAt: sql.NullInt64{Int64: now, Valid: true},
		}); err != nil {
			return fmt.Errorf("upsert obituary: %w", err)
		}
		_, err := j.outbox.EnqueueTxForWorld(ctx, tx, d.WorldID, ObituaryEvent(d, persona, result.Title, result.Body))
		return err
	})
}

// recordFailure bumps the attempt count, and gives up when there is no point
// trying again.
func (j *Job) recordFailure(ctx context.Context, d Death, cause error) error {
	_, retryable := notify.IsRetryable(cause)
	refused := errors.Is(cause, llm.ErrRefused)

	// A refusal is permanent by nature: the same prompt earns the same
	// refusal, so retrying only spends the death's remaining attempts on a
	// foregone conclusion.
	permanent := refused || !retryable

	attempts, err := j.currentAttempts(ctx, d)
	if err != nil {
		return err
	}
	if permanent || attempts+1 >= int64(j.opts.MaxAttempts) {
		return j.fallback(ctx, d, cause.Error())
	}

	return j.q.RecordObituaryFailureForWorld(ctx, sqlitedb.RecordObituaryFailureForWorldParams{
		WorldID:   d.WorldID,
		DeathID:   d.ID,
		Status:    statusPending,
		LastError: truncate(cause.Error(), 500),
		Now:       time.Now().UnixMilli(),
	})
}

func (j *Job) currentAttempts(ctx context.Context, d Death) (int64, error) {
	row, err := j.q.GetObituaryForWorld(ctx, sqlitedb.GetObituaryForWorldParams{
		WorldID: d.WorldID, DeathID: d.ID,
	})
	switch {
	case err == nil:
		return row.Attempts, nil
	case errors.Is(err, sql.ErrNoRows):
		return 0, nil
	default:
		return 0, fmt.Errorf("get obituary: %w", err)
	}
}

// fallback marks the death as unwritable and announces it plainly.
//
// This is the promise that makes the whole feature safe to enable: whatever
// goes wrong with a model, a death is never silently unannounced. The row and
// the notification commit together for the same reason the success path does.
func (j *Job) fallback(ctx context.Context, d Death, cause string) error {
	return j.tx(ctx, func(q *sqlitedb.Queries, tx *sql.Tx) error {
		if err := q.RecordObituaryFailureForWorld(ctx, sqlitedb.RecordObituaryFailureForWorldParams{
			WorldID:   d.WorldID,
			DeathID:   d.ID,
			Status:    statusFailed,
			LastError: truncate(cause, 500),
			Now:       time.Now().UnixMilli(),
		}); err != nil {
			return fmt.Errorf("record obituary failure: %w", err)
		}
		_, err := j.outbox.EnqueueTxForWorld(ctx, tx, d.WorldID, PlainDeathEvent(d))
		return err
	})
}

func (j *Job) tx(ctx context.Context, fn func(*sqlitedb.Queries, *sql.Tx) error) error {
	tx, err := j.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful commit

	if err := fn(j.q.WithTx(tx), tx); err != nil {
		return err
	}
	return tx.Commit()
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max-3] + "..."
}
