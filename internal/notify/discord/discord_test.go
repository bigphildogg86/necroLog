package discord

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Dmetrikx/necrolog/internal/notify"
)

func sample() notify.Event {
	return notify.Event{
		Kind:       notify.KindPlayerDeath,
		Level:      notify.LevelInfo,
		DedupeKey:  "death:1",
		Title:      "Bob was killed by a zombie",
		Body:       "Survived 3 days, 4 hours",
		Fields:     []notify.Field{{Name: "Cause", Value: "Zombie", Inline: true}},
		URL:        "/players/bob",
		OccurredAt: time.Unix(1700000000, 0).UTC(),
	}
}

func TestNew_NilWithoutWebhook(t *testing.T) {
	if New(Config{}) != nil {
		t.Fatal("New with no webhook URL should return nil")
	}
}

func TestBuildPayload_SuppressesMentions(t *testing.T) {
	s := New(Config{WebhookURL: "https://example.invalid/hook"})

	e := sample()
	// A player can name their survivor anything.
	e.Title = "@everyone was killed by a zombie"

	p := s.buildPayload(e)

	if p.AllowedMentions.Parse == nil {
		t.Fatal("AllowedMentions.Parse must be non-nil; a nil slice marshals to null and re-enables mentions")
	}
	if len(p.AllowedMentions.Parse) != 0 {
		t.Errorf("Parse = %v, want empty", p.AllowedMentions.Parse)
	}

	// The non-nil-ness has to survive marshalling, which is where it matters.
	body, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(body), `"allowed_mentions":{"parse":[]}`) {
		t.Errorf("marshalled payload does not disable mentions: %s", body)
	}
}

func TestBuildPayload_RoleMentionOnlyOnCritical(t *testing.T) {
	s := New(Config{WebhookURL: "https://example.invalid/hook", MentionRole: "12345"})

	if got := s.buildPayload(sample()).Content; got != "" {
		t.Errorf("info event pinged a role: content = %q", got)
	}

	e := sample()
	e.Kind = notify.KindServerDown
	e.Level = notify.LevelCritical
	p := s.buildPayload(e)

	if p.Content != "<@&12345>" {
		t.Errorf("critical event content = %q, want the role ping", p.Content)
	}
	if len(p.AllowedMentions.Roles) != 1 || p.AllowedMentions.Roles[0] != "12345" {
		t.Errorf("role not allowlisted: %v", p.AllowedMentions.Roles)
	}
}

func TestBuildPayload_NoRoleConfiguredMeansNoPing(t *testing.T) {
	s := New(Config{WebhookURL: "https://example.invalid/hook"})
	e := sample()
	e.Level = notify.LevelCritical

	if got := s.buildPayload(e).Content; got != "" {
		t.Errorf("pinged with no role configured: %q", got)
	}
}

func TestBuildPayload_AbsolutizesURL(t *testing.T) {
	s := New(Config{WebhookURL: "https://example.invalid/hook", BaseURL: "https://necrolog.fly.dev"})

	if got := s.buildPayload(sample()).Embeds[0].URL; got != "https://necrolog.fly.dev/players/bob" {
		t.Errorf("URL = %q, want the absolute form", got)
	}
}

func TestBuildPayload_DropsRelativeURLWithoutBase(t *testing.T) {
	s := New(Config{WebhookURL: "https://example.invalid/hook"})

	// A relative URL with no configured origin renders as a broken link.
	if got := s.buildPayload(sample()).Embeds[0].URL; got != "" {
		t.Errorf("URL = %q, want it dropped", got)
	}
}

func TestBuildPayload_ColorsByKindThenLevel(t *testing.T) {
	s := New(Config{WebhookURL: "https://example.invalid/hook"})

	cases := []struct {
		name string
		kind string
		lvl  notify.Level
		want int
	}{
		{"death", notify.KindPlayerDeath, notify.LevelInfo, colorDeath},
		{"recovery", notify.KindServerUp, notify.LevelInfo, colorRecovery},
		{"outage", notify.KindServerDown, notify.LevelCritical, colorCritical},
		{"warning", notify.KindIngestFailed, notify.LevelWarning, colorWarning},
		{"plain", notify.KindPlayerJoin, notify.LevelInfo, colorInfo},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := sample()
			e.Kind, e.Level = tc.kind, tc.lvl
			if got := s.buildPayload(e).Embeds[0].Color; got != tc.want {
				t.Errorf("color = %#x, want %#x", got, tc.want)
			}
		})
	}
}

func TestSend_Success(t *testing.T) {
	var got webhookPayload
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got) //nolint:errcheck
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	s := New(Config{WebhookURL: srv.URL})
	if err := s.Send(context.Background(), sample()); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if len(got.Embeds) != 1 || got.Embeds[0].Title != sample().Title {
		t.Errorf("server received unexpected payload: %+v", got)
	}
}

func TestSend_RateLimitIsRetryableWithBodyHint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "1") // integer seconds, coarser
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"retry_after": 0.35}`)) //nolint:errcheck
	}))
	defer srv.Close()

	s := New(Config{WebhookURL: srv.URL})
	err := s.Send(context.Background(), sample())
	if err == nil {
		t.Fatal("expected an error on 429")
	}

	wait, ok := notify.IsRetryable(err)
	if !ok {
		t.Fatal("429 should be retryable")
	}
	// The JSON body is more precise than the header; prefer it.
	if wait != 350*time.Millisecond {
		t.Errorf("wait = %v, want 350ms from the JSON body", wait)
	}
}

func TestSend_RateLimitFallsBackToHeader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`rate limited`)) //nolint:errcheck
	}))
	defer srv.Close()

	s := New(Config{WebhookURL: srv.URL})
	wait, ok := notify.IsRetryable(s.Send(context.Background(), sample()))
	if !ok {
		t.Fatal("429 should be retryable")
	}
	if wait != 2*time.Second {
		t.Errorf("wait = %v, want 2s from the header", wait)
	}
}

func TestSend_RetryAfterIsClamped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"retry_after": 86400}`)) //nolint:errcheck
	}))
	defer srv.Close()

	s := New(Config{WebhookURL: srv.URL})
	wait, _ := notify.IsRetryable(s.Send(context.Background(), sample()))
	if wait != maxRetryAfter {
		t.Errorf("wait = %v, want it clamped to %v", wait, maxRetryAfter)
	}
}

func TestSend_ServerErrorIsRetryable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	s := New(Config{WebhookURL: srv.URL})
	if _, ok := notify.IsRetryable(s.Send(context.Background(), sample())); !ok {
		t.Error("5xx should be retryable")
	}
}

func TestSend_ClientErrorIsPermanent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"message": "Unknown Webhook"}`)) //nolint:errcheck
	}))
	defer srv.Close()

	s := New(Config{WebhookURL: srv.URL})
	err := s.Send(context.Background(), sample())
	if err == nil {
		t.Fatal("expected an error on 404")
	}
	// A deleted webhook will never start working; retrying is pure waste.
	if _, ok := notify.IsRetryable(err); ok {
		t.Error("404 should not be retryable")
	}
}

func TestSend_TransportErrorIsRetryable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close() // nothing listening now

	s := New(Config{WebhookURL: url})
	if _, ok := notify.IsRetryable(s.Send(context.Background(), sample())); !ok {
		t.Error("a transport error should be retryable")
	}
}
