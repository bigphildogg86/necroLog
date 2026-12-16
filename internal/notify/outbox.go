package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	sqlitedb "github.com/Dmetrikx/necrolog/internal/repository/sqlite"
)

// maxAttempts is how many times the drain job retries a single event before
// giving up. Past this the row is marked failed and stops consuming drains;
// it stays in the table as a record that something was meant to be sent.
const maxAttempts = 5

// Outbox is the durable queue between event producers and sinks.
//
// Producers call Enqueue — ideally inside the same transaction as the ingest
// that produced the event, via EnqueueTx — and return. Nothing leaves the
// process until the drain job picks it up.
type Outbox struct {
	db      *sql.DB
	q       *sqlitedb.Queries
	enabled map[string]bool // nil means every kind is enabled
}

// NewOutbox builds an outbox. enabledKinds is the operator's allowlist from
// NOTIFY_ENABLED_KINDS; empty enables everything.
func NewOutbox(db *sql.DB, enabledKinds []string) *Outbox {
	var enabled map[string]bool
	if len(enabledKinds) > 0 {
		enabled = make(map[string]bool, len(enabledKinds))
		for _, k := range enabledKinds {
			enabled[k] = true
		}
	}
	return &Outbox{db: db, q: sqlitedb.New(db), enabled: enabled}
}

// KindEnabled reports whether the operator has this kind switched on.
func (o *Outbox) KindEnabled(kind string) bool {
	return o.enabled == nil || o.enabled[kind]
}

// Enqueue records an event for delivery. It returns true if the event was
// newly recorded and false if its DedupeKey was already present — a
// disabled kind also returns false.
//
// The dedupe is the entire restart-safety story: a poll loop that recomputes
// the same outage every minute enqueues it once.
func (o *Outbox) Enqueue(ctx context.Context, e Event) (bool, error) {
	return o.enqueue(ctx, o.q, "", e)
}

// EnqueueTx is Enqueue against an open transaction, so the alert and the fact
// that caused it commit or roll back together. There is no window in which a
// death is recorded but its announcement is lost, or vice versa.
func (o *Outbox) EnqueueTx(ctx context.Context, tx *sql.Tx, e Event) (bool, error) {
	return o.enqueue(ctx, o.q.WithTx(tx), "", e)
}

// EnqueueTxForWorld records an event for an explicitly identified world.
func (o *Outbox) EnqueueTxForWorld(ctx context.Context, tx *sql.Tx, worldID string, e Event) (bool, error) {
	return o.enqueue(ctx, o.q.WithTx(tx), worldID, e)
}

func (o *Outbox) enqueue(ctx context.Context, q *sqlitedb.Queries, worldID string, e Event) (bool, error) {
	if !o.KindEnabled(e.Kind) {
		return false, nil
	}
	if e.DedupeKey == "" {
		return false, fmt.Errorf("notify: event %q has no dedupe key", e.Kind)
	}
	if e.Level == "" {
		e.Level = LevelInfo
	}
	if e.OccurredAt.IsZero() {
		e.OccurredAt = time.Now()
	}

	payload, err := json.Marshal(e)
	if err != nil {
		return false, fmt.Errorf("notify: marshal %q: %w", e.Kind, err)
	}

	createdAt := time.Now().UnixMilli()
	var rows int64
	if worldID == "" {
		rows, err = q.EnqueueNotification(ctx, sqlitedb.EnqueueNotificationParams{
			Kind: e.Kind, DedupeKey: e.DedupeKey, Level: string(e.Level),
			Payload: string(payload), CreatedAt: createdAt, OccurredAt: e.OccurredAt.UnixMilli(),
		})
	} else {
		rows, err = q.EnqueueNotificationForWorld(ctx, sqlitedb.EnqueueNotificationForWorldParams{
			WorldID: worldID, Kind: e.Kind, DedupeKey: e.DedupeKey, Level: string(e.Level),
			Payload: string(payload), CreatedAt: createdAt, OccurredAt: e.OccurredAt.UnixMilli(),
		})
	}
	if err != nil {
		return false, fmt.Errorf("notify: enqueue %q: %w", e.Kind, err)
	}
	return rows > 0, nil
}

// pending is one claimed row plus its decoded event.
type pending struct {
	id       int64
	attempts int64
	event    Event
}

// claim returns up to limit pending events, oldest occurrence first.
func (o *Outbox) claim(ctx context.Context, limit int) ([]pending, error) {
	rows, err := o.q.ClaimPendingNotifications(ctx, int64(limit))
	if err != nil {
		return nil, fmt.Errorf("notify: claim: %w", err)
	}

	out := make([]pending, 0, len(rows))
	for _, r := range rows {
		var e Event
		if err := json.Unmarshal([]byte(r.Payload), &e); err != nil {
			// A row we cannot decode will never become decodable. Fail it
			// permanently rather than blocking the queue behind it forever.
			_ = o.markFailed(ctx, r.ID, maxAttempts, fmt.Errorf("undecodable payload: %w", err))
			continue
		}
		out = append(out, pending{id: r.ID, attempts: r.Attempts, event: e})
	}
	return out, nil
}

func (o *Outbox) markDelivered(ctx context.Context, id int64) error {
	return o.q.MarkNotificationDelivered(ctx, sqlitedb.MarkNotificationDeliveredParams{
		DeliveredAt: sql.NullInt64{Int64: time.Now().UnixMilli(), Valid: true},
		ID:          id,
	})
}

// markFailed records an attempt. The row stays 'pending' — and therefore
// eligible for the next drain — until attempts reaches maxAttempts.
func (o *Outbox) markFailed(ctx context.Context, id, attempts int64, cause error) error {
	status := "pending"
	if attempts+1 >= maxAttempts {
		status = "failed"
	}
	return o.q.MarkNotificationFailed(ctx, sqlitedb.MarkNotificationFailedParams{
		Status:    status,
		LastError: truncate(cause.Error(), 500),
		ID:        id,
	})
}

// PendingCount reports how many events are waiting. Surfaced on the admin
// page: a number that only grows means the sink is broken.
func (o *Outbox) PendingCount(ctx context.Context) (int64, error) {
	return o.q.CountPendingNotifications(ctx)
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max-3] + "..."
}
