// Package llm abstracts the text-completion APIs this project can use.
//
// Retryability rides on the existing notify.Retryable protocol rather than a
// second one of its own. A rate-limited model and a rate-limited webhook are
// the same problem, and the job that owns both should not have to ask twice.
package llm

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// DefaultOllamaRequestTimeout allows slower local GPUs to finish a bounded
// generation. Cloud providers retain their shorter provider-specific timeout.
const DefaultOllamaRequestTimeout = 3 * time.Minute

// Provider names. These are the accepted values of OBITUARY_PROVIDER, so they
// are part of the operator-facing contract.
const (
	ProviderAnthropic = "anthropic"
	ProviderXAI       = "xai"
	ProviderOllama    = "ollama"
)

// Providers lists every implemented provider, for config validation and for
// the admin UI's dropdown.
func Providers() []string { return []string{ProviderAnthropic, ProviderXAI, ProviderOllama} }

// Request is one completion. There is no conversation history: an obituary is
// a single shot, and nothing here needs multi-turn state.
type Request struct {
	// System is the persona — who is writing, and how.
	System string

	// User is the death being written up. It contains player-controlled
	// strings and is treated as data by the prompt builder, never as
	// instructions. See obituary.BuildPrompt.
	User string

	Model     string
	MaxTokens int
}

// Response is the generated text plus the model that actually produced it.
// The model is recorded on the obituary row: when a run produces something
// odd months later, knowing which model wrote it is the first question.
type Response struct {
	Text  string
	Model string
}

// Provider is one text-completion backend.
type Provider interface {
	// Name is the provider id, e.g. "anthropic". It is stored alongside
	// generated obituaries and shown in the admin UI.
	Name() string

	// Complete returns the model's text. A failure worth retrying must be
	// wrapped with notify.Retryable; anything else is treated as permanent
	// and burns the death's remaining attempts in one go.
	Complete(ctx context.Context, r Request) (Response, error)
}

type reloadingProvider struct {
	name   string
	config func() Config
}

// NewReloading builds a provider facade that resolves its configuration for
// every completion. This lets authenticated, persisted settings take effect
// immediately without restarting scheduled jobs or the server.
func NewReloading(name string, config func() Config) Provider {
	return &reloadingProvider{name: name, config: config}
}

func (p *reloadingProvider) Name() string { return p.name }

func (p *reloadingProvider) Complete(ctx context.Context, r Request) (Response, error) {
	provider, err := New(p.config())
	if err != nil {
		return Response{}, err
	}
	if provider == nil {
		return Response{}, fmt.Errorf("llm: provider %q is disabled", p.name)
	}
	return provider.Complete(ctx, r)
}

// ErrRefused reports that the model declined to answer rather than failing.
//
// This is a successful HTTP response with no usable content, which is exactly
// the shape that panics a caller who reaches straight for the first content
// block. It is never worth retrying: the same prompt gets the same refusal, so
// the obituary is marked failed and the plain death embed goes out instead.
var ErrRefused = errors.New("llm: model refused the request")

// Config selects and configures a provider.
type Config struct {
	Provider        string
	APIKey          string
	BaseURL         string
	Model           string
	MaxTokens       int
	OllamaThink     bool
	OllamaKeepAlive string
	OllamaTimeout   time.Duration
}

// RequiresAPIKey reports whether a provider needs a cloud credential before it
// can be constructed. Local Ollama deployments are keyless.
func RequiresAPIKey(provider string) bool { return provider != ProviderOllama }

// New builds the configured provider.
//
// An empty APIKey returns (nil, nil) for cloud providers: the feature is off,
// which is a valid state, not an error. Ollama is local and keyless, so it is
// constructed without one. Callers check for nil the same way they check
// discord.New's result — a disabled source should be visible as disabled, not
// crash the process at startup.
func New(cfg Config) (Provider, error) {
	if RequiresAPIKey(cfg.Provider) && cfg.APIKey == "" {
		return nil, nil
	}
	switch cfg.Provider {
	case ProviderAnthropic:
		return newAnthropic(cfg), nil
	case ProviderXAI:
		return newXAI(cfg), nil
	case ProviderOllama:
		return newOllama(cfg), nil
	default:
		return nil, fmt.Errorf("llm: unknown provider %q (want one of %v)", cfg.Provider, Providers())
	}
}

// DefaultBaseURL is the local endpoint used when a provider supports an
// operator-configurable base URL.
func DefaultBaseURL(provider string) string {
	if provider == ProviderOllama {
		return "http://localhost:11434"
	}
	return ""
}

// DefaultModel is the model used when OBITUARY_MODEL is unset. It is
// per-provider because there is no sensible shared default.
func DefaultModel(provider string) string {
	switch provider {
	case ProviderAnthropic:
		return "claude-opus-5"
	case ProviderXAI:
		return "grok-4"
	case ProviderOllama:
		return "qwen3.5:9b"
	default:
		return ""
	}
}
