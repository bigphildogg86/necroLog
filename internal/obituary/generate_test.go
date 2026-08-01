package obituary

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Dmetrikx/necrolog/internal/llm"
	"github.com/Dmetrikx/necrolog/internal/notify"
)

func TestGenerateReturnsThePromptAlongsideTheProse(t *testing.T) {
	// The test harness shows both: iterating on a persona means seeing what
	// the model was actually asked, not just what came back.
	g := NewGenerator(&fakeProvider{text: "  Bob is gone.  "})

	got, err := g.Generate(context.Background(), Persona{SystemPrompt: "be grim"}, sampleProfile())
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if got.Body != "Bob is gone." {
		t.Errorf("Body = %q, want it trimmed", got.Body)
	}
	if !strings.Contains(got.Prompt, "name: Bob") {
		t.Errorf("Prompt was not returned:\n%s", got.Prompt)
	}
	if got.Provider != "fake" || got.Model != "fake-model-1" {
		t.Errorf("Provider/Model = %q/%q", got.Provider, got.Model)
	}
}

func TestGeneratePreservesRetryability(t *testing.T) {
	// The job decides whether to retry or fall back by inspecting this error.
	// Wrapping it in a way that hides the marker would turn every transient
	// rate limit into a permanent fallback.
	g := NewGenerator(&fakeProvider{err: notify.Retryable(errors.New("429"), 7*time.Second)})

	_, err := g.Generate(context.Background(), Persona{}, sampleProfile())
	if err == nil {
		t.Fatal("want error")
	}
	wait, retryable := notify.IsRetryable(err)
	if !retryable {
		t.Fatalf("retryable marker lost: %v", err)
	}
	if wait != 7*time.Second {
		t.Errorf("wait = %v, want 7s", wait)
	}
}

func TestGenerateTreatsWhitespaceAsRefusal(t *testing.T) {
	// A model that answers with nothing has not written an obituary, and
	// posting an empty embed is worse than falling back to the plain one.
	g := NewGenerator(&fakeProvider{text: "   \n\t "})

	_, err := g.Generate(context.Background(), Persona{}, sampleProfile())
	if !errors.Is(err, llm.ErrRefused) {
		t.Fatalf("err = %v, want ErrRefused", err)
	}
}

func TestGenerateDisabledWithoutProvider(t *testing.T) {
	g := NewGenerator(nil)
	if g.Enabled() {
		t.Error("a generator with no provider must report disabled")
	}
	if g.ProviderName() != "" {
		t.Errorf("ProviderName = %q, want empty", g.ProviderName())
	}
	if _, err := g.Generate(context.Background(), Persona{}, sampleProfile()); err == nil {
		t.Error("want an error when disabled")
	}
}

func TestCleanBody(t *testing.T) {
	tests := []struct {
		name     string
		in, want string
	}{
		{"trims", "  hello  ", "hello"},
		// Models wrap short prose in quotes even when told not to. Cheaper to
		// strip than to retry.
		{"unwraps a fully quoted body", `"Bob is gone."`, "Bob is gone."},
		{"leaves internal quotes alone", `He said "run" and then died.`, `He said "run" and then died.`},
		{"leaves a partially quoted body alone", `"Bob" is gone.`, `"Bob" is gone.`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cleanBody(tt.in); got != tt.want {
				t.Errorf("cleanBody(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}

	t.Run("caps a runaway response", func(t *testing.T) {
		got := cleanBody(strings.Repeat("é", maxBodyRunes*2))
		if n := len([]rune(got)); n > maxBodyRunes {
			t.Errorf("len = %d runes, want <= %d", n, maxBodyRunes)
		}
	})
}

func TestEventsShareADedupeKeyPerOccurrence(t *testing.T) {
	d := Death{
		PlayerID:    "bob",
		DisplayName: "Bob",
		DiedAt:      time.Unix(1700000000, 0).UTC(),
		HoursAlive:  f(50),
		X:           f(1), Y: f(2),
	}

	obit := ObituaryEvent(d, Persona{Username: "The Chronicler"}, "Gone.")
	plain := PlainDeathEvent(d)

	// The key names the occurrence -- this player, this instant -- not the
	// moment we got round to writing it up. A key built from time.Now() would
	// re-announce the same death on every regenerate.
	if obit.DedupeKey != "obituary:bob:1700000000000" {
		t.Errorf("obituary dedupe key = %q", obit.DedupeKey)
	}
	// The plain fallback reuses the key ingest used to emit, so it collapses
	// with any legacy pending row for the same death rather than double-posting.
	if plain.DedupeKey != "death:bob:1700000000000" {
		t.Errorf("plain dedupe key = %q", plain.DedupeKey)
	}

	if obit.OccurredAt != d.DiedAt {
		t.Errorf("OccurredAt = %v, want the time of death", obit.OccurredAt)
	}
	if obit.Body != "Gone." {
		t.Errorf("Body = %q", obit.Body)
	}
	// The structured facts stay alongside the prose: a model may paraphrase
	// "two days" loosely, and the channel should still show the real numbers.
	if len(obit.Fields) != 2 {
		t.Errorf("fields = %d, want Survived and Location", len(obit.Fields))
	}
	if plain.Username != "" {
		t.Error("the fallback embed must not claim a persona identity")
	}
}

func TestDeathTitleReflectsPvP(t *testing.T) {
	base := Death{PlayerID: "bob", DisplayName: "Bob"}
	if got := deathTitle(base); got != "Bob has died" {
		t.Errorf("title = %q", got)
	}

	pvp := base
	pvp.IsPvP = true
	if got := deathTitle(pvp); got != "Bob was killed by another player" {
		t.Errorf("pvp title = %q", got)
	}

	// user.txt records a death by name with no Steam ID, and a player who has
	// never fully connected has no roster row -- so the id is the last
	// resort, not an empty title.
	nameless := Death{PlayerID: "bob"}
	if got := deathTitle(nameless); got != "bob has died" {
		t.Errorf("nameless title = %q", got)
	}
}
