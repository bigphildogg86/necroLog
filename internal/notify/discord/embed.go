package discord

import (
	"encoding/json"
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

// defaultUsername is who posts when an event carries no persona of its own.
const defaultUsername = "necroLog"

// Discord's own limits. Exceeding either is a 400, which the dispatcher treats
// as permanent -- so an over-long body would burn every delivery attempt and
// drop the message rather than degrade it. Clamping matters more now that LLM
// prose lands in the embed description: a model that ignores its word limit
// must not be able to silence an alert.
const (
	maxDescriptionLen = 4096
	maxTitleLen       = 256
	maxFields         = 25
	maxFieldValueLen  = 1024
)

type webhookPayload struct {
	Username     string `json:"username,omitempty"`
	Nonce        string `json:"nonce,omitempty"`
	EnforceNonce bool   `json:"enforce_nonce,omitempty"`

	// AvatarURL overrides the webhook's configured avatar for this message.
	// Per-message username and avatar overrides are the reason this project
	// uses a webhook rather than a bot: a bot's identity is global and
	// rate limited, so one obituary persona would mean one bot.
	AvatarURL string `json:"avatar_url,omitempty"`

	Embeds []embed `json:"embeds"`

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
	Author      *embedAuthor `json:"author,omitempty"`
	Fields      []embedField `json:"fields,omitempty"`
	Timestamp   string       `json:"timestamp,omitempty"`
	Footer      *embedFooter `json:"footer,omitempty"`
}

// embedAuthor puts a name and a small round icon at the top of the embed. It
// is how the persona's face gets inside the message rather than only beside it
// as the webhook avatar, which Discord renders small and easy to miss.
type embedAuthor struct {
	Name    string `json:"name"`
	IconURL string `json:"icon_url,omitempty"`
}

type embedField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline,omitempty"`
}

type embedFooter struct {
	Text string `json:"text"`
}

// Render returns the exact JSON body Send would POST for this event, without
// sending it.
//
// This is what lets the admin page's test harness show a full obituary round
// trip -- prompt, prose, and the payload that would hit Discord -- as a dry
// run that costs one model call and no message.
func (s *Sink) Render(e notify.Event) ([]byte, error) {
	return json.MarshalIndent(s.payload(e), "", "  ")
}

// buildPayload renders an event. It is pure: same event and config in, same
// bytes out, no clock and no network. That is what makes the rendering
// testable without a webhook.
func (s *Sink) buildPayload(e notify.Event) webhookPayload {
	if len(e.Fields) > maxFields {
		e.Fields = e.Fields[:maxFields]
	}
	fields := make([]embedField, 0, len(e.Fields))
	for _, f := range e.Fields {
		fields = append(fields, embedField{
			Name:   f.Name,
			Value:  truncate(f.Value, maxFieldValueLen),
			Inline: f.Inline,
		})
	}

	username := e.Username
	if username == "" {
		username = defaultUsername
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
		Username:  username,
		AvatarURL: e.AvatarURL,
		Embeds: []embed{{
			Title:       truncate(e.Title, maxTitleLen),
			Description: truncate(e.Body, maxDescriptionLen),
			URL:         url,
			Color:       colorFor(e),
			Fields:      fields,
			Timestamp:   timestamp(e.OccurredAt),
			Footer:      &embedFooter{Text: e.Kind},
		}},
		AllowedMentions: allowedMentions{Parse: []string{}},
	}

	// The persona's face inside the embed, not just beside the message.
	//
	// Derived from what the event already carries rather than from new Event
	// fields: the event is JSON-persisted in the outbox, so leaving that shape
	// alone keeps rows written by an older binary rendering identically. Only
	// set when there is an avatar -- an author block with a bare name is a
	// second copy of the username and no visual weight at all.
	if e.AvatarURL != "" {
		p.Embeds[0].Author = &embedAuthor{Name: username, IconURL: e.AvatarURL}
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
	case notify.KindPlayerDeath, notify.KindPlayerObituary:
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

// truncate cuts s to at most limit runes, appending an ellipsis when it had to
// cut. Counting runes rather than bytes matters because Discord's limits are
// in characters, and a byte-wise cut can also split a multi-byte rune and
// produce invalid UTF-8 in the JSON body.
func truncate(s string, limit int) string {
	if len(s) <= limit { // fast path: byte length bounds rune count
		return s
	}
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit-1]) + "…"
}

func timestamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
