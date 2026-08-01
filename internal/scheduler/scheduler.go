// Package scheduler runs named funcs on fixed intervals — the shape needed
// for apps that periodically pull from an external source (poll RCON, fetch
// log deltas over SFTP, drain a notification outbox) rather than only
// reacting to HTTP requests.
//
// A Job is one overlap-safe unit of work. A Registry holds many of them, each
// with its own interval, and exposes them collectively so the dashboard can
// list their status and trigger them by name:
//
//	reg := scheduler.NewRegistry(logger)
//	reg.Register("rcon-poll", cfg.RCON.PollInterval, syncFn)
//	reg.Register("log-sync", cfg.Files.SyncInterval, ingestFn)
//	reg.Start(ctx)                       // one goroutine per job
//	reg.RunNow(ctx, "log-sync")          // manual trigger from an endpoint
//	reg.Statuses()                       // for GET /api/jobs
//
// If the loops need to tick while nobody has the dashboard open, set
// `min_machines_running = 1` in fly.toml — scale-to-zero otherwise stops the
// loops along with the machine.
package scheduler

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// ErrAlreadyRunning is returned by Run when a run is already in flight.
var ErrAlreadyRunning = errors.New("job already running")

// Status is a snapshot of a Job's most recent run, suitable for exposing
// over a status endpoint.
type Status struct {
	Name        string        `json:"name"`
	Interval    string        `json:"interval,omitempty"`
	Running     bool          `json:"running"`
	LastStarted time.Time     `json:"last_started,omitempty"`
	LastError   string        `json:"last_error,omitempty"`
	LastDur     time.Duration `json:"last_duration_ms,omitempty"`
}

// Job wraps a func so it can be triggered on a timer or on demand, without
// two calls ever overlapping.
type Job struct {
	name   string
	fn     func(ctx context.Context) error
	logger *slog.Logger

	runMu sync.Mutex // held for the duration of a run; TryLock prevents overlap

	stateMu sync.Mutex
	status  Status
}

func New(name string, fn func(ctx context.Context) error, logger *slog.Logger) *Job {
	return &Job{name: name, fn: fn, logger: logger}
}

// RunLoop calls Run every interval until ctx is cancelled. A run already in
// progress (e.g. triggered manually) is logged and skipped, not queued.
// interval <= 0 disables the loop — useful for a config value that defaults
// to "off".
func (j *Job) RunLoop(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := j.Run(ctx); err != nil && !errors.Is(err, ErrAlreadyRunning) {
				j.logger.Error("scheduled job failed", "job", j.name, "err", err)
			}
		}
	}
}

// Run executes the job once. Concurrent calls (e.g. a manual trigger racing
// the scheduled tick) return ErrAlreadyRunning rather than blocking.
func (j *Job) Run(ctx context.Context) error {
	if !j.runMu.TryLock() {
		return ErrAlreadyRunning
	}
	defer j.runMu.Unlock()

	start := time.Now()
	j.setRunning(true)

	err := j.fn(ctx)

	dur := time.Since(start)
	status := Status{Name: j.name, LastStarted: start, LastDur: dur}
	if err != nil {
		status.LastError = err.Error()
		j.logger.Error("job failed", "job", j.name, "err", err, "duration", dur)
	} else {
		j.logger.Info("job finished", "job", j.name, "duration", dur)
	}
	j.stateMu.Lock()
	j.status = status
	j.stateMu.Unlock()

	return err
}

func (j *Job) setRunning(running bool) {
	j.stateMu.Lock()
	j.status.Running = running
	j.stateMu.Unlock()
}

// Name returns the job's identifier.
func (j *Job) Name() string { return j.name }

// Status returns a snapshot of the job's current/last run.
func (j *Job) Status() Status {
	j.stateMu.Lock()
	defer j.stateMu.Unlock()
	s := j.status
	s.Name = j.name
	return s
}
