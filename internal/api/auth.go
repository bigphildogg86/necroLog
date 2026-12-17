package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"sync"
	"time"
)

const (
	sessionCookie = "session"
	sessionTTL    = 7 * 24 * time.Hour
	maxSessions   = 100 // bounds memory if login is hammered
)

// SessionStore is an in-memory session registry. Sessions don't survive a
// restart — for a small single-password dashboard that's fine, you just log
// in again. If you need sessions to survive restarts or scale beyond one
// machine, move this to the database or a shared cache.
type SessionStore struct {
	mu     sync.Mutex
	tokens map[string]time.Time // token -> expiry
}

func NewSessionStore() *SessionStore {
	return &SessionStore{tokens: make(map[string]time.Time)}
}

func (s *SessionStore) Create() string {
	buf := make([]byte, 32)
	rand.Read(buf) //nolint:errcheck // crypto/rand.Read never fails
	token := hex.EncodeToString(buf)

	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for t, exp := range s.tokens {
		if exp.Before(now) {
			delete(s.tokens, t)
		}
	}
	// Over the cap, evict the session closest to expiry rather than skipping
	// the insert. Returning an unstored token would hand the caller a cookie
	// that fails on their very next request — a login that silently doesn't
	// take is far worse than logging out whoever was already closest to
	// timing out anyway.
	for len(s.tokens) >= maxSessions {
		var oldest string
		var oldestExp time.Time
		for t, exp := range s.tokens {
			if oldest == "" || exp.Before(oldestExp) {
				oldest, oldestExp = t, exp
			}
		}
		delete(s.tokens, oldest)
	}

	s.tokens[token] = now.Add(sessionTTL)
	return token
}

func (s *SessionStore) Valid(token string) bool {
	if token == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	exp, ok := s.tokens[token]
	if !ok || exp.Before(time.Now()) {
		delete(s.tokens, token)
		return false
	}
	return true
}

func (s *SessionStore) Revoke(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.tokens, token)
}

// AuthConfig carries what the auth layer needs from the app config.
type AuthConfig struct {
	Password   string // empty disables auth entirely
	Production bool   // sets Secure on the session cookie
	GuestView  bool
}

func (c AuthConfig) enabled() bool {
	return c.Password != "" || c.GuestView
}

func (c AuthConfig) checkPassword(candidate string) bool {
	return c.Password != "" && subtle.ConstantTimeCompare([]byte(candidate), []byte(c.Password)) == 1
}

func (c AuthConfig) authenticated(r *http.Request, store *SessionStore) bool {
	if !c.enabled() {
		return true
	}
	cookie, err := r.Cookie(sessionCookie)
	return err == nil && store.Valid(cookie.Value)
}

type guestRequestKey struct{}
type signedInAdminKey struct{}

func signedInAdmin(r *http.Request) bool {
	return r.Context().Value(signedInAdminKey{}) == true
}

func guestRequest(r *http.Request) bool {
	return r.Context().Value(guestRequestKey{}) == true
}

// AllowGuestReads is used only on the dashboard's explicit read allowlist.
func AllowGuestReads(cfg AuthConfig, store *SessionStore) func(http.Handler) http.Handler {
	if !cfg.GuestView {
		return RequireAuth(cfg, store)
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			if !cfg.authenticated(r, store) {
				r = r.WithContext(context.WithValue(r.Context(), guestRequestKey{}, true))
			} else if cfg.Password != "" {
				r = r.WithContext(context.WithValue(r.Context(), signedInAdminKey{}, true))
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireAuth guards routes behind a single shared password. With no
// password configured (the local-development default) it's a pass-through.
//
// This suits a single-user/single-team dashboard sitting behind one shared
// secret — e.g. a personal tool deployed on Fly with the password set via
// `fly secrets set`. It is not a substitute for per-user accounts.
func RequireAuth(cfg AuthConfig, store *SessionStore) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if cfg.enabled() {
				w.Header().Set("Cache-Control", "private, no-store")
			}
			if !cfg.authenticated(r, store) {
				writeError(w, http.StatusUnauthorized, "authentication required")
				return
			}
			if cfg.Password != "" {
				r = r.WithContext(context.WithValue(r.Context(), signedInAdminKey{}, true))
			}
			next.ServeHTTP(w, r)
		})
	}
}
