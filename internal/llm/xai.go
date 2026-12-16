package llm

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
	cloudRequestTimeout = 60 * time.Second
	maxRetryAfter       = 60 * time.Second
	defaultMaxTokens    = 2048

	xaiDefaultBaseURL = "https://api.x.ai/v1"
)

// xaiProvider talks to xAI's OpenAI-compatible chat-completions endpoint over
// plain net/http.
//
// There is no SDK dependency here on purpose. The wire format is two JSON
// objects in each direction, which is less code than the adapter would be, and
// it matches how internal/notify/discord already speaks to a remote service.
// Pulling in an OpenAI SDK to override a base URL would be a larger dependency
// than the thing it replaces.
type xaiProvider struct {
	client    *http.Client
	apiKey    string
	baseURL   string
	model     string
	maxTokens int
}

func newXAI(cfg Config) *xaiProvider {
	model := cfg.Model
	if model == "" {
		model = DefaultModel(ProviderXAI)
	}
	maxTokens := cfg.MaxTokens
	if maxTokens <= 0 {
		maxTokens = defaultMaxTokens
	}
	return &xaiProvider{
		client:    &http.Client{Timeout: cloudRequestTimeout},
		apiKey:    cfg.APIKey,
		baseURL:   xaiDefaultBaseURL,
		model:     model,
		maxTokens: maxTokens,
	}
}

func (p *xaiProvider) Name() string { return ProviderXAI }

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type xaiMessage = chatMessage

type xaiRequest struct {
	Model     string       `json:"model"`
	Messages  []xaiMessage `json:"messages"`
	MaxTokens int          `json:"max_tokens,omitempty"`
}

type xaiResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		FinishReason string     `json:"finish_reason"`
		Message      xaiMessage `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (p *xaiProvider) Complete(ctx context.Context, r Request) (Response, error) {
	model := r.Model
	if model == "" {
		model = p.model
	}
	maxTokens := r.MaxTokens
	if maxTokens <= 0 {
		maxTokens = p.maxTokens
	}

	body, err := json.Marshal(xaiRequest{
		Model:     model,
		MaxTokens: maxTokens,
		Messages: []xaiMessage{
			{Role: "system", Content: r.System},
			{Role: "user", Content: r.User},
		},
	})
	if err != nil {
		return Response{}, fmt.Errorf("xai: marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(
		ctx, http.MethodPost, p.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return Response{}, fmt.Errorf("xai: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.apiKey)

	resp, err := p.client.Do(req)
	if err != nil {
		return Response{}, notify.Retryable(fmt.Errorf("xai: post: %w", err), 0)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Response{}, notify.Retryable(fmt.Errorf("xai: read response: %w", err), 0)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Response{}, classifyHTTPStatus(ProviderXAI, resp, raw)
	}

	var parsed xaiResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return Response{}, fmt.Errorf("xai: decode response: %w", err)
	}
	if parsed.Error != nil {
		return Response{}, fmt.Errorf("xai: %s", parsed.Error.Message)
	}
	if len(parsed.Choices) == 0 || parsed.Choices[0].Message.Content == "" {
		// Mirrors the Anthropic refusal branch: a 200 with nothing usable in
		// it. Retrying the same prompt produces the same nothing.
		return Response{}, fmt.Errorf("%w (finish reason %q)", ErrRefused, finishReason(parsed))
	}

	respModel := parsed.Model
	if respModel == "" {
		respModel = model
	}
	return Response{Text: parsed.Choices[0].Message.Content, Model: respModel}, nil
}

func finishReason(r xaiResponse) string {
	if len(r.Choices) == 0 {
		return ""
	}
	return r.Choices[0].FinishReason
}

// classifyHTTPStatus mirrors discord.Sink.Send: 429 and 5xx are worth another
// tick, everything else fails the same way forever.
func classifyHTTPStatus(provider string, resp *http.Response, body []byte) error {
	snippet := bytes.TrimSpace(body)
	if len(snippet) > 512 {
		snippet = snippet[:512]
	}
	err := fmt.Errorf("%s: returned %d: %s", provider, resp.StatusCode, snippet)

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return notify.Retryable(err, parseRetryAfter(resp.Header.Get("Retry-After")))
	}
	return err
}

// parseRetryAfter reads an integer-or-fractional-seconds Retry-After header.
// The HTTP-date form is not handled: no provider here sends it, and guessing
// wrong is worse than falling back to the drain interval.
func parseRetryAfter(h string) time.Duration {
	if h == "" {
		return 0
	}
	secs, err := strconv.ParseFloat(h, 64)
	if err != nil || secs <= 0 {
		return 0
	}
	d := time.Duration(secs * float64(time.Second))
	if d > maxRetryAfter {
		return maxRetryAfter
	}
	return d
}
