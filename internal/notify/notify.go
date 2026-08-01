// Package notify delivers alerts to one or more channels.
//
// The design constraint is that adding a new alert should be a config change
// and adding a new channel should be a new file — neither should require
// touching the delivery machinery. That comes from three separations:
//
//   - An Event is channel-agnostic. It says what happened, not what the
//     Discord embed should look like.
//   - A Sink renders and delivers an Event. Discord is one; a second channel
//     implements the same two methods.
//   - The Outbox sits between producers and sinks. Producers enqueue inside
//     their own transaction and return immediately; a scheduled drain job does
//     the network I/O.
//
// That last separation is load-bearing. In the predecessor project the notify
// callback ran inline on the sync goroutine while it held the sync lock, so a
// single slow webhook wedged ingestion permanently. Enqueueing is a local
// insert; it cannot block on anything remote.
package notify

import (
	"context"
	"errors"
	"time"
)

// Level classifies an event's urgency. Sinks map it to their own vocabulary
// (Discord picks an embed color and decides whether to ping a role).
type Level string

const (
	LevelInfo     Level = "info"
	LevelWarning  Level = "warning"
	LevelCritical Level = "critical"
)

// Known event kinds. These are the strings NOTIFY_ENABLED_KINDS filters on,
// so they are part of the operator-facing contract — renaming one silently
// disables whatever an operator had enabled.
const (
	KindPlayerDeath = "player.death"
	// KindPlayerObituary is the LLM-written version of a death. It replaces
	// KindPlayerDeath for a given death rather than accompanying it: the
	// obituary-generate job emits exactly one of the two, falling back to the
	// plain kind when generation fails permanently.
	KindPlayerObituary = "player.obituary"
	KindPlayerJoin     = "player.join"
	KindPlayerLeave    = "player.leave"
	KindServerUp       = "server.up"
	KindServerDown     = "server.down"
	KindIngestFailed   = "ingest.failed"
)

// Field is a labelled detail rendered alongside the event body.
type Field struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline,omitempty"`
}

// Event is one thing worth telling someone about.
type Event struct {
	Kind  string `json:"kind"`
	Level Level  `json:"level"`

	// DedupeKey must identify the real-world occurrence, not the moment we
	// noticed it. "server.down:<outage-start-ms>" is correct;
	// "server.down:<now>" re-alerts on every poll. The outbox enforces
	// uniqueness on this column, so getting it wrong means either duplicate
	// spam or a permanently suppressed alert.
	DedupeKey string `json:"dedupe_key"`

	Title  string  `json:"title"`
	Body   string  `json:"body,omitempty"`
	Fields []Field `json:"fields,omitempty"`

	// URL, if set, links back to the relevant dashboard page.
	URL string `json:"url,omitempty"`

	// Username and AvatarURL override the sink's default identity for this
	// one message, so an obituary can be posted by the persona that wrote it
	// rather than by "necroLog". Sinks that have no notion of a per-message
	// identity ignore both.
	//
	// Both are omitempty because the whole Event is JSON-marshalled into
	// notifications.payload: rows enqueued before these fields existed must
	// still round-trip.
	Username  string `json:"username,omitempty"`
	AvatarURL string `json:"avatar_url,omitempty"`

	OccurredAt time.Time `json:"occurred_at"`
}

// Sink renders and delivers events to one channel.
//
// Send must be safe to retry: the drain job calls it again on a transient
// failure, and a delivery that partially succeeded will be re-attempted whole.
type Sink interface {
	// Name identifies the sink in logs and errors.
	Name() string

	// Send delivers one event. Returning a retryable error (see Retryable)
	// leaves the event pending for another drain; any other error marks it
	// permanently failed.
	Send(ctx context.Context, e Event) error
}

// retryableError marks a failure the drain job should try again later.
type retryableError struct {
	err   error
	after time.Duration
}

func (r *retryableError) Error() string { return r.err.Error() }
func (r *retryableError) Unwrap() error { return r.err }

// Retryable wraps err to tell the drain job this failure is transient. after
// is a hint at how long to wait (e.g. a Retry-After header); zero means the
// caller picks.
func Retryable(err error, after time.Duration) error {
	if err == nil {
		return nil
	}
	return &retryableError{err: err, after: after}
}

// IsRetryable reports whether err was wrapped by Retryable, along with the
// requested wait.
func IsRetryable(err error) (time.Duration, bool) {
	var r *retryableError
	if errors.As(err, &r) {
		return r.after, true
	}
	return 0, false
}
