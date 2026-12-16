// Package discord delivers notify events through a webhook or a Discord bot.
//
// It is one Sink among however many the app ends up with: it knows how to
// render and POST an event and nothing about queueing, dedupe, retry
// scheduling, or which events are worth sending. All of that lives in
// internal/notify.
package discord

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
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
	BotToken    string
	BotChannel  string
	MentionRole string // pinged on Critical events; empty means never ping
	BaseURL     string // dashboard origin, for links back
}

// Sink posts events to a Discord destination.
type Sink struct {
	cfg      Config
	client   *http.Client
	endpoint string
}

// New returns a sink, or nil when no destination is configured. A nil Sink is a
// valid thing to hand to notify.NewDispatcher, which drops it.
func New(cfg Config) *Sink {
	endpoint := cfg.WebhookURL
	client := &http.Client{Timeout: requestTimeout}
	if cfg.BotToken != "" && cfg.BotChannel != "" {
		endpoint = "https://discord.com/api/v10/channels/" + cfg.BotChannel + "/messages"
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	if endpoint == "" {
		return nil
	}
	return &Sink{cfg: cfg, client: client, endpoint: endpoint}
}

func (s *Sink) Name() string { return "discord" }

// Send renders the event as an embed and posts it once. Retry scheduling is
// the dispatcher's job; this reports whether the failure is worth retrying and
// how long Discord asked us to wait.
func (s *Sink) Send(ctx context.Context, e notify.Event) error {
	body, err := json.Marshal(s.payload(e))
	if err != nil {
		return fmt.Errorf("marshal payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if s.cfg.BotToken != "" {
		req.Header.Set("Authorization", "Bot "+s.cfg.BotToken)
		req.Header.Set("User-Agent", "DiscordBot (https://github.com/Dmetrikx/necroLog, 1.0)")
	}

	resp, err := s.client.Do(req)
	if err != nil {
		// Transport errors are almost always transient (DNS, connection
		// reset, the 15s timeout).
		// A transport error can include the URL, including webhook secrets.
		if ctx.Err() != nil {
			return notify.Retryable(ctx.Err(), 0)
		}
		return notify.Retryable(errors.New("Discord transport request failed"), 0)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, resp.Body) // drain so the connection is reused
		return nil
	}

	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	err = fmt.Errorf("Discord returned HTTP %d", resp.StatusCode)

	// 429 and 5xx are worth another attempt. A 400 (malformed embed) or 404
	// (deleted webhook) will fail identically forever.
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return notify.Retryable(err, retryAfter(resp, snippet))
	}
	return err
}

func (s *Sink) payload(e notify.Event) webhookPayload {
	p := s.buildPayload(e)
	if s.cfg.BotToken != "" {
		// A bot message uses the existing bot's Discord identity. The
		// obituary persona, when present, still appears in the embed.
		p.Username, p.AvatarURL = "", ""
		if e.DedupeKey != "" {
			hash := sha256.Sum256([]byte("necrolog:" + s.cfg.BotChannel + ":" + e.DedupeKey))
			p.Nonce, p.EnforceNonce = fmt.Sprintf("%x", hash[:12]), true
		}
	}
	return p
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
