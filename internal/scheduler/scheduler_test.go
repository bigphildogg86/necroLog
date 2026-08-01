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

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestRun_Success(t *testing.T) {
	var calls int32
	job := New("test", func(ctx context.Context) error {
		atomic.AddInt32(&calls, 1)
		return nil
	}, testLogger())

	if err := job.Run(context.Background()); err != nil {
		t.Fatalf("Run() = %v, want nil", err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	if status := job.Status(); status.Running || status.LastError != "" {
		t.Fatalf("status = %+v, want not running with no error", status)
	}
}

func TestRun_RecordsError(t *testing.T) {
	wantErr := errors.New("boom")
	job := New("test", func(ctx context.Context) error { return wantErr }, testLogger())

	if err := job.Run(context.Background()); !errors.Is(err, wantErr) {
		t.Fatalf("Run() = %v, want %v", err, wantErr)
	}
	if status := job.Status(); status.LastError != wantErr.Error() {
		t.Fatalf("status.LastError = %q, want %q", status.LastError, wantErr.Error())
	}
}

func TestRun_RejectsOverlap(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	job := New("test", func(ctx context.Context) error {
		close(started)
		<-release
		return nil
	}, testLogger())

	done := make(chan error, 1)
	go func() { done <- job.Run(context.Background()) }()
	<-started

	if err := job.Run(context.Background()); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("overlapping Run() = %v, want ErrAlreadyRunning", err)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first Run() = %v, want nil", err)
	}
}

func TestRunLoop_DisabledWhenIntervalNotPositive(t *testing.T) {
	var calls int32
	job := New("test", func(ctx context.Context) error {
		atomic.AddInt32(&calls, 1)
		return nil
	}, testLogger())

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	job.RunLoop(ctx, 0) // returns immediately

	if calls != 0 {
		t.Fatalf("calls = %d, want 0 when interval <= 0", calls)
	}
}

func TestRunLoop_TicksUntilCancelled(t *testing.T) {
	var calls int32
	job := New("test", func(ctx context.Context) error {
		atomic.AddInt32(&calls, 1)
		return nil
	}, testLogger())

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	job.RunLoop(ctx, 5*time.Millisecond)

	if calls < 2 {
		t.Fatalf("calls = %d, want at least 2 ticks in 25ms at 5ms interval", calls)
	}
}
