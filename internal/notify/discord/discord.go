// Package discord delivers notify events to a Discord incoming webhook.
//
// It is one Sink among however many the app ends up with: it knows how to
// render and POST an event and nothing about queueing, dedupe, retry
// scheduling, or which events are worth sending. All of that lives in
// internal/notify.
package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/Dmetrikx/necrolog/internal/notify"
)

const (
	requestTimeout = 15 * time.Second
	maxRetryAfter  = 60 * time.Second
)

// Config is what the sink needs from the app config.
type Config struct {
	WebhookURL  string
	MentionRole string // pinged on Critical events; empty means never ping
	BaseURL     string // dashboard origin, for links back
}

// Sink posts events to a Discord webhook.
type Sink struct {
	cfg    Config
	client *http.Client
}

// New returns a sink, or nil when no webhook is configured. A nil Sink is a
// valid thing to hand to notify.NewDispatcher, which drops it.
func New(cfg Config) *Sink {
	if cfg.WebhookURL == "" {
		return nil
	}
	return &Sink{cfg: cfg, client: &http.Client{Timeout: requestTimeout}}
}

func (s *Sink) Name() string { return "discord" }

// Send renders the event as an embed and posts it once. Retry scheduling is
// the dispatcher's job; this reports whether the failure is worth retrying and
// how long Discord asked us to wait.
func (s *Sink) Send(ctx context.Context, e notify.Event) error {
	body, err := json.Marshal(s.buildPayload(e))
	if err != nil {
		return fmt.Errorf("marshal payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		// Transport errors are almost always transient (DNS, connection
		// reset, the 15s timeout).
		return notify.Retryable(fmt.Errorf("post webhook: %w", err), 0)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, resp.Body) // drain so the connection is reused
		return nil
	}

	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	err = fmt.Errorf("webhook returned %d: %s", resp.StatusCode, bytes.TrimSpace(snippet))

	// 429 and 5xx are worth another attempt. A 400 (malformed embed) or 404
	// (deleted webhook) will fail identically forever.
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return notify.Retryable(err, retryAfter(resp, snippet))
	}
	return err
}

// retryAfter reads Discord's backoff hint. It prefers the JSON body's
// retry_after (seconds, fractional) and falls back to the Retry-After header,
// which is integer seconds and therefore rounds a 0.35s wait up to 1s.
func retryAfter(resp *http.Response, body []byte) time.Duration {
	var parsed struct {
		RetryAfter float64 `json:"retry_after"`
	}
	if err := json.Unmarshal(body, &parsed); err == nil && parsed.RetryAfter > 0 {
		return clampWait(time.Duration(parsed.RetryAfter * float64(time.Second)))
	}
	if h := resp.Header.Get("Retry-After"); h != "" {
		if secs, err := strconv.ParseFloat(h, 64); err == nil && secs > 0 {
			return clampWait(time.Duration(secs * float64(time.Second)))
		}
	}
	return 0
}

func clampWait(d time.Duration) time.Duration {
	if d > maxRetryAfter {
		return maxRetryAfter
	}
	return d
}
