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

// maxTitleRunes bounds the headline. Discord's own embed-title limit is 256
// and the sink clamps to it; this is the taste limit, well under it, because a
// headline that wraps to three lines is not a headline.
const maxTitleRunes = 120

// titleMarker is the label the prompt asks the model to put its headline on.
const titleMarker = "TITLE:"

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
//
// Title is empty when the model ignored the response format. That is not an
// error -- the caller falls back to the static pool -- so nothing downstream
// may treat an empty Title as a failed generation.
type Result struct {
	Title    string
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

	rawTitle, rawBody := splitTitleBody(resp.Text)

	// The body is what the announcement is for: a response with a headline and
	// no prose is as empty as a blank one, and a refusal takes the same shape.
	body := cleanBody(rawBody)
	if body == "" {
		return Result{Prompt: prompt, Latency: latency},
			fmt.Errorf("%w: model returned only whitespace", llm.ErrRefused)
	}

	return Result{
		Title:    cleanTitle(rawTitle),
		Body:     body,
		Provider: g.provider.Name(),
		Model:    resp.Model,
		Prompt:   prompt,
		Latency:  latency,
	}, nil
}

// splitTitleBody separates the TITLE: line the prompt asks for from the prose
// under it.
//
// A model that ignores the format is not a failure. It returns ("", the whole
// response), the caller falls back to a pool headline, and the obituary still
// posts. Losing the flourish is acceptable; losing the obituary over a parse
// is not, which is why nothing here can error.
func splitTitleBody(s string) (title, body string) {
	rest := strings.TrimSpace(s)

	// Skip any blank lines the model opened with, so the marker is still found
	// on what is really the first line.
	for {
		line, after, _ := strings.Cut(rest, "\n")
		if strings.TrimSpace(line) != "" {
			break
		}
		if after == "" {
			return "", rest
		}
		rest = after
	}

	line, after, _ := strings.Cut(rest, "\n")

	// Models bold the label even when told not to: "**TITLE:** ...".
	marker := strings.TrimLeft(strings.TrimSpace(line), "*# ")
	if len(marker) < len(titleMarker) ||
		!strings.EqualFold(marker[:len(titleMarker)], titleMarker) {
		return "", rest
	}

	// TrimLeft closes out "**TITLE:**": the emphasis the model opened before
	// the label is closed after it.
	return strings.TrimLeft(marker[len(titleMarker):], "*"), after
}

// cleanTitle makes a model-written headline safe and sensible to put in an
// embed title.
//
// sanitize() is reused from the prompt side because the two jobs are the same
// one: flatten newlines and drop control characters. It matters here for a
// different reason -- the survivor's name is attacker-chosen and the model
// will echo it into the headline, so whatever comes back is no more trusted
// than what went in.
//
// An empty result is a valid answer, meaning "no headline"; the caller falls
// back to the pool.
func cleanTitle(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "*#")
	s = strings.TrimSpace(s)

	if len(s) >= 2 && strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`) &&
		!strings.Contains(s[1:len(s)-1], `"`) {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}

	return truncateRunes(sanitize(s), maxTitleRunes)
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
// An empty title means the model ignored the response format; the static pool
// covers for it rather than the announcement carrying no headline.
func ObituaryEvent(d Death, p Persona, title, body string) notify.Event {
	if title == "" {
		title = fallbackTitle(d)
	}
	return notify.Event{
		Kind:       notify.KindPlayerObituary,
		Level:      notify.LevelInfo,
		DedupeKey:  fmt.Sprintf("obituary:%s:%d", d.PlayerID, d.DiedAt.UnixMilli()),
		Title:      title,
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
		Title:      fallbackTitle(d),
		Fields:     deathFields(d),
		URL:        "/players/" + d.PlayerID,
		OccurredAt: d.DiedAt,
	}
}

// deathFields are the structured facts shown beside the prose. They stay on
// the obituary rather than being folded entirely into the text: the model may
// paraphrase "three days" loosely, and someone reading the channel should be
// able to see the actual numbers.
func deathFields(d Death) []notify.Field {
	fields := []notify.Field{}

	// A player kill used to be legible from the title, which always said so.
	// Now the headline is a euphemism -- "lost the argument" names no killer --
	// so the fact moves here, where a paraphrase cannot lose it.
	if d.IsPvP {
		killer := d.Killer
		if killer == "" {
			killer = "another player"
		}
		fields = append(fields, notify.Field{Name: "Killed by", Value: killer, Inline: true})
	}

	if d.HoursAlive != nil {
		fields = append(fields, notify.Field{
			Name:   "Survived",
			Value:  FormatSurvival(*d.HoursAlive),
			Inline: true,
		})
	}
	if d.ZombieKills != nil {
		fields = append(fields, notify.Field{Name: "Zombies killed", Value: fmt.Sprint(*d.ZombieKills), Inline: true})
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
