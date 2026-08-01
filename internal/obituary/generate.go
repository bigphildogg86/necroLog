package obituary

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Dmetrikx/necrolog/internal/llm"
	"github.com/Dmetrikx/necrolog/internal/notify"
	sqlitedb "github.com/Dmetrikx/necrolog/internal/repository/sqlite"
)

// maxBodyRunes bounds what we accept back from a model.
//
// Discord's own embed-description limit is 4096 and the sink clamps to it, so
// this is not a correctness backstop -- it is a cost and taste one. A model
// that ignores its word limit and returns three pages should be cut here,
// where the result is still stored, rather than silently at render time.
const maxBodyRunes = 1500

// Persona is the voice an obituary is written in and the Discord identity it
// is posted under.
type Persona struct {
	ID           int64
	Name         string
	Username     string
	AvatarURL    string
	SystemPrompt string
}

// PersonaFromRow converts a stored persona.
func PersonaFromRow(p sqlitedb.Persona) Persona {
	return Persona{
		ID:           p.ID,
		Name:         p.Name,
		Username:     p.Username,
		AvatarURL:    p.AvatarUrl,
		SystemPrompt: p.SystemPrompt,
	}
}

// Result is one generated obituary and how it was produced.
type Result struct {
	Body     string
	Provider string
	Model    string
	Prompt   string
	Latency  time.Duration
}

// Generator writes obituaries. It holds the provider and nothing else: no
// database handle, no outbox. Persisting the result is the job's business, and
// keeping them apart is what lets the test harness generate a preview without
// writing anything at all.
type Generator struct {
	provider llm.Provider
}

func NewGenerator(p llm.Provider) *Generator { return &Generator{provider: p} }

// Enabled reports whether a provider is configured. A disabled generator is a
// valid state: deaths fall back to the plain embed.
func (g *Generator) Enabled() bool { return g != nil && g.provider != nil }

// ProviderName is the active provider, or "" when disabled.
func (g *Generator) ProviderName() string {
	if !g.Enabled() {
		return ""
	}
	return g.provider.Name()
}

// Generate writes one obituary.
//
// The returned Result carries the prompt as well as the prose, because the
// admin page's test harness shows both -- iterating on a persona means seeing
// what the model was actually asked.
func (g *Generator) Generate(ctx context.Context, p Persona, profile Profile) (Result, error) {
	if !g.Enabled() {
		return Result{}, fmt.Errorf("obituary: no llm provider configured")
	}

	prompt := BuildPrompt(profile)
	start := time.Now()

	resp, err := g.provider.Complete(ctx, llm.Request{
		System: p.SystemPrompt,
		User:   prompt,
	})
	latency := time.Since(start)
	if err != nil {
		// Deliberately not wrapped with extra context: the retryable marker
		// has to survive to the caller, and the provider's message already
		// names itself.
		return Result{Prompt: prompt, Latency: latency}, err
	}

	body := cleanBody(resp.Text)
	if body == "" {
		return Result{Prompt: prompt, Latency: latency},
			fmt.Errorf("%w: model returned only whitespace", llm.ErrRefused)
	}

	return Result{
		Body:     body,
		Provider: g.provider.Name(),
		Model:    resp.Model,
		Prompt:   prompt,
		Latency:  latency,
	}, nil
}

// cleanBody trims the wrappers models add around a short piece of prose even
// when told not to. Cheaper than a retry, and invisible when unnecessary.
func cleanBody(s string) string {
	s = strings.TrimSpace(s)

	// A model that treats "the obituary text alone" as "a quoted obituary".
	if len(s) >= 2 && strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`) &&
		!strings.Contains(s[1:len(s)-1], `"`) {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}

	return truncateRunes(s, maxBodyRunes)
}

func truncateRunes(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return strings.TrimSpace(string(r[:limit-1])) + "…"
}

// ObituaryEvent builds the notification for a generated obituary.
//
// The dedupe key names the occurrence -- this player, this instant of death --
// not the moment we got round to writing it up. A key built from time.Now()
// would re-announce the same death on every regenerate.
func ObituaryEvent(d Death, p Persona, body string) notify.Event {
	return notify.Event{
		Kind:       notify.KindPlayerObituary,
		Level:      notify.LevelInfo,
		DedupeKey:  fmt.Sprintf("obituary:%s:%d", d.PlayerID, d.DiedAt.UnixMilli()),
		Title:      deathTitle(d),
		Body:       body,
		Fields:     deathFields(d),
		URL:        "/players/" + d.PlayerID,
		Username:   p.Username,
		AvatarURL:  p.AvatarURL,
		OccurredAt: d.DiedAt,
	}
}

// PlainDeathEvent builds the fallback notification: the terse embed necroLog
// posted before obituaries existed.
//
// It carries the same dedupe key ingest used to use, so a death announced this
// way collapses with any legacy pending row for the same occurrence rather
// than posting twice.
func PlainDeathEvent(d Death) notify.Event {
	return notify.Event{
		Kind:       notify.KindPlayerDeath,
		Level:      notify.LevelInfo,
		DedupeKey:  fmt.Sprintf("death:%s:%d", d.PlayerID, d.DiedAt.UnixMilli()),
		Title:      deathTitle(d),
		Fields:     deathFields(d),
		URL:        "/players/" + d.PlayerID,
		OccurredAt: d.DiedAt,
	}
}

func deathTitle(d Death) string {
	name := d.DisplayName
	if name == "" {
		name = d.PlayerID
	}
	if d.IsPvP {
		return name + " was killed by another player"
	}
	return name + " has died"
}

// deathFields are the structured facts shown beside the prose. They stay on
// the obituary rather than being folded entirely into the text: the model may
// paraphrase "three days" loosely, and someone reading the channel should be
// able to see the actual numbers.
func deathFields(d Death) []notify.Field {
	fields := []notify.Field{}
	if d.HoursAlive != nil {
		fields = append(fields, notify.Field{
			Name:   "Survived",
			Value:  FormatSurvival(*d.HoursAlive),
			Inline: true,
		})
	}
	if d.X != nil && d.Y != nil {
		fields = append(fields, notify.Field{
			Name:   "Location",
			Value:  fmt.Sprintf("%.0f, %.0f", *d.X, *d.Y),
			Inline: true,
		})
	}
	return fields
}
