package notify

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Dmetrikx/necrolog/internal/repository"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := repository.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := repository.Migrate(db, nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// fakeSink records what it was asked to send and can be told to fail.
type fakeSink struct {
	mu   sync.Mutex
	sent []Event
	err  error
}

func (f *fakeSink) Name() string { return "fake" }

func (f *fakeSink) Send(_ context.Context, e Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, e)
	return nil
}

func (f *fakeSink) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

func (f *fakeSink) setErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

func sampleEvent(key string) Event {
	return Event{
		Kind:       KindPlayerDeath,
		Level:      LevelInfo,
		DedupeKey:  key,
		Title:      "Bob died",
		OccurredAt: time.Unix(1700000000, 0),
	}
}

func TestOutbox_EnqueueDedupes(t *testing.T) {
	ctx := context.Background()
	o := NewOutbox(testDB(t), nil)

	first, err := o.Enqueue(ctx, sampleEvent("death:1"))
	if err != nil || !first {
		t.Fatalf("first enqueue: new=%v err=%v", first, err)
	}

	// The same real-world occurrence, noticed again on the next poll.
	second, err := o.Enqueue(ctx, sampleEvent("death:1"))
	if err != nil {
		t.Fatalf("second enqueue: %v", err)
	}
	if second {
		t.Error("duplicate dedupe_key was recorded as new")
	}

	n, err := o.PendingCount(ctx)
	if err != nil {
		t.Fatalf("PendingCount: %v", err)
	}
	if n != 1 {
		t.Errorf("pending = %d, want 1", n)
	}
}

func TestOutbox_RequiresDedupeKey(t *testing.T) {
	e := sampleEvent("")
	if _, err := NewOutbox(testDB(t), nil).Enqueue(context.Background(), e); err == nil {
		t.Fatal("expected an error for an empty dedupe key")
	}
}

func TestOutbox_RespectsEnabledKinds(t *testing.T) {
	ctx := context.Background()
	o := NewOutbox(testDB(t), []string{KindServerDown})

	if o.KindEnabled(KindPlayerDeath) {
		t.Error("player.death should be disabled by the allowlist")
	}

	newRow, err := o.Enqueue(ctx, sampleEvent("death:1"))
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if newRow {
		t.Error("a disabled kind was enqueued")
	}

	n, _ := o.PendingCount(ctx)
	if n != 0 {
		t.Errorf("pending = %d, want 0", n)
	}
}

func TestOutbox_EnqueueTxRollsBackWithItsTransaction(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	o := NewOutbox(db, nil)

	tx, err := db.Begin()
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if _, err := o.EnqueueTx(ctx, tx, sampleEvent("death:1")); err != nil {
		t.Fatalf("EnqueueTx: %v", err)
	}
	// The ingest that produced this alert failed, so the alert must vanish
	// with it — otherwise we announce a death we never recorded.
	if err := tx.Rollback(); err != nil {
		t.Fatalf("rollback: %v", err)
	}

	n, _ := o.PendingCount(ctx)
	if n != 0 {
		t.Errorf("pending = %d after rollback, want 0", n)
	}
}

func TestDispatcher_DeliversAndMarksDone(t *testing.T) {
	ctx := context.Background()
	o := NewOutbox(testDB(t), nil)
	sink := &fakeSink{}
	d := NewDispatcher(o, testLogger(), sink)
	d.pace = 0

	for _, k := range []string{"death:1", "death:2"} {
		if _, err := o.Enqueue(ctx, sampleEvent(k)); err != nil {
			t.Fatalf("enqueue: %v", err)
		}
	}

	if err := d.Drain(ctx); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if got := sink.count(); got != 2 {
		t.Fatalf("sink got %d events, want 2", got)
	}

	// A second drain must not re-send: this is the "restart never double
	// posts" guarantee.
	if err := d.Drain(ctx); err != nil {
		t.Fatalf("second Drain: %v", err)
	}
	if got := sink.count(); got != 2 {
		t.Errorf("second drain re-sent events: sink has %d, want 2", got)
	}

	n, _ := o.PendingCount(ctx)
	if n != 0 {
		t.Errorf("pending = %d after delivery, want 0", n)
	}
}

func TestDispatcher_DrainsNotificationsFromPriorWorld(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	if err := repository.ConfigureWorld(ctx, db, "rosewood", "Rosewood"); err != nil {
		t.Fatal(err)
	}
	o := NewOutbox(db, nil)
	if _, err := o.Enqueue(ctx, sampleEvent("death:rosewood:1")); err != nil {
		t.Fatal(err)
	}
	if err := repository.ConfigureWorld(ctx, db, "muldraugh", "Muldraugh"); err != nil {
		t.Fatal(err)
	}

	sink := &fakeSink{}
	d := NewDispatcher(o, testLogger(), sink)
	d.pace = 0
	if err := d.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if sink.count() != 1 {
		t.Fatalf("delivered %d notifications, want 1", sink.count())
	}
	if pending, err := o.PendingCount(ctx); err != nil || pending != 0 {
		t.Fatalf("pending = %d, err = %v", pending, err)
	}
}

func TestDispatcher_RetryableFailureStaysPending(t *testing.T) {
	ctx := context.Background()
	o := NewOutbox(testDB(t), nil)
	sink := &fakeSink{}
	sink.setErr(Retryable(errors.New("429 slow down"), time.Second))
	d := NewDispatcher(o, testLogger(), sink)
	d.pace = 0

	if _, err := o.Enqueue(ctx, sampleEvent("death:1")); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if err := d.Drain(ctx); err != nil {
		t.Fatalf("Drain: %v", err)
	}

	n, _ := o.PendingCount(ctx)
	if n != 1 {
		t.Fatalf("pending = %d after a retryable failure, want 1", n)
	}

	// Once the sink recovers, the same event is delivered — not lost.
	sink.setErr(nil)
	if err := d.Drain(ctx); err != nil {
		t.Fatalf("Drain after recovery: %v", err)
	}
	if got := sink.count(); got != 1 {
		t.Errorf("sink got %d events after recovery, want 1", got)
	}
	if n, _ := o.PendingCount(ctx); n != 0 {
		t.Errorf("pending = %d after recovery, want 0", n)
	}
}

func TestDispatcher_PermanentFailureStopsRetrying(t *testing.T) {
	ctx := context.Background()
	o := NewOutbox(testDB(t), nil)
	sink := &fakeSink{}
	sink.setErr(errors.New("404 unknown webhook"))
	d := NewDispatcher(o, testLogger(), sink)
	d.pace = 0

	if _, err := o.Enqueue(ctx, sampleEvent("death:1")); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if err := d.Drain(ctx); err != nil {
		t.Fatalf("Drain: %v", err)
	}

	// A deleted webhook fails identically forever; it must not occupy a slot
	// in every future drain.
	if n, _ := o.PendingCount(ctx); n != 0 {
		t.Errorf("pending = %d after a permanent failure, want 0", n)
	}
}

func TestDispatcher_RetriesAreBounded(t *testing.T) {
	ctx := context.Background()
	o := NewOutbox(testDB(t), nil)
	sink := &fakeSink{}
	sink.setErr(Retryable(errors.New("still down"), 0))
	d := NewDispatcher(o, testLogger(), sink)
	d.pace = 0

	if _, err := o.Enqueue(ctx, sampleEvent("death:1")); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	for i := 0; i < maxAttempts+2; i++ {
		if err := d.Drain(ctx); err != nil {
			t.Fatalf("Drain %d: %v", i, err)
		}
	}

	if n, _ := o.PendingCount(ctx); n != 0 {
		t.Errorf("pending = %d after exhausting retries, want 0", n)
	}
}

func TestDispatcher_NoSinksStillDrains(t *testing.T) {
	ctx := context.Background()
	o := NewOutbox(testDB(t), nil)

	// This is exactly how an unconfigured channel arrives from main.go: a
	// constructor returns a typed nil pointer, which becomes a NON-nil Sink
	// interface on assignment. If the dispatcher only checked `s != nil` it
	// would report the channel as configured and fail every send.
	var unconfigured *fakeSink
	d := NewDispatcher(o, testLogger(), unconfigured)
	d.pace = 0

	if names := d.SinkNames(); len(names) != 0 {
		t.Fatalf("typed-nil sink was kept: SinkNames = %v", names)
	}

	if _, err := o.Enqueue(ctx, sampleEvent("death:1")); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if err := d.Drain(ctx); err != nil {
		t.Fatalf("Drain: %v", err)
	}

	// With nowhere to send, the queue must not grow without bound — that
	// would show as a permanent false alarm on the admin page.
	if n, _ := o.PendingCount(ctx); n != 0 {
		t.Errorf("pending = %d with no sinks, want 0", n)
	}
	if len(d.SinkNames()) != 0 {
		t.Errorf("SinkNames = %v, want empty", d.SinkNames())
	}
}

func TestRetryable(t *testing.T) {
	if _, ok := IsRetryable(errors.New("plain")); ok {
		t.Error("a plain error should not be retryable")
	}
	wait, ok := IsRetryable(Retryable(errors.New("x"), 2*time.Second))
	if !ok {
		t.Fatal("wrapped error should be retryable")
	}
	if wait != 2*time.Second {
		t.Errorf("wait = %v, want 2s", wait)
	}
	if Retryable(nil, time.Second) != nil {
		t.Error("Retryable(nil) should stay nil")
	}
}
