package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Dmetrikx/necrolog/internal/appsettings"
	"github.com/Dmetrikx/necrolog/internal/llm"
	"github.com/Dmetrikx/necrolog/internal/notify"
	"github.com/Dmetrikx/necrolog/internal/notify/discord"
	"github.com/Dmetrikx/necrolog/internal/obituary"
	"github.com/Dmetrikx/necrolog/internal/repository"
	sqlitedb "github.com/Dmetrikx/necrolog/internal/repository/sqlite"
)

// Webhook targets the harness can post to.
const (
	targetTest = "test"
	targetProd = "prod"
)

// testTimeout leaves room for the largest dashboard-configurable local
// inference timeout plus response rendering.
const testTimeout = appsettings.MaxOllamaTimeout + 15*time.Second

// TestHandler is the admin page's notification harness: pick a player, pretend
// they just died, and see exactly what would be posted.
//
// The load-bearing property of this whole file is that it writes NOTHING. Not
// to deaths, not to obituaries, not to events, and above all not to
// notifications.
//
// The outbox is keyed on dedupe_key, and that key names the real-world
// occurrence. A test event enqueued under "obituary:bob:<ts>" would take that
// key permanently, so when Bob actually died at that instant the real alert
// would be silently swallowed as a duplicate. So the harness renders and posts
// directly, bypassing the outbox entirely.
type TestHandler struct {
	db   *sql.DB
	q    *sqlitedb.Queries
	gen  *obituary.Generator
	prod *discord.Sink
	test *discord.Sink

	// providers builds a one-off generator for the provider override, so the
	// two voices can be compared without a redeploy.
	providers func(name string) (llm.Provider, error)

	configuredProvider string
}

// TestDeps is what the harness needs from main.
type TestDeps struct {
	DB                 *sql.DB
	Generator          *obituary.Generator
	ProdSink           *discord.Sink
	TestSink           *discord.Sink
	ProviderFor        func(name string) (llm.Provider, error)
	ConfiguredProvider string
}

func NewTestHandler(d TestDeps) *TestHandler {
	return &TestHandler{
		db: d.DB, q: sqlitedb.New(d.DB),
		gen: d.Generator, prod: d.ProdSink, test: d.TestSink,
		providers:          d.ProviderFor,
		configuredProvider: d.ConfiguredProvider,
	}
}

// Config tells the UI what is actually available, so it can disable controls
// rather than let the operator discover the gap by submitting the form.
func (h *TestHandler) Config(w http.ResponseWriter, r *http.Request) {
	personas, err := h.q.ListPersonas(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	items := make([]map[string]any, 0, len(personas))
	for _, p := range personas {
		items = append(items, map[string]any{
			"id": p.ID, "name": p.Name, "username": p.Username, "active": p.Active == 1,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"providers":           llm.Providers(),
		"configured_provider": h.configuredProvider,
		"generation_enabled":  h.gen.Enabled(),
		"targets": map[string]bool{
			targetProd: h.prod != nil,
			targetTest: h.test != nil,
		},
		"personas": items,
	})
}

type testObituaryRequest struct {
	PlayerID  string `json:"player_id"`
	PersonaID *int64 `json:"persona_id"`
	Provider  string `json:"provider"`

	// Death detail overrides, so the pvp title and the missing-field paths can
	// be exercised without waiting for a death that happens to have them.
	IsPvP      *bool    `json:"is_pvp"`
	HoursAlive *float64 `json:"hours_alive"`

	// Send false is a dry run: generate and return, post nothing. This is the
	// cheap default for iterating on a prompt.
	Send    bool   `json:"send"`
	Target  string `json:"target"`
	Confirm bool   `json:"confirm"`
}

// Obituary generates a test obituary for a real player and optionally posts it.
func (h *TestHandler) Obituary(w http.ResponseWriter, r *http.Request) {
	var req testObituaryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	req.PlayerID = strings.TrimSpace(req.PlayerID)
	if req.PlayerID == "" {
		writeError(w, http.StatusBadRequest, "player_id is required")
		return
	}

	sink, ok := h.resolveTarget(w, req.Target, req.Send, req.Confirm)
	if !ok {
		return
	}

	// The harness runs on its own deadline rather than the request's, but
	// unlike a job it is genuinely interactive: if the operator closes the
	// tab there is nothing worth finishing.
	ctx, cancel := context.WithTimeout(r.Context(), testTimeout)
	defer cancel()

	player, err := h.q.GetPlayer(ctx, req.PlayerID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no such player")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	persona, ok := h.resolvePersona(ctx, w, req.PersonaID)
	if !ok {
		return
	}

	// A nil generator is not an error here. With no API key the harness still
	// has something worth showing -- the plain embed is exactly what a real
	// death produces in that configuration, and being able to test the
	// webhook without a model is the point.
	gen, ok := h.resolveGenerator(w, req.Provider)
	if !ok {
		return
	}

	// A death as of now, for a real player, with their real history behind
	// it. ID stays zero: this death is not in the database and must not be
	// confused with one that is.
	death := obituary.Death{
		PlayerID:    player.ID,
		DisplayName: player.DisplayName,
		SteamID:     player.SteamID,
		DiedAt:      time.Now(),
		HoursAlive:  req.HoursAlive,
	}
	at := death.DiedAt.UnixMilli()
	character, err := repository.CharacterName(ctx, h.db, player.WorldID, player.ID, at, at)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load character name")
		return
	}
	death.DisplayName = repository.SurvivorName(death.DisplayName, character)
	if req.IsPvP != nil {
		death.IsPvP = *req.IsPvP
	}

	profile, err := obituary.LoadProfile(ctx, h.q, death)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	resp := map[string]any{
		"player_id": player.ID,
		"persona":   map[string]any{"id": persona.ID, "name": persona.Name, "username": persona.Username},
		"sent":      false,
	}

	var result obituary.Result
	var genErr error
	if gen != nil {
		result, genErr = gen.Generate(ctx, persona, profile)
	} else {
		// Show the prompt anyway: it is the same one a configured provider
		// would receive, so the persona can still be worked on before a key
		// is in place.
		result.Prompt = obituary.BuildPrompt(profile)
		genErr = errors.New("obituary generation is disabled — no API key configured")
	}
	resp["prompt"] = result.Prompt
	resp["latency_ms"] = result.Latency.Milliseconds()

	var event notify.Event
	if genErr != nil {
		// Show the fallback rather than only the error: what the channel would
		// actually receive when a model declines is part of what is being
		// tested.
		resp["generation_error"] = genErr.Error()
		resp["fallback"] = true
		event = obituary.PlainDeathEvent(death)
	} else {
		resp["body"] = result.Body
		resp["provider"] = result.Provider
		resp["model"] = result.Model
		event = obituary.ObituaryEvent(death, persona, result.Title, result.Body)
		// Report the headline the event actually carries, not result.Title:
		// a model that ignored the format leaves that empty and the pool
		// covers for it, and the preview should show what would post.
		resp["title"] = event.Title
	}

	// The dedupe key would be meaningless here anyway, but blank it so a
	// payload copied out of the UI can never be replayed into the outbox.
	event.DedupeKey = ""

	if payload, err := sink.Render(event); err == nil {
		resp["payload"] = json.RawMessage(payload)
	}

	if req.Send {
		if err := sink.Send(ctx, event); err != nil {
			resp["send_error"] = err.Error()
		} else {
			resp["sent"] = true
			resp["target"] = req.Target
		}
	}

	writeJSON(w, http.StatusOK, resp)
}

type testPingRequest struct {
	Target  string `json:"target"`
	Confirm bool   `json:"confirm"`
}

// Ping posts a fixed embed with no model call, to check a webhook URL in
// isolation. When the harness fails, this answers "is it the webhook or the
// model" in one click.
func (h *TestHandler) Ping(w http.ResponseWriter, r *http.Request) {
	var req testPingRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	sink, ok := h.resolveTarget(w, req.Target, true, req.Confirm)
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), testTimeout)
	defer cancel()

	err := sink.Send(ctx, notify.Event{
		Kind:       "test.ping",
		Level:      notify.LevelInfo,
		Title:      "necroLog webhook test",
		Body:       "If you can read this, the webhook works. No death occurred.",
		OccurredAt: time.Now(),
	})
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"sent": false, "send_error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sent": true, "target": req.Target})
}

// RegenerateObituary puts a death back on the queue so the next job run
// rewrites it. Deleting the row rather than clearing fields also resets the
// attempt count, which is what makes this useful after a run of failures.
func (h *TestHandler) RegenerateObituary(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid death id")
		return
	}
	historical, err := h.q.IsHistoricalDeath(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no such death")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if historical != 0 {
		writeError(w, http.StatusConflict, "historical deaths are excluded from obituary announcements")
		return
	}
	if err := h.q.ResetObituary(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"death_id": id,
		"status":   "queued",
		"note":     "the obituary-generate job will rewrite this death on its next run",
	})
}

// resolveTarget picks the webhook, defaulting to the dev one.
func (h *TestHandler) resolveTarget(
	w http.ResponseWriter, target string, sending, confirm bool,
) (*discord.Sink, bool) {
	if target == "" {
		target = targetTest
	}

	switch target {
	case targetTest:
		if sending && h.test == nil {
			writeError(w, http.StatusPreconditionFailed,
				"no test webhook configured — set DISCORD_TEST_WEBHOOK_URL")
			return nil, false
		}
		// Rendering a preview needs a sink to render with, but not a live
		// one. Fall through to prod's config, or a stub, purely for its
		// formatting.
		if h.test != nil {
			return h.test, true
		}
		return h.renderOnlySink(), true

	case targetProd:
		if sending && !confirm {
			// Cheap guard against posting a fake death to the channel people
			// actually read.
			writeError(w, http.StatusBadRequest,
				"posting to the live channel requires confirm: true")
			return nil, false
		}
		if sending && h.prod == nil {
			writeError(w, http.StatusPreconditionFailed,
				"no live webhook configured — set DISCORD_WEBHOOK_URL")
			return nil, false
		}
		if h.prod != nil {
			return h.prod, true
		}
		return h.renderOnlySink(), true

	default:
		writeError(w, http.StatusBadRequest, `target must be "test" or "prod"`)
		return nil, false
	}
}

// renderOnlySink is a sink that can format but never posts, because
// discord.New returns nil without a URL. Used for previews when no webhook is
// configured at all.
func (h *TestHandler) renderOnlySink() *discord.Sink {
	return discord.New(discord.Config{WebhookURL: "https://discord.invalid/render-only"})
}

func (h *TestHandler) resolvePersona(
	ctx context.Context, w http.ResponseWriter, id *int64,
) (obituary.Persona, bool) {
	var row sqlitedb.Persona
	var err error

	if id != nil {
		row, err = h.q.GetPersona(ctx, *id)
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "no such persona")
			return obituary.Persona{}, false
		}
	} else {
		row, err = h.q.GetActivePersona(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusPreconditionFailed,
				"no active persona — create one before testing")
			return obituary.Persona{}, false
		}
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return obituary.Persona{}, false
	}
	return obituary.PersonaFromRow(row), true
}

// resolveGenerator honours a per-request provider override so both voices can
// be compared side by side without a redeploy.
//
// It returns (nil, true) when no key is configured. That is not a failure: the
// caller falls back to the plain embed, which is precisely what a real death
// produces in that configuration and therefore worth being able to test. Only
// a genuinely bad request -- an unknown provider name -- returns false.
func (h *TestHandler) resolveGenerator(
	w http.ResponseWriter, provider string,
) (*obituary.Generator, bool) {
	if provider == "" || provider == h.configuredProvider {
		if !h.gen.Enabled() {
			return nil, true
		}
		return h.gen, true
	}

	if h.providers == nil {
		return nil, true
	}
	p, err := h.providers(provider)
	if err != nil {
		// An unknown provider name is a client error, distinct from a known
		// provider with no key.
		writeError(w, http.StatusBadRequest, err.Error())
		return nil, false
	}
	if p == nil {
		return nil, true
	}
	return obituary.NewGenerator(p), true
}
