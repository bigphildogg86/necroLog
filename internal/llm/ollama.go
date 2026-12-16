package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Dmetrikx/necrolog/internal/notify"
)

type ollamaProvider struct {
	client    *http.Client
	baseURL   string
	model     string
	maxTokens int
	think     bool
	keepAlive string
}

func newOllama(cfg Config) *ollamaProvider {
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL(ProviderOllama)
	}
	model := cfg.Model
	if model == "" {
		model = DefaultModel(ProviderOllama)
	}
	maxTokens := cfg.MaxTokens
	if maxTokens <= 0 {
		maxTokens = defaultMaxTokens
	}
	timeout := cfg.OllamaTimeout
	if timeout <= 0 {
		timeout = DefaultOllamaRequestTimeout
	}
	return &ollamaProvider{
		client:    &http.Client{Timeout: timeout},
		baseURL:   baseURL,
		model:     model,
		maxTokens: maxTokens,
		think:     cfg.OllamaThink,
		keepAlive: cfg.OllamaKeepAlive,
	}
}

func (p *ollamaProvider) Name() string { return ProviderOllama }

type ollamaMessage = chatMessage

type ollamaOptions struct {
	NumPredict int `json:"num_predict,omitempty"`
}

type ollamaRequest struct {
	Model     string          `json:"model"`
	Messages  []ollamaMessage `json:"messages"`
	Stream    bool            `json:"stream"`
	Think     bool            `json:"think"`
	KeepAlive string          `json:"keep_alive,omitempty"`
	Options   ollamaOptions   `json:"options"`
}

type ollamaResponse struct {
	Model   string        `json:"model"`
	Message ollamaMessage `json:"message"`
	Error   string        `json:"error"`
}

func (p *ollamaProvider) Complete(ctx context.Context, r Request) (Response, error) {
	model := r.Model
	if model == "" {
		model = p.model
	}
	maxTokens := r.MaxTokens
	if maxTokens <= 0 {
		maxTokens = p.maxTokens
	}

	body, err := json.Marshal(ollamaRequest{
		Model: model,
		Messages: []ollamaMessage{
			{Role: "system", Content: r.System},
			{Role: "user", Content: r.User},
		},
		Stream:    false,
		Think:     p.think,
		KeepAlive: p.keepAlive,
		Options:   ollamaOptions{NumPredict: maxTokens},
	})
	if err != nil {
		return Response{}, fmt.Errorf("ollama: marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(
		ctx, http.MethodPost, p.baseURL+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return Response{}, fmt.Errorf("ollama: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return Response{}, notify.Retryable(fmt.Errorf("ollama: post: %w", err), 0)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Response{}, notify.Retryable(fmt.Errorf("ollama: read response: %w", err), 0)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Response{}, classifyHTTPStatus(ProviderOllama, resp, raw)
	}

	var parsed ollamaResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return Response{}, fmt.Errorf("ollama: decode response: %w", err)
	}
	if parsed.Error != "" {
		return Response{}, fmt.Errorf("ollama: %s", parsed.Error)
	}
	if strings.TrimSpace(parsed.Message.Content) == "" {
		return Response{}, fmt.Errorf("%w: ollama returned no message content", ErrRefused)
	}

	responseModel := parsed.Model
	if responseModel == "" {
		responseModel = model
	}
	return Response{Text: parsed.Message.Content, Model: responseModel}, nil
}
