package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
}

func TestRequireAuth_PassThroughWhenDisabled(t *testing.T) {
	mw := RequireAuth(AuthConfig{}, NewSessionStore())
	rec := httptest.NewRecorder()
	mw(okHandler()).ServeHTTP(rec, httptest.NewRequest("GET", "/api/items", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 when auth disabled", rec.Code)
	}
}

func TestRequireAuth_RejectsWithoutSession(t *testing.T) {
	mw := RequireAuth(AuthConfig{Password: "hunter2"}, NewSessionStore())
	rec := httptest.NewRecorder()
	mw(okHandler()).ServeHTTP(rec, httptest.NewRequest("GET", "/api/items", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
}

func TestLoginFlow(t *testing.T) {
	cfg := AuthConfig{Password: "hunter2"}
	store := NewSessionStore()
	h := NewAuthHandler(cfg, store)
	mw := RequireAuth(cfg, store)

	// Wrong password
	rec := httptest.NewRecorder()
	h.Login(rec, httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"password":"wrong"}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password: status = %d, want 401", rec.Code)
	}

	// Correct password sets a session cookie
	rec = httptest.NewRecorder()
	h.Login(rec, httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"password":"hunter2"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("login: status = %d, want 200", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != sessionCookie || !cookies[0].HttpOnly {
		t.Fatalf("cookies = %+v", cookies)
	}

	// Cookie passes the middleware
	req := httptest.NewRequest("GET", "/api/items", nil)
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	mw(okHandler()).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("with session: status = %d, want 200", rec.Code)
	}

	// Logout revokes it
	logoutReq := httptest.NewRequest("POST", "/api/logout", nil)
	logoutReq.AddCookie(cookies[0])
	h.Logout(httptest.NewRecorder(), logoutReq)

	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/api/items", nil)
	req.AddCookie(cookies[0])
	mw(okHandler()).ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("after logout: status = %d, want 401", rec.Code)
	}
}
