package discord

import (
	"fmt"
	"time"

	"github.com/Dmetrikx/necrolog/internal/notify"
)

// Embed colors, keyed by event level and then by kind for the few events that
// deserve their own identity.
const (
	colorInfo     = 0x6366f1 // indigo, matching the dashboard's --color-primary
	colorWarning  = 0xf59e0b
	colorCritical = 0xef4444
	colorDeath    = 0x71717a // slate: a death is expected, not an incident
	colorRecovery = 0x4ade80
)

type webhookPayload struct {
	Username string  `json:"username,omitempty"`
	Embeds   []embed `json:"embeds"`

	// AllowedMentions is always non-nil with an empty Parse list, which
	// disables every mention Discord would otherwise infer from the text.
	// Event bodies contain player-controlled strings — a survivor named
	// "@everyone" must not be able to ping the server.
	AllowedMentions allowedMentions `json:"allowed_mentions"`

	Content string `json:"content,omitempty"`
}

type allowedMentions struct {
	Parse []string `json:"parse"`
	Roles []string `json:"roles,omitempty"`
}

type embed struct {
	Title       string       `json:"title,omitempty"`
	Description string       `json:"description,omitempty"`
	URL         string       `json:"url,omitempty"`
	Color       int          `json:"color,omitempty"`
	Fields      []embedField `json:"fields,omitempty"`
	Timestamp   string       `json:"timestamp,omitempty"`
	Footer      *embedFooter `json:"footer,omitempty"`
}

type embedField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline,omitempty"`
}

type embedFooter struct {
	Text string `json:"text"`
}

// buildPayload renders an event. It is pure: same event and config in, same
// bytes out, no clock and no network. That is what makes the rendering
// testable without a webhook.
func (s *Sink) buildPayload(e notify.Event) webhookPayload {
	fields := make([]embedField, 0, len(e.Fields))
	for _, f := range e.Fields {
		fields = append(fields, embedField{Name: f.Name, Value: f.Value, Inline: f.Inline})
	}

	url := e.URL
	if url != "" && s.cfg.BaseURL != "" && url[0] == '/' {
		url = s.cfg.BaseURL + url
	} else if url != "" && url[0] == '/' {
		// A relative link with no configured origin would render as a broken
		// embed URL. Drop it rather than ship a dead link.
		url = ""
	}

	p := webhookPayload{
		Username: "necroLog",
		Embeds: []embed{{
			Title:       e.Title,
			Description: e.Body,
			URL:         url,
			Color:       colorFor(e),
			Fields:      fields,
			Timestamp:   timestamp(e.OccurredAt),
			Footer:      &embedFooter{Text: e.Kind},
		}},
		AllowedMentions: allowedMentions{Parse: []string{}},
	}

	// Role pings are opt-in and reserved for Critical events — the server
	// being down, not a player dying at 3am.
	if e.Level == notify.LevelCritical && s.cfg.MentionRole != "" {
		p.Content = fmt.Sprintf("<@&%s>", s.cfg.MentionRole)
		p.AllowedMentions.Roles = []string{s.cfg.MentionRole}
	}

	return p
}

func colorFor(e notify.Event) int {
	switch e.Kind {
	case notify.KindPlayerDeath:
		return colorDeath
	case notify.KindServerUp:
		return colorRecovery
	}
	switch e.Level {
	case notify.LevelCritical:
		return colorCritical
	case notify.LevelWarning:
		return colorWarning
	default:
		return colorInfo
	}
}

func timestamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
