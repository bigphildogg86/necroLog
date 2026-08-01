package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	sqlitedb "github.com/Dmetrikx/necrolog/internal/repository/sqlite"
)

// Field bounds. Discord caps a webhook username at 80 characters and rejects
// the message outright above that, so a persona that cannot post is worth
// catching at the form rather than in the outbox five attempts later.
const (
	maxPersonaName     = 80
	maxPersonaUsername = 80
	maxSystemPrompt    = 8000
)

// PersonaHandler is CRUD over the voices obituaries are written in.
//
// It holds *sql.DB rather than only the generated queries because activating a
// persona is two statements that must not be observable half-applied: clear
// the current one, set the new one.
type PersonaHandler struct {
	db *sql.DB
	q  *sqlitedb.Queries
}

func NewPersonaHandler(db *sql.DB) *PersonaHandler {
	return &PersonaHandler{db: db, q: sqlitedb.New(db)}
}

type personaRequest struct {
	Name         string `json:"name"`
	Username     string `json:"username"`
	AvatarURL    string `json:"avatar_url"`
	SystemPrompt string `json:"system_prompt"`
}

// List returns every persona, active first.
func (h *PersonaHandler) List(w http.ResponseWriter, r *http.Request) {
	rows, err := h.q.ListPersonas(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, p := range rows {
		items = append(items, personaJSON(p))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// Create adds a persona. It is created inactive: writing a prompt and putting
// it live are separate decisions, and a half-finished draft should not start
// narrating deaths the moment it is saved.
func (h *PersonaHandler) Create(w http.ResponseWriter, r *http.Request) {
	req, ok := decodePersona(w, r)
	if !ok {
		return
	}

	now := time.Now().UnixMilli()
	row, err := h.q.InsertPersona(r.Context(), sqlitedb.InsertPersonaParams{
		Name:         req.Name,
		Username:     req.Username,
		AvatarUrl:    req.AvatarURL,
		SystemPrompt: req.SystemPrompt,
		Now:          now,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, personaJSON(row))
}

// Update edits a persona in place.
//
// Obituaries already generated are deliberately left alone: they record what
// was actually posted, and rewriting history to match a later prompt would
// make the archive a lie. Use regenerate on a specific death to re-run it.
func (h *PersonaHandler) Update(w http.ResponseWriter, r *http.Request) {
	id, ok := personaID(w, r)
	if !ok {
		return
	}
	req, ok := decodePersona(w, r)
	if !ok {
		return
	}

	if _, err := h.q.GetPersona(r.Context(), id); errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no such persona")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if err := h.q.UpdatePersona(r.Context(), sqlitedb.UpdatePersonaParams{
		Name:         req.Name,
		Username:     req.Username,
		AvatarUrl:    req.AvatarURL,
		SystemPrompt: req.SystemPrompt,
		UpdatedAt:    time.Now().UnixMilli(),
		ID:           id,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	row, err := h.q.GetPersona(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, personaJSON(row))
}

// Activate makes one persona the voice future obituaries are written in.
//
// Both statements run in one transaction. Committing the clear without the set
// would leave no active persona at all, and every death in the gap would be
// announced with the plain embed instead.
func (h *PersonaHandler) Activate(w http.ResponseWriter, r *http.Request) {
	id, ok := personaID(w, r)
	if !ok {
		return
	}
	ctx := r.Context()

	if _, err := h.q.GetPersona(ctx, id); errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no such persona")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful commit

	qtx := h.q.WithTx(tx)
	if err := qtx.ClearActivePersonas(ctx); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := qtx.ActivatePersona(ctx, sqlitedb.ActivatePersonaParams{
		UpdatedAt: time.Now().UnixMilli(),
		ID:        id,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := tx.Commit(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	row, err := h.q.GetPersona(ctx, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, personaJSON(row))
}

// Delete removes a persona.
//
// The last one cannot be deleted while it is active, because that would
// silently switch every future death to the plain embed with nothing on screen
// to explain why. Deactivate deliberately, or add a replacement first.
func (h *PersonaHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id, ok := personaID(w, r)
	if !ok {
		return
	}
	ctx := r.Context()

	row, err := h.q.GetPersona(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no such persona")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if row.Active == 1 {
		total, err := h.q.CountPersonas(ctx)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if total <= 1 {
			writeError(w, http.StatusConflict,
				"cannot delete the only persona while it is active — "+
					"add a replacement and activate it first")
			return
		}
	}

	if err := h.q.DeletePersona(ctx, id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func decodePersona(w http.ResponseWriter, r *http.Request) (personaRequest, bool) {
	var req personaRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return req, false
	}

	req.Name = strings.TrimSpace(req.Name)
	req.Username = strings.TrimSpace(req.Username)
	req.AvatarURL = strings.TrimSpace(req.AvatarURL)
	req.SystemPrompt = strings.TrimSpace(req.SystemPrompt)

	// Default the Discord identity to the label rather than rejecting the
	// form: for most personas they are the same string.
	if req.Username == "" {
		req.Username = req.Name
	}

	if err := validatePersona(req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return req, false
	}
	return req, true
}

func validatePersona(req personaRequest) error {
	switch {
	case req.Name == "":
		return errors.New("name is required")
	case len([]rune(req.Name)) > maxPersonaName:
		return fmt.Errorf("name must be at most %d characters", maxPersonaName)
	case len([]rune(req.Username)) > maxPersonaUsername:
		return fmt.Errorf("username must be at most %d characters (Discord's limit)", maxPersonaUsername)
	case req.SystemPrompt == "":
		return errors.New("system_prompt is required — it is the persona")
	case len([]rune(req.SystemPrompt)) > maxSystemPrompt:
		return fmt.Errorf("system_prompt must be at most %d characters", maxSystemPrompt)
	}

	if req.AvatarURL != "" {
		// Discord fetches this URL itself, so anything it cannot resolve is a
		// silently avatar-less message. Catching the obvious cases here is
		// cheaper than wondering later why the persona has no face.
		u, err := url.Parse(req.AvatarURL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return errors.New("avatar_url must be an absolute http:// or https:// URL")
		}
	}
	return nil
}

func personaID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid persona id")
		return 0, false
	}
	return id, true
}

func personaJSON(p sqlitedb.Persona) map[string]any {
	return map[string]any{
		"id":            p.ID,
		"name":          p.Name,
		"username":      p.Username,
		"avatar_url":    p.AvatarUrl,
		"system_prompt": p.SystemPrompt,
		"active":        p.Active == 1,
		"created_at":    p.CreatedAt,
		"updated_at":    p.UpdatedAt,
	}
}
