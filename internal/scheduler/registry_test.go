package scheduler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"
)

func testRegistry() *Registry {
	return NewRegistry(slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestRegistry_RunNowUnknownJob(t *testing.T) {
	r := testRegistry()
	err := r.RunNow(context.Background(), "nope")
	if !errors.Is(err, ErrUnknownJob) {
		t.Fatalf("got %v, want ErrUnknownJob", err)
	}
}

func TestRegistry_RunNowExecutesJob(t *testing.T) {
	r := testRegistry()
	var calls atomic.Int32
	r.Register("job", 0, func(context.Context) error {
		calls.Add(1)
		return nil
	})

	if err := r.RunNow(context.Background(), "job"); err != nil {
		t.Fatalf("RunNow: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("job ran %d times, want 1", got)
	}
}

func TestRegistry_RunNowPropagatesError(t *testing.T) {
	r := testRegistry()
	sentinel := errors.New("boom")
	r.Register("job", 0, func(context.Context) error { return sentinel })

	if err := r.RunNow(context.Background(), "job"); !errors.Is(err, sentinel) {
		t.Fatalf("got %v, want %v", err, sentinel)
	}
}

func TestRegistry_StatusesAreSortedAndNamed(t *testing.T) {
	r := testRegistry()
	r.Register("zebra", time.Minute, func(context.Context) error { return nil })
	r.Register("apple", 0, func(context.Context) error { return nil })

	got := r.Statuses()
	if len(got) != 2 {
		t.Fatalf("got %d statuses, want 2", len(got))
	}
	if got[0].Name != "apple" || got[1].Name != "zebra" {
		t.Fatalf("statuses not sorted by name: %q, %q", got[0].Name, got[1].Name)
	}
	// A manual-only job reports no interval; a scheduled one reports its own.
	if got[0].Interval != "" {
		t.Errorf("manual job reported interval %q, want empty", got[0].Interval)
	}
	if got[1].Interval != "1m0s" {
		t.Errorf("scheduled job reported interval %q, want 1m0s", got[1].Interval)
	}
}

func TestRegistry_ManualOnlyJobNeverTicks(t *testing.T) {
	r := testRegistry()
	var calls atomic.Int32
	r.Register("manual", 0, func(context.Context) error {
		calls.Add(1)
		return nil
	})

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	r.Start(ctx)
	<-ctx.Done()

	if got := calls.Load(); got != 0 {
		t.Fatalf("manual-only job ran %d times, want 0", got)
	}
}

func TestRegistry_ScheduledJobTicks(t *testing.T) {
	r := testRegistry()
	ran := make(chan struct{}, 8)
	r.Register("ticker", 5*time.Millisecond, func(context.Context) error {
		select {
		case ran <- struct{}{}:
		default:
		}
		return nil
	})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	r.Start(ctx)

	select {
	case <-ran:
	case <-ctx.Done():
		t.Fatal("scheduled job never ran")
	}
}

func TestRegistry_DuplicateNamePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic on duplicate job name")
		}
	}()
	r := testRegistry()
	r.Register("dup", 0, func(context.Context) error { return nil })
	r.Register("dup", 0, func(context.Context) error { return nil })
}

func TestRegistry_RegisterAfterStartPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic when registering after Start")
		}
	}()
	r := testRegistry()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.Start(ctx)
	r.Register("late", 0, func(context.Context) error { return nil })
}
