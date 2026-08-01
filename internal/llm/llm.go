// Package llm is a two-method abstraction over the text-completion APIs this
// project can talk to.
//
// It exists for two reasons. The first is the obvious one: obituaries can be
// written by Anthropic or by xAI, chosen with a config knob, and neither
// vendor's SDK should leak into the code that builds prompts. The second is
// testing — Provider is the seam that lets every obituary test run against a
// fake instead of a live model. No test in this repository makes a real API
// call, the same rule the notification tests follow with a fake Sink.
//
// Retryability rides on the existing notify.Retryable protocol rather than a
// second one of its own. A rate-limited model and a rate-limited webhook are
// the same problem, and the job that owns both should not have to ask twice.
package llm

import (
	"context"
	"errors"
	"fmt"
)

// Provider names. These are the accepted values of OBITUARY_PROVIDER, so they
// are part of the operator-facing contract.
const (
	ProviderAnthropic = "anthropic"
	ProviderXAI       = "xai"
)

// Providers lists every implemented provider, for config validation and for
// the admin UI's dropdown.
func Providers() []string { return []string{ProviderAnthropic, ProviderXAI} }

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

// ErrRefused reports that the model declined to answer rather than failing.
//
// This is a successful HTTP response with no usable content, which is exactly
// the shape that panics a caller who reaches straight for the first content
// block. It is never worth retrying: the same prompt gets the same refusal, so
// the obituary is marked failed and the plain death embed goes out instead.
var ErrRefused = errors.New("llm: model refused the request")

// Config selects and configures a provider.
type Config struct {
	Provider  string
	APIKey    string
	Model     string
	MaxTokens int
}

// New builds the configured provider.
//
// An empty APIKey returns (nil, nil): the feature is off, which is a valid
// state, not an error. Callers check for nil the same way they check
// discord.New's result — a disabled source should be visible as disabled, not
// crash the process at startup.
func New(cfg Config) (Provider, error) {
	if cfg.APIKey == "" {
		return nil, nil
	}
	switch cfg.Provider {
	case ProviderAnthropic:
		return newAnthropic(cfg), nil
	case ProviderXAI:
		return newXAI(cfg), nil
	default:
		return nil, fmt.Errorf("llm: unknown provider %q (want one of %v)", cfg.Provider, Providers())
	}
}

// DefaultModel is the model used when OBITUARY_MODEL is unset. It is
// per-provider because there is no sensible shared default.
func DefaultModel(provider string) string {
	switch provider {
	case ProviderAnthropic:
		return "claude-opus-5"
	case ProviderXAI:
		return "grok-4"
	default:
		return ""
	}
}
