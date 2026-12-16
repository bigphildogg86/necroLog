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

func TestBuildPayload_PersonaIdentity(t *testing.T) {
	s := New(Config{WebhookURL: "https://example.invalid/hook"})

	t.Run("defaults when the event carries no persona", func(t *testing.T) {
		p := s.buildPayload(sample())
		if p.Username != defaultUsername {
			t.Errorf("Username = %q, want %q", p.Username, defaultUsername)
		}
		if p.AvatarURL != "" {
			t.Errorf("AvatarURL = %q, want empty", p.AvatarURL)
		}

		// omitempty must actually elide avatar_url: Discord rejects an empty
		// string where it expects a URL.
		body, err := json.Marshal(p)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if strings.Contains(string(body), "avatar_url") {
			t.Errorf("payload should omit avatar_url entirely: %s", body)
		}
		// No avatar means no author block. One carrying a bare name would be a
		// second copy of the username and no visual weight at all.
		if p.Embeds[0].Author != nil {
			t.Errorf("author = %+v, want none without an avatar", p.Embeds[0].Author)
		}
		if strings.Contains(string(body), "author") {
			t.Errorf("payload should omit author entirely: %s", body)
		}
	})

	t.Run("overrides per message", func(t *testing.T) {
		e := sample()
		e.Kind = notify.KindPlayerObituary
		e.Username = "The Chronicler"
		e.AvatarURL = "https://example.invalid/chronicler.png"

		p := s.buildPayload(e)
		if p.Username != "The Chronicler" {
			t.Errorf("Username = %q", p.Username)
		}
		if p.AvatarURL != e.AvatarURL {
			t.Errorf("AvatarURL = %q", p.AvatarURL)
		}

		// The same avatar also goes inside the embed. The webhook-level one is
		// rendered small and beside the message; the author icon is what makes
		// the persona visible in the message itself.
		if p.Embeds[0].Author == nil {
			t.Fatal("want an author block carrying the persona avatar")
		}
		if p.Embeds[0].Author.IconURL != e.AvatarURL {
			t.Errorf("author icon_url = %q, want %q", p.Embeds[0].Author.IconURL, e.AvatarURL)
		}
		if p.Embeds[0].Author.Name != "The Chronicler" {
			t.Errorf("author name = %q", p.Embeds[0].Author.Name)
		}
	})
}

func TestBuildPayload_ClampsToDiscordLimits(t *testing.T) {
	// Discord answers an over-long embed with a 400, which the dispatcher
	// treats as permanent. Without clamping, a model that ignores its word
	// limit silently drops the death announcement altogether.
	s := New(Config{WebhookURL: "https://example.invalid/hook"})

	e := sample()
	e.Title = strings.Repeat("t", maxTitleLen+200)
	e.Body = strings.Repeat("a", maxDescriptionLen+500)
	e.Fields = make([]notify.Field, maxFields+10)
	for i := range e.Fields {
		e.Fields[i] = notify.Field{Name: "f", Value: strings.Repeat("b", maxFieldValueLen+50)}
	}

	p := s.buildPayload(e)

	// A model-written headline is as unbounded as the prose under it.
	if got := len([]rune(p.Embeds[0].Title)); got > maxTitleLen {
		t.Errorf("title = %d runes, want <= %d", got, maxTitleLen)
	}
	if got := len([]rune(p.Embeds[0].Description)); got > maxDescriptionLen {
		t.Errorf("description = %d runes, want <= %d", got, maxDescriptionLen)
	}
	if got := len(p.Embeds[0].Fields); got != maxFields {
		t.Errorf("fields = %d, want %d", got, maxFields)
	}
	for i, f := range p.Embeds[0].Fields {
		if got := len([]rune(f.Value)); got > maxFieldValueLen {
			t.Errorf("field[%d] value = %d runes, want <= %d", i, got, maxFieldValueLen)
		}
	}
}

func TestTruncate_DoesNotSplitRunes(t *testing.T) {
	// A byte-wise cut through a multi-byte rune produces invalid UTF-8, which
	// encoding/json turns into replacement characters in the posted body.
	out := truncate(strings.Repeat("é", 100), 10)
	if len([]rune(out)) != 10 {
		t.Errorf("len = %d runes, want 10", len([]rune(out)))
	}
	if !strings.HasSuffix(out, "…") {
		t.Errorf("truncated value should be marked as cut: %q", out)
	}
	if in := "short"; truncate(in, 10) != in {
		t.Error("a value under the limit must be returned unchanged")
	}
}

func TestRender_MatchesWhatSendWouldPost(t *testing.T) {
	// The test harness shows Render's output as "what would hit Discord". If
	// it drifts from buildPayload the preview stops being a preview.
	s := New(Config{WebhookURL: "https://example.invalid/hook", BaseURL: "https://necro.example"})
	e := sample()
	e.Username = "The Chronicler"

	rendered, err := s.Render(e)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}

	var got, want webhookPayload
	if err := json.Unmarshal(rendered, &got); err != nil {
		t.Fatalf("unmarshal rendered: %v", err)
	}
	compact, err := json.Marshal(s.buildPayload(e))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := json.Unmarshal(compact, &want); err != nil {
		t.Fatalf("unmarshal built: %v", err)
	}
	if got.Username != want.Username || got.AvatarURL != want.AvatarURL ||
		len(got.Embeds) != len(want.Embeds) || got.Embeds[0].Title != want.Embeds[0].Title {
		t.Errorf("Render output diverges from buildPayload:\n got %+v\nwant %+v", got, want)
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
		// An obituary is the same occurrence as a plain death and must not
		// look like a different class of event in the channel.
		{"obituary", notify.KindPlayerObituary, notify.LevelInfo, colorDeath},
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

func TestBotSendUsesAccountIdentityAndStableNonce(t *testing.T) {
	const channel = "123456789012345678"
	s := New(Config{BotChannel: channel, BotToken: "fixture.bot.token"})
	if s == nil || s.endpoint != "https://discord.com/api/v10/channels/"+channel+"/messages" {
		t.Fatal("bot is not configured for the channel message API")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bot fixture.bot.token" {
			t.Error("invalid bot authentication or method")
		}
		var got webhookPayload
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		if got.Username != "" || got.AvatarURL != "" || !got.EnforceNonce || len(got.Nonce) != 24 ||
			got.AllowedMentions.Parse == nil || len(got.AllowedMentions.Parse) != 0 || len(got.Embeds) != 1 ||
			got.Embeds[0].Author == nil || got.Embeds[0].Author.Name != "Chronicler" {
			t.Errorf("unexpected bot payload: %+v", got)
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	s.endpoint = srv.URL
	event := sample()
	event.Username, event.AvatarURL = "Chronicler", "https://example.invalid/avatar.png"
	if err := s.Send(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	first := s.payload(event).Nonce
	if first != s.payload(event).Nonce {
		t.Fatal("retry nonce did not remain stable")
	}
	event.DedupeKey = "death:2"
	if first == s.payload(event).Nonce {
		t.Fatal("different events shared a retry nonce")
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
