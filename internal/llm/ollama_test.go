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

func newTestOllama(baseURL string) *ollamaProvider {
	p := newOllama(Config{
		Provider: ProviderOllama, BaseURL: baseURL, Model: "qwen-test",
		OllamaKeepAlive: "10m",
	})
	return p
}

func TestOllamaCompleteSendsExpectedRequest(t *testing.T) {
	var gotBody ollamaRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %q, want POST", r.Method)
		}
		if r.URL.Path != "/api/chat" {
			t.Errorf("path = %q, want /api/chat", r.URL.Path)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", got)
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"model":"qwen-test:latest",
			"message":{"role":"assistant","content":"TITLE: A Short Life\nThey died as they lived."},
			"done":true,
			"done_reason":"stop"
		}`))
	}))
	defer srv.Close()

	resp, err := newTestOllama(srv.URL).Complete(context.Background(), Request{
		System: "you are the chronicler", User: "Bob died", MaxTokens: 512,
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if resp.Text != "TITLE: A Short Life\nThey died as they lived." {
		t.Errorf("Text = %q", resp.Text)
	}
	if resp.Model != "qwen-test:latest" {
		t.Errorf("Model = %q, want qwen-test:latest", resp.Model)
	}
	if gotBody.Model != "qwen-test" || gotBody.Stream {
		t.Errorf("request model/stream = %q/%v", gotBody.Model, gotBody.Stream)
	}
	if gotBody.Think {
		t.Error("request think = true, want false")
	}
	if gotBody.KeepAlive != "10m" {
		t.Errorf("request keep_alive = %q, want 10m", gotBody.KeepAlive)
	}
	if gotBody.Options.NumPredict != 512 {
		t.Errorf("num_predict = %d, want 512", gotBody.Options.NumPredict)
	}
	want := []ollamaMessage{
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

func TestOllamaCompleteErrorClassification(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		retryAfter string
		wantRetry  bool
		wantWait   time.Duration
	}{
		{name: "rate limited", status: http.StatusTooManyRequests, retryAfter: "2", wantRetry: true, wantWait: 2 * time.Second},
		{name: "server error", status: http.StatusServiceUnavailable, wantRetry: true},
		{name: "bad model", status: http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.retryAfter != "" {
					w.Header().Set("Retry-After", tt.retryAfter)
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(`{"error":"request failed"}`))
			}))
			defer srv.Close()

			_, err := newTestOllama(srv.URL).Complete(context.Background(), Request{User: "x"})
			if err == nil {
				t.Fatal("Complete: want error, got nil")
			}
			wait, retryable := notify.IsRetryable(err)
			if retryable != tt.wantRetry {
				t.Errorf("retryable = %v, want %v (err: %v)", retryable, tt.wantRetry, err)
			}
			if wait != tt.wantWait {
				t.Errorf("wait = %v, want %v", wait, tt.wantWait)
			}
		})
	}
}

func TestOllamaCompleteEmptyContentIsRefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"model":"qwen-test","message":{"role":"assistant","content":""},"done":true}`))
	}))
	defer srv.Close()

	_, err := newTestOllama(srv.URL).Complete(context.Background(), Request{User: "x"})
	if !errors.Is(err, ErrRefused) {
		t.Fatalf("err = %v, want ErrRefused", err)
	}
	if _, retryable := notify.IsRetryable(err); retryable {
		t.Error("an empty response must not be retryable")
	}
}

func TestOllamaCompleteTransportErrorIsRetryable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.Close()

	_, err := newTestOllama(srv.URL).Complete(context.Background(), Request{User: "x"})
	if err == nil {
		t.Fatal("want error")
	}
	if _, retryable := notify.IsRetryable(err); !retryable {
		t.Errorf("transport error must be retryable, got %v", err)
	}
}

func TestNewOllamaDoesNotRequireAPIKey(t *testing.T) {
	p, err := New(Config{Provider: ProviderOllama, BaseURL: "http://ollama:11434"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if p == nil || p.Name() != ProviderOllama {
		t.Fatalf("provider = %v, want ollama", p)
	}
	if got := p.(*ollamaProvider).client.Timeout; got != DefaultOllamaRequestTimeout {
		t.Fatalf("timeout = %v, want %v", got, DefaultOllamaRequestTimeout)
	}
}

func TestReloadingProviderUsesLatestConfig(t *testing.T) {
	var models []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body ollamaRequest
		_ = json.NewDecoder(r.Body).Decode(&body)
		models = append(models, body.Model)
		_, _ = w.Write([]byte(`{"model":"used","message":{"content":"done"}}`))
	}))
	defer srv.Close()

	model := "first"
	p := NewReloading(ProviderOllama, func() Config {
		return Config{Provider: ProviderOllama, BaseURL: srv.URL, Model: model}
	})
	if _, err := p.Complete(context.Background(), Request{User: "x"}); err != nil {
		t.Fatal(err)
	}
	model = "second"
	if _, err := p.Complete(context.Background(), Request{User: "x"}); err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0] != "first" || models[1] != "second" {
		t.Fatalf("models = %v", models)
	}
}
