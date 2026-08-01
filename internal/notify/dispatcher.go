package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"time"
)

const (
	// pacing between sends. Discord's webhook limit is roughly 5 requests per
	// 2 seconds; 500ms stays under it without needing a token bucket.
	defaultPace = 500 * time.Millisecond

	// defaultBatch caps how many events one drain delivers. A backlog is
	// worked through over several drains rather than in one long burst that
	// would hold the job lock and delay everything else.
	defaultBatch = 20
)

// Dispatcher drains the outbox into every registered sink.
//
// It is driven by a scheduled job rather than its own goroutine, so it shares
// the overlap protection, status reporting, and manual-trigger endpoint that
// every other background job has.
type Dispatcher struct {
	outbox *Outbox
	sinks  []Sink
	logger *slog.Logger

	pace  time.Duration
	batch int
}

func NewDispatcher(outbox *Outbox, logger *slog.Logger, sinks ...Sink) *Dispatcher {
	// Drop nil sinks so callers can pass a constructor that returns nil when
	// its channel is unconfigured, without a nil check at every call site.
	//
	// The reflect check is not decoration. A constructor returning a typed
	// nil (*discord.Sink)(nil) becomes a NON-nil Sink interface the moment
	// it's assigned here, so `s != nil` alone lets an unconfigured channel
	// through — it then reports itself as configured and fails every send
	// against an empty URL.
	live := make([]Sink, 0, len(sinks))
	for _, s := range sinks {
		if s == nil || isNilPointer(s) {
			continue
		}
		live = append(live, s)
	}
	return &Dispatcher{
		outbox: outbox,
		sinks:  live,
		logger: logger,
		pace:   defaultPace,
		batch:  defaultBatch,
	}
}

// SinkNames lists the configured sinks, for the admin page.
func (d *Dispatcher) SinkNames() []string {
	names := make([]string, len(d.sinks))
	for i, s := range d.sinks {
		names[i] = s.Name()
	}
	return names
}

// Drain delivers pending events. It is the func registered as the
// "notify-drain" job.
//
// With no sinks configured it marks events delivered rather than leaving them
// pending forever: the outbox is then acting purely as an event record, and a
// queue that grows without bound would be a misleading alarm on the admin
// page.
func (d *Dispatcher) Drain(ctx context.Context) error {
	batch, err := d.outbox.claim(ctx, d.batch)
	if err != nil {
		return err
	}
	if len(batch) == 0 {
		return nil
	}

	var failures []error
	for i, p := range batch {
		if err := ctx.Err(); err != nil {
			// Shutdown mid-drain is fine: whatever is still pending stays
			// pending and the next start picks it up.
			return nil
		}

		if i > 0 {
			if !sleepCtx(ctx, d.pace) {
				return nil
			}
		}

		if err := d.deliver(ctx, p); err != nil {
			failures = append(failures, err)
		}
	}

	return errors.Join(failures...)
}

// deliver sends one event to every sink and records the outcome. A single
// sink failing does not stop the others — one broken webhook should not
// silence a second channel.
func (d *Dispatcher) deliver(ctx context.Context, p pending) error {
	var sinkErrs []error
	retryable := false

	for _, s := range d.sinks {
		if err := s.Send(ctx, p.event); err != nil {
			if _, ok := IsRetryable(err); ok {
				retryable = true
			}
			sinkErrs = append(sinkErrs, fmt.Errorf("%s: %w", s.Name(), err))
		}
	}

	if len(sinkErrs) == 0 {
		if err := d.outbox.markDelivered(ctx, p.id); err != nil {
			return err
		}
		d.logger.Info("notification delivered",
			"kind", p.event.Kind, "dedupe_key", p.event.DedupeKey, "sinks", len(d.sinks))
		return nil
	}

	cause := errors.Join(sinkErrs...)

	// A non-retryable failure (a malformed payload, a revoked webhook) will
	// fail identically forever. Burn the remaining attempts immediately so it
	// stops occupying a slot in every drain.
	attempts := p.attempts
	if !retryable {
		attempts = maxAttempts - 1
	}

	if err := d.outbox.markFailed(ctx, p.id, attempts, cause); err != nil {
		return err
	}

	d.logger.Warn("notification delivery failed",
		"kind", p.event.Kind,
		"dedupe_key", p.event.DedupeKey,
		"attempt", p.attempts+1,
		"retryable", retryable,
		"err", cause)

	return nil // recorded on the row; not a job failure
}

// isNilPointer reports whether v holds a nil pointer, map, or slice behind a
// non-nil interface.
func isNilPointer(v any) bool {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Ptr, reflect.Map, reflect.Slice, reflect.Interface, reflect.Func:
		return rv.IsNil()
	default:
		return false
	}
}

// sleepCtx waits for d or until ctx is cancelled. It reports whether the full
// wait elapsed.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
