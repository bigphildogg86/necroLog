package llm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/Dmetrikx/necrolog/internal/notify"
)

// anthropicProvider talks to the Claude Messages API through the official SDK.
type anthropicProvider struct {
	client    anthropic.Client
	model     string
	maxTokens int64
}

func newAnthropic(cfg Config) *anthropicProvider {
	model := cfg.Model
	if model == "" {
		model = DefaultModel(ProviderAnthropic)
	}
	maxTokens := int64(cfg.MaxTokens)
	if maxTokens <= 0 {
		maxTokens = defaultMaxTokens
	}
	return &anthropicProvider{
		client: anthropic.NewClient(
			option.WithAPIKey(cfg.APIKey),
			option.WithRequestTimeout(cloudRequestTimeout),
		),
		model:     model,
		maxTokens: maxTokens,
	}
}

func (p *anthropicProvider) Name() string { return ProviderAnthropic }

// Complete asks Claude for one obituary.
//
// Non-streaming is correct here: an obituary is a few hundred tokens, far
// below the point where a request risks an HTTP timeout mid-generation.
//
// Two parameter choices are load-bearing on current Claude models and will
// look wrong to anyone porting older code:
//
//   - No temperature, top_p, top_k, or thinking budget_tokens. Those are
//     rejected outright, not ignored.
//   - Effort low rather than thinking disabled. Thinking is on by default and
//     max_tokens caps thinking plus response text together, so the budget has
//     to leave room for both. Disabling thinking is the more expensive lever
//     in every sense: it is capped at high effort and makes the model more
//     likely to leak internal markup into the visible answer. Low effort with
//     thinking on is cheaper and better behaved.
func (p *anthropicProvider) Complete(ctx context.Context, r Request) (Response, error) {
	model := r.Model
	if model == "" {
		model = p.model
	}
	maxTokens := int64(r.MaxTokens)
	if maxTokens <= 0 {
		maxTokens = p.maxTokens
	}

	resp, err := p.client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     anthropic.Model(model),
		MaxTokens: maxTokens,
		System:    []anthropic.TextBlockParam{{Text: r.System}},
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock(r.User)),
		},
		OutputConfig: anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffortLow},
	})
	if err != nil {
		return Response{}, classifyAnthropicError(err)
	}

	// Check the stop reason before touching Content. A refusal is a
	// successful HTTP 200 whose content array is empty, so reaching for the
	// first block here is a panic waiting for the one prompt that trips a
	// classifier.
	if resp.StopReason == anthropic.StopReasonRefusal {
		return Response{}, fmt.Errorf("%w: %s", ErrRefused, resp.StopDetails.Explanation)
	}

	var text string
	for _, block := range resp.Content {
		if b, ok := block.AsAny().(anthropic.TextBlock); ok {
			text += b.Text
		}
	}
	if text == "" {
		// max_tokens spent entirely on thinking is the usual cause. Retrying
		// the same request would spend it the same way, so this is permanent.
		return Response{}, fmt.Errorf("anthropic: no text in response (stop_reason %q)", resp.StopReason)
	}

	return Response{Text: text, Model: string(resp.Model)}, nil
}

// classifyAnthropicError decides whether the drain-style retry loop should try
// again. The SDK returns one *anthropic.Error for every non-2xx response, so
// the status code is the discriminator.
func classifyAnthropicError(err error) error {
	var apiErr *anthropic.Error
	if !errors.As(err, &apiErr) {
		// Transport failure: DNS, connection reset, context deadline. Worth
		// another tick.
		return notify.Retryable(fmt.Errorf("anthropic: %w", err), 0)
	}

	wrapped := fmt.Errorf("anthropic: %w", err)
	switch {
	case apiErr.StatusCode == http.StatusTooManyRequests:
		return notify.Retryable(wrapped, retryAfterHeader(apiErr))
	case apiErr.StatusCode >= 500:
		return notify.Retryable(wrapped, 0)
	default:
		// 400 (bad model id, malformed request), 401, 403, 404. Retrying an
		// identical request cannot fix any of these.
		return wrapped
	}
}

func retryAfterHeader(apiErr *anthropic.Error) time.Duration {
	if apiErr.Response == nil {
		return 0
	}
	return parseRetryAfter(apiErr.Response.Header.Get("Retry-After"))
}
