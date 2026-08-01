package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/Dmetrikx/necrolog/internal/notify"
)

// newTestAnthropic points the SDK at a stub server. Nothing here reaches the
// real API.
func newTestAnthropic(baseURL string) *anthropicProvider {
	return &anthropicProvider{
		client: anthropic.NewClient(
			option.WithBaseURL(baseURL),
			option.WithAPIKey("test-key"),
			option.WithMaxRetries(0),
		),
		model:     "claude-test",
		maxTokens: defaultMaxTokens,
	}
}

func TestAnthropicCompleteReturnsText(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id": "msg_1", "type": "message", "role": "assistant",
			"model": "claude-test-0101", "stop_reason": "end_turn",
			"content": [{"type": "text", "text": "They died as they lived."}],
			"usage": {"input_tokens": 10, "output_tokens": 5}
		}`))
	}))
	defer srv.Close()

	resp, err := newTestAnthropic(srv.URL).Complete(context.Background(), Request{User: "Bob died"})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if resp.Text != "They died as they lived." {
		t.Errorf("Text = %q", resp.Text)
	}
	if resp.Model != "claude-test-0101" {
		t.Errorf("Model = %q, want the model the API reported", resp.Model)
	}
}

func TestAnthropicCompleteSendsExpectedRequest(t *testing.T) {
	// Asserts the wire shape, which is where the current Claude models are
	// unforgiving: temperature/top_p/top_k and a thinking budget_tokens are
	// all rejected outright rather than ignored, and effort lives inside
	// output_config rather than at the top level. Getting any of these wrong
	// is a 400 on every obituary, so it is worth pinning.
	var got map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"msg_1","type":"message","role":"assistant","model":"claude-test",
			"stop_reason":"end_turn","content":[{"type":"text","text":"ok"}],
			"usage":{"input_tokens":1,"output_tokens":1}
		}`))
	}))
	defer srv.Close()

	if _, err := newTestAnthropic(srv.URL).Complete(context.Background(), Request{
		System: "be grim", User: "Bob died", MaxTokens: 777,
	}); err != nil {
		t.Fatalf("Complete: %v", err)
	}

	for _, banned := range []string{"temperature", "top_p", "top_k"} {
		if _, present := got[banned]; present {
			t.Errorf("request carries %q, which current Claude models reject with a 400", banned)
		}
	}
	if thinking, ok := got["thinking"].(map[string]any); ok {
		if _, present := thinking["budget_tokens"]; present {
			t.Error("request carries thinking.budget_tokens, which is rejected with a 400")
		}
	}

	if got["max_tokens"] != float64(777) {
		t.Errorf("max_tokens = %v, want 777", got["max_tokens"])
	}

	// Effort belongs inside output_config, not at the top level.
	oc, ok := got["output_config"].(map[string]any)
	if !ok {
		t.Fatalf("no output_config in request: %v", got)
	}
	if oc["effort"] != "low" {
		t.Errorf("output_config.effort = %v, want low", oc["effort"])
	}

	// System is a block list, and the persona must land there rather than in
	// the user turn where a player-chosen name could sit beside it.
	sys, ok := got["system"].([]any)
	if !ok || len(sys) != 1 {
		t.Fatalf("system = %v, want one block", got["system"])
	}
	if block, _ := sys[0].(map[string]any); block["text"] != "be grim" {
		t.Errorf("system block = %v", sys[0])
	}

	msgs, ok := got["messages"].([]any)
	if !ok || len(msgs) != 1 {
		t.Fatalf("messages = %v, want one", got["messages"])
	}
	if m, _ := msgs[0].(map[string]any); m["role"] != "user" {
		t.Errorf("message role = %v, want user", msgs[0])
	}
}

func TestAnthropicCompleteRefusal(t *testing.T) {
	// The branch this test exists for: a refusal is HTTP 200 with an empty
	// content array. Code that reaches straight for Content[0] panics on the
	// first prompt that trips a classifier, and a player-chosen name is enough
	// to do it. It must also be permanent -- the same prompt earns the same
	// refusal, so retrying only spends the death's remaining attempts.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id": "msg_1", "type": "message", "role": "assistant",
			"model": "claude-test", "stop_reason": "refusal",
			"stop_details": {"type": "refusal", "explanation": "declined"},
			"content": [],
			"usage": {"input_tokens": 10, "output_tokens": 0}
		}`))
	}))
	defer srv.Close()

	_, err := newTestAnthropic(srv.URL).Complete(context.Background(), Request{User: "x"})
	if !errors.Is(err, ErrRefused) {
		t.Fatalf("err = %v, want ErrRefused", err)
	}
	if _, retryable := notify.IsRetryable(err); retryable {
		t.Error("a refusal must not be retryable")
	}
}

func TestAnthropicCompleteNoTextIsPermanent(t *testing.T) {
	// max_tokens spent entirely on thinking. Retrying spends it the same way.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id": "msg_1", "type": "message", "role": "assistant",
			"model": "claude-test", "stop_reason": "max_tokens",
			"content": [], "usage": {"input_tokens": 10, "output_tokens": 2048}
		}`))
	}))
	defer srv.Close()

	_, err := newTestAnthropic(srv.URL).Complete(context.Background(), Request{User: "x"})
	if err == nil {
		t.Fatal("want error")
	}
	if _, retryable := notify.IsRetryable(err); retryable {
		t.Errorf("want permanent, got retryable: %v", err)
	}
}

func TestAnthropicCompleteErrorClassification(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		wantRetry bool
	}{
		{"rate limited is retryable", http.StatusTooManyRequests, true},
		{"server error is retryable", http.StatusInternalServerError, true},
		{"overloaded is retryable", 529, true},
		{"bad model id is permanent", http.StatusBadRequest, false},
		{"bad key is permanent", http.StatusUnauthorized, false},
		{"missing model is permanent", http.StatusNotFound, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(`{"type":"error","error":{"type":"x","message":"nope"}}`))
			}))
			defer srv.Close()

			_, err := newTestAnthropic(srv.URL).Complete(context.Background(), Request{User: "x"})
			if err == nil {
				t.Fatal("want error")
			}
			if _, retryable := notify.IsRetryable(err); retryable != tt.wantRetry {
				t.Errorf("retryable = %v, want %v (err: %v)", retryable, tt.wantRetry, err)
			}
		})
	}
}
