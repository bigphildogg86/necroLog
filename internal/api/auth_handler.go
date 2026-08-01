package api

import (
	"encoding/json"
	"net/http"
	"time"
)

type AuthHandler struct {
	cfg   AuthConfig
	store *SessionStore
}

func NewAuthHandler(cfg AuthConfig, store *SessionStore) *AuthHandler {
	return &AuthHandler{cfg: cfg, store: store}
}

// Me tells the SPA whether auth is required and whether this request is
// already authenticated. Always accessible, unauthenticated.
func (h *AuthHandler) Me(w http.ResponseWriter, r *http.Request) {
	authenticated := !h.cfg.enabled()
	if h.cfg.enabled() {
		if cookie, err := r.Cookie(sessionCookie); err == nil {
			authenticated = h.store.Valid(cookie.Value)
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{
		"auth_required": h.cfg.enabled(),
		"authenticated": authenticated,
	})
}

func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	if !h.cfg.enabled() {
		writeJSON(w, http.StatusOK, map[string]bool{"authenticated": true})
		return
	}

	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !h.cfg.checkPassword(req.Password) {
		// Constant-time compare inside checkPassword; a small delay here
		// blunts brute force without needing rate limiting.
		time.Sleep(500 * time.Millisecond)
		writeError(w, http.StatusUnauthorized, "wrong password")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    h.store.Create(),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.cfg.Production,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": true})
}

func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		h.store.Revoke(cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.cfg.Production,
		MaxAge:   -1,
	})
	w.WriteHeader(http.StatusNoContent)
}
