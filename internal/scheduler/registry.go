package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"sort"
	"sync"
	"time"
)

// ErrUnknownJob is returned by RunNow for a name that was never registered.
var ErrUnknownJob = errors.New("unknown job")

// Registry holds every background job the app runs, keyed by name.
//
// Registration is startup-only and Start must be called exactly once. Both
// are enforced rather than documented: a job registered after Start would
// silently never tick.
type Registry struct {
	logger *slog.Logger

	mu      sync.RWMutex
	jobs    map[string]*entry
	started bool
}

type entry struct {
	job      *Job
	interval time.Duration
}

func NewRegistry(logger *slog.Logger) *Registry {
	return &Registry{logger: logger, jobs: make(map[string]*entry)}
}

// Register adds a job. An interval <= 0 registers the job as manual-only: it
// is still triggerable through RunNow and still reports status, it just never
// ticks on its own. That is how a disabled data source degrades — the job
// stays visible on the admin page instead of vanishing.
//
// Panics on a duplicate name or on registration after Start, both of which
// are programmer errors that would otherwise surface as missing data.
func (r *Registry) Register(name string, interval time.Duration, fn func(ctx context.Context) error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.started {
		panic(fmt.Sprintf("scheduler: job %q registered after Start", name))
	}
	if _, dup := r.jobs[name]; dup {
		panic(fmt.Sprintf("scheduler: job %q registered twice", name))
	}

	r.jobs[name] = &entry{job: New(name, fn, r.logger), interval: interval}
}

// Start launches one goroutine per scheduled job. The goroutines exit when
// ctx is cancelled.
func (r *Registry) Start(ctx context.Context) {
	r.mu.Lock()
	if r.started {
		r.mu.Unlock()
		panic("scheduler: Start called twice")
	}
	r.started = true
	entries := make([]*entry, 0, len(r.jobs))
	for _, e := range r.jobs {
		entries = append(entries, e)
	}
	r.mu.Unlock()

	for _, e := range entries {
		if e.interval <= 0 {
			r.logger.Info("job registered without a schedule (manual only)", "job", e.job.Name())
			continue
		}
		go r.runLoop(ctx, e)
	}
}

// runLoop staggers each job by a random fraction of its interval before the
// first tick. Without it, every job registered at boot fires simultaneously on
// every multiple of the shortest interval, which on a 256mb machine means the
// RCON dial, the SFTP transfer, and the outbox drain all contend at once.
func (r *Registry) runLoop(ctx context.Context, e *entry) {
	jitter := time.Duration(rand.Int63n(int64(e.interval)))
	select {
	case <-ctx.Done():
		return
	case <-time.After(jitter):
	}
	e.job.RunLoop(ctx, e.interval)
}

// RunNow triggers a job by name, synchronously. Returns ErrUnknownJob for an
// unregistered name and ErrAlreadyRunning if a run is already in flight.
func (r *Registry) RunNow(ctx context.Context, name string) error {
	r.mu.RLock()
	e, ok := r.jobs[name]
	r.mu.RUnlock()

	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownJob, name)
	}
	return e.job.Run(ctx)
}

// Statuses returns a snapshot of every job, sorted by name so the admin page
// doesn't reorder itself on each poll.
func (r *Registry) Statuses() []Status {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]Status, 0, len(r.jobs))
	for _, e := range r.jobs {
		s := e.job.Status()
		if e.interval > 0 {
			s.Interval = e.interval.String()
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
