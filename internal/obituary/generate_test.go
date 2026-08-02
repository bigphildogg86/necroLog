package obituary

import (
	"context"
	"errors"
	"fmt"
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

	obit := ObituaryEvent(d, Persona{Username: "The Chronicler"}, "Bob is worm food", "Gone.")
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
	if obit.Title != "Bob is worm food" {
		t.Errorf("Title = %q, want the generated headline", obit.Title)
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

func TestDeathFieldsKeepThePvPFactOutOfTheProse(t *testing.T) {
	// The headline is a euphemism now -- "lost the argument" names no killer --
	// so who did it has to survive in the structured facts instead.
	d := Death{PlayerID: "bob", DisplayName: "Bob", IsPvP: true}

	got := deathFields(d)
	if len(got) != 1 || got[0].Name != "Killed by" || got[0].Value != "another player" {
		t.Fatalf("fields = %+v, want a Killed by field", got)
	}

	d.Killer = "Alice"
	if got := deathFields(d); got[0].Value != "Alice" {
		t.Errorf("Killed by = %q, want the named killer", got[0].Value)
	}

	if got := deathFields(Death{PlayerID: "bob"}); len(got) != 0 {
		t.Errorf("a zombie death should carry no Killed by field: %+v", got)
	}
}

func TestSplitTitleBody(t *testing.T) {
	tests := []struct {
		name             string
		in               string
		wantTitle        string
		wantBodyContains string
	}{
		{
			name:             "the shape the prompt asks for",
			in:               "TITLE: Bob is worm food\n\nBob lasted nine days.",
			wantTitle:        " Bob is worm food",
			wantBodyContains: "Bob lasted nine days.",
		},
		{
			name:             "bolded label",
			in:               "**TITLE:** Bob is worm food\n\nBob lasted nine days.",
			wantTitle:        " Bob is worm food",
			wantBodyContains: "Bob lasted nine days.",
		},
		{
			name:             "lowercase label",
			in:               "title: Bob is worm food\nBob lasted nine days.",
			wantTitle:        " Bob is worm food",
			wantBodyContains: "Bob lasted nine days.",
		},
		{
			name:             "leading blank lines",
			in:               "\n\nTITLE: Bob is worm food\n\nBob lasted nine days.",
			wantTitle:        " Bob is worm food",
			wantBodyContains: "Bob lasted nine days.",
		},
		{
			// A model that ignores the format still wrote an obituary. Losing
			// the flourish is fine; losing the obituary to a parse is not.
			name:             "no label at all",
			in:               "Bob lasted nine days.",
			wantTitle:        "",
			wantBodyContains: "Bob lasted nine days.",
		},
		{
			name:             "a label mentioned mid-prose is not a header",
			in:               "Bob lasted nine days.\nTITLE: not this one",
			wantTitle:        "",
			wantBodyContains: "TITLE: not this one",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			title, body := splitTitleBody(tt.in)
			if title != tt.wantTitle {
				t.Errorf("title = %q, want %q", title, tt.wantTitle)
			}
			if !strings.Contains(body, tt.wantBodyContains) {
				t.Errorf("body = %q, want it to contain %q", body, tt.wantBodyContains)
			}
		})
	}
}

func TestGenerateSplitsTheHeadlineFromTheProse(t *testing.T) {
	g := NewGenerator(&fakeProvider{text: "TITLE: Bob is worm food\n\nBob lasted nine days."})

	got, err := g.Generate(context.Background(), Persona{}, sampleProfile())
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if got.Title != "Bob is worm food" {
		t.Errorf("Title = %q", got.Title)
	}
	if got.Body != "Bob lasted nine days." {
		t.Errorf("Body = %q, want the headline stripped out of it", got.Body)
	}
}

func TestGenerateTreatsAHeadlineWithNoProseAsRefusal(t *testing.T) {
	// The announcement exists for the prose. A headline on its own is as empty
	// as a blank response, and a refusal takes exactly this shape.
	g := NewGenerator(&fakeProvider{text: "TITLE: Bob is worm food\n\n   "})

	if _, err := g.Generate(context.Background(), Persona{}, sampleProfile()); !errors.Is(err, llm.ErrRefused) {
		t.Fatalf("err = %v, want ErrRefused", err)
	}
}

func TestCleanTitle(t *testing.T) {
	tests := []struct {
		name     string
		in, want string
	}{
		{"trims", "  Bob is worm food  ", "Bob is worm food"},
		{"strips markdown emphasis", "**Bob is worm food**", "Bob is worm food"},
		{"unwraps quotes", `"Bob is worm food"`, "Bob is worm food"},
		{"leaves internal quotes alone", `Bob said "run"`, `Bob said "run"`},
		// The survivor's name is player-chosen and the model echoes it into the
		// headline, so what comes back is no more trusted than what went in.
		{"flattens a forged second line", "Bob is worm food\nand @everyone", "Bob is worm food and @everyone"},
		{"drops control characters", "Bob\x00 is worm food", "Bob is worm food"},
		{"empty stays empty", "   ", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cleanTitle(tt.in); got != tt.want {
				t.Errorf("cleanTitle(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}

	t.Run("caps a runaway headline", func(t *testing.T) {
		got := cleanTitle(strings.Repeat("é", maxTitleRunes*3))
		if n := len([]rune(got)); n > maxTitleRunes {
			t.Errorf("len = %d runes, want <= %d", n, maxTitleRunes)
		}
	})
}

func TestFallbackTitleIsStablePerDeath(t *testing.T) {
	d := Death{PlayerID: "bob", DisplayName: "Bob", DiedAt: time.Unix(1700000000, 0).UTC()}

	// Deterministic, not random: the harness preview must match what would
	// post, and a re-render must not disagree with the message already in the
	// channel.
	first := fallbackTitle(d)
	if second := fallbackTitle(d); first != second {
		t.Errorf("fallbackTitle is not stable: %q then %q", first, second)
	}
	if !strings.Contains(first, "Bob") {
		t.Errorf("title = %q, want the survivor's name in it", first)
	}
	if !inPool(deathTitlePool, first, "Bob") {
		t.Errorf("title = %q, want an entry from the zombie-death pool", first)
	}
}

func TestFallbackTitleVariesAcrossDeaths(t *testing.T) {
	// The point of the pool is that the channel stops reading as one repeated
	// string, so a hash that collapses to one entry is a silent failure.
	seen := map[string]bool{}
	for i := range 40 {
		seen[fallbackTitle(Death{
			PlayerID: "bob",
			DiedAt:   time.Unix(1700000000+int64(i)*97, 0).UTC(),
		})] = true
	}
	if len(seen) < 5 {
		t.Errorf("40 deaths produced only %d distinct titles", len(seen))
	}
}

func TestFallbackTitleReflectsPvP(t *testing.T) {
	d := Death{
		PlayerID: "bob", DisplayName: "Bob",
		DiedAt: time.Unix(1700000000, 0).UTC(), IsPvP: true,
	}
	if got := fallbackTitle(d); !inPool(pvpDeathTitlePool, got, "Bob") {
		t.Errorf("title = %q, want an entry from the pvp pool", got)
	}
}

func TestFallbackTitleFallsBackToTheID(t *testing.T) {
	// user.txt records a death by name with no Steam ID, and a player who has
	// never fully connected has no roster row -- so the id is the last resort,
	// not an empty title.
	got := fallbackTitle(Death{PlayerID: "bob", DiedAt: time.Unix(1700000000, 0).UTC()})
	if !strings.Contains(got, "bob") {
		t.Errorf("title = %q, want the player id in it", got)
	}
}

func TestObituaryEventFallsBackWhenTheModelSkippedTheHeadline(t *testing.T) {
	d := Death{PlayerID: "bob", DisplayName: "Bob", DiedAt: time.Unix(1700000000, 0).UTC()}

	got := ObituaryEvent(d, Persona{}, "", "Gone.")
	if got.Title == "" {
		t.Fatal("an obituary must never post without a headline")
	}
	if got.Title != fallbackTitle(d) {
		t.Errorf("Title = %q, want the pool headline for this death", got.Title)
	}
}

// inPool reports whether title is one of pool's entries rendered for name.
func inPool(pool []string, title, name string) bool {
	for _, f := range pool {
		if fmt.Sprintf(f, name) == title {
			return true
		}
	}
	return false
}
