package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/Dmetrikx/necrolog/internal/appsettings"
)

// OllamaSettingsHandler manages authenticated, non-secret runtime overrides.
type OllamaSettingsHandler struct{ store *appsettings.OllamaStore }

func NewOllamaSettingsHandler(store *appsettings.OllamaStore) *OllamaSettingsHandler {
	return &OllamaSettingsHandler{store: store}
}

type ollamaSettingsJSON struct {
	Model          string `json:"model"`
	MaxTokens      int    `json:"max_tokens"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	Think          bool   `json:"think"`
	KeepAlive      string `json:"keep_alive"`
}

func settingsJSON(cfg appsettings.OllamaConfig) ollamaSettingsJSON {
	return ollamaSettingsJSON{
		Model: cfg.Model, MaxTokens: cfg.MaxTokens,
		TimeoutSeconds: int(cfg.Timeout.Seconds()), Think: cfg.Think,
		KeepAlive: cfg.KeepAlive,
	}
}

func (h *OllamaSettingsHandler) Get(w http.ResponseWriter, _ *http.Request) {
	effective, overridden := h.store.Get()
	writeJSON(w, http.StatusOK, map[string]any{
		"effective": settingsJSON(effective), "defaults": settingsJSON(h.store.Defaults()),
		"overridden": overridden,
	})
}

func (h *OllamaSettingsHandler) Update(w http.ResponseWriter, r *http.Request) {
	var req ollamaSettingsJSON
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	cfg := appsettings.OllamaConfig{
		Model: req.Model, MaxTokens: req.MaxTokens,
		Timeout: time.Duration(req.TimeoutSeconds) * time.Second,
		Think:   req.Think, KeepAlive: req.KeepAlive,
	}
	if err := h.store.Update(r.Context(), cfg); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	h.Get(w, r)
}

func (h *OllamaSettingsHandler) Reset(w http.ResponseWriter, r *http.Request) {
	if err := h.store.Reset(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	h.Get(w, r)
}
