package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Dmetrikx/necrolog/internal/notify"
)

// newTestXAI points the provider at a stub server. No test in this package
// talks to a real model.
func newTestXAI(baseURL string) *xaiProvider {
	p := newXAI(Config{Provider: ProviderXAI, APIKey: "test-key", Model: "grok-test"})
	p.baseURL = baseURL
	return p
}

func TestXAICompleteSendsExpectedRequest(t *testing.T) {
	var gotAuth, gotContentType string
	var gotBody xaiRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %q, want POST", r.Method)
		}
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path = %q, want /chat/completions", r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		gotContentType = r.Header.Get("Content-Type")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"model": "grok-test-0101",
			"choices": [{"finish_reason": "stop", "message": {"role": "assistant", "content": "They died as they lived."}}]
		}`))
	}))
	defer srv.Close()

	resp, err := newTestXAI(srv.URL).Complete(context.Background(), Request{
		System:    "you are the chronicler",
		User:      "Bob died",
		MaxTokens: 512,
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}

	if resp.Text != "They died as they lived." {
		t.Errorf("Text = %q", resp.Text)
	}
	// The model reported back, not the one requested: a provider that
	// resolves an alias should be recorded as what actually ran.
	if resp.Model != "grok-test-0101" {
		t.Errorf("Model = %q, want grok-test-0101", resp.Model)
	}
	if gotAuth != "Bearer test-key" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if gotContentType != "application/json" {
		t.Errorf("Content-Type = %q", gotContentType)
	}
	if gotBody.Model != "grok-test" {
		t.Errorf("request model = %q, want grok-test", gotBody.Model)
	}
	if gotBody.MaxTokens != 512 {
		t.Errorf("request max_tokens = %d, want 512", gotBody.MaxTokens)
	}

	want := []xaiMessage{
		{Role: "system", Content: "you are the chronicler"},
		{Role: "user", Content: "Bob died"},
	}
	if len(gotBody.Messages) != len(want) {
		t.Fatalf("messages = %d, want %d", len(gotBody.Messages), len(want))
	}
	for i := range want {
		if gotBody.Messages[i] != want[i] {
			t.Errorf("messages[%d] = %+v, want %+v", i, gotBody.Messages[i], want[i])
		}
	}
}

func TestXAICompleteErrorClassification(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		retryAfter  string
		body        string
		wantRetry   bool
		wantWait    time.Duration
		wantRefused bool
	}{
		{
			name: "rate limited is retryable with the hinted wait",
			// A 429 that we treat as permanent burns every remaining attempt
			// on a death in a single tick, for a condition that clears on its
			// own in seconds.
			status: http.StatusTooManyRequests, retryAfter: "3",
			body: `{"error":{"message":"slow down"}}`, wantRetry: true, wantWait: 3 * time.Second,
		},
		{
			name:   "server error is retryable",
			status: http.StatusBadGateway, body: "upstream boom", wantRetry: true,
		},
		{
			name:   "retry-after is clamped",
			status: http.StatusTooManyRequests, retryAfter: "99999",
			body: "{}", wantRetry: true, wantWait: maxRetryAfter,
		},
		{
			name: "bad request is permanent",
			// Usually a bad model id. Retrying an identical request forever
			// is pure cost.
			status: http.StatusBadRequest, body: `{"error":{"message":"unknown model"}}`,
		},
		{
			name:   "unauthorized is permanent",
			status: http.StatusUnauthorized, body: "bad key",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.retryAfter != "" {
					w.Header().Set("Retry-After", tt.retryAfter)
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()

			_, err := newTestXAI(srv.URL).Complete(context.Background(), Request{User: "x"})
			if err == nil {
				t.Fatal("Complete: want error, got nil")
			}

			wait, retryable := notify.IsRetryable(err)
			if retryable != tt.wantRetry {
				t.Errorf("retryable = %v, want %v (err: %v)", retryable, tt.wantRetry, err)
			}
			if tt.wantWait != 0 && wait != tt.wantWait {
				t.Errorf("wait = %v, want %v", wait, tt.wantWait)
			}
		})
	}
}

func TestXAICompleteEmptyChoicesIsRefusal(t *testing.T) {
	// A 200 with nothing usable in it. The caller must be able to tell this
	// apart from a transient failure, because retrying it produces the same
	// empty response and the death should fall back to the plain embed.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"model":"grok-test","choices":[]}`))
	}))
	defer srv.Close()

	_, err := newTestXAI(srv.URL).Complete(context.Background(), Request{User: "x"})
	if !errors.Is(err, ErrRefused) {
		t.Fatalf("err = %v, want ErrRefused", err)
	}
	if _, retryable := notify.IsRetryable(err); retryable {
		t.Error("a refusal must not be retryable")
	}
}

func TestXAICompleteTransportErrorIsRetryable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.Close() // nothing is listening

	_, err := newTestXAI(srv.URL).Complete(context.Background(), Request{User: "x"})
	if err == nil {
		t.Fatal("want error")
	}
	if _, retryable := notify.IsRetryable(err); !retryable {
		t.Errorf("transport error must be retryable, got %v", err)
	}
}

func TestNew(t *testing.T) {
	t.Run("no api key disables the provider", func(t *testing.T) {
		// Same nil-as-disabled contract discord.New uses. An unset key is a
		// valid state, not a startup failure.
		p, err := New(Config{Provider: ProviderAnthropic})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if p != nil {
			t.Errorf("provider = %v, want nil", p)
		}
	})

	t.Run("unknown provider is an error", func(t *testing.T) {
		if _, err := New(Config{Provider: "openai", APIKey: "k"}); err == nil {
			t.Error("want error for unknown provider")
		}
	})

	for _, name := range Providers() {
		t.Run(name, func(t *testing.T) {
			p, err := New(Config{Provider: name, APIKey: "k"})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if p == nil || p.Name() != name {
				t.Errorf("provider = %v, want one named %q", p, name)
			}
		})
	}
}

func TestDefaultModel(t *testing.T) {
	for _, name := range Providers() {
		if DefaultModel(name) == "" {
			t.Errorf("provider %q has no default model", name)
		}
	}
}
