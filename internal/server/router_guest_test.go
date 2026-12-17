package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dmetrikx/necrolog/internal/api"
	"github.com/Dmetrikx/necrolog/internal/report"
	"github.com/Dmetrikx/necrolog/internal/repository"
)

func TestGuestViewSeparatesReadOnlyAndAdminRoutes(t *testing.T) {
	db, err := repository.Open(filepath.Join(t.TempDir(), "guest.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := repository.Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`INSERT INTO players(id,display_name,steam_id,first_seen_at,last_seen_at) VALUES ('sam','Sam','private-steam-id',1,2)`,
		`INSERT INTO events(ts,kind,actor,payload,source,source_ref)
			VALUES (4,'survivor.injuries','sam','{"bites":"1","scratches":"2","bleeding":"3"}','logs','private-injury')`,
		`INSERT INTO server_pings(world_id,ts,online,player_count,error) VALUES ('default',1,0,0,'private-upstream-error')`,
		`INSERT INTO reports(world_id,kind,period_end,period_start,facts_json,prompt_version,system_prompt,max_tokens,provider,model,status,body)
		  VALUES ('default','session-recap',3,2,'{
		   "private_injury_observations":["private-report-facts"],
		   "combat_encounters":[
		     {"player":"Sam (Tess)","first_recorded_hit":"2026-12-15T03:00:01Z","last_recorded_hit":"2026-12-15T03:00:09Z","recorded_hits":3,"x":100,"y":200},
		     {"player":"Dev","recorded_hits":2},
		     {"player":"Jo","recorded_hits":1},
		     {"player":"Fourth","recorded_hits":1}
		   ],
		   "combat_encounter_coverage_partial":true
		  }',1,'private-system-prompt',10,'ollama','test','ready','Shared recap')`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	makeRouter := func(cfg api.AuthConfig) http.Handler {
		sessions := api.NewSessionStore()
		dashboard := api.NewDashboardHandler(db, "default")
		return NewRouter(Deps{
			Auth: cfg, Sessions: sessions, AuthHandler: api.NewAuthHandler(cfg, sessions),
			Dashboard: dashboard, OpsHandler: &api.OpsHandler{}, Testing: &api.TestHandler{},
			Worlds: api.NewWorldHandler(db, api.WorldFeatures{}), Personas: &api.PersonaHandler{},
			Recap:          api.NewRecapHandler(dashboard, report.New(db, nil, nil, nil), nil, nil),
			OllamaSettings: &api.OllamaSettingsHandler{},
		})
	}
	router := makeRouter(api.AuthConfig{Password: "test-password", GuestView: true})
	var session *http.Cookie
	request := func(router http.Handler, method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if session != nil {
			req.AddCookie(session)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, rec.Code, want, rec.Body.String())
		}
		return rec
	}
	for _, path := range []string{"/api/stats", "/api/worlds", "/api/activity", "/api/deaths", "/api/server/history"} {
		request(router, http.MethodGet, path, "", http.StatusOK)
	}
	for path, private := range map[string]string{
		"/api/players": "private-steam-id", "/api/players/sam": "private-steam-id",
		"/api/server/status": "private-upstream-error", "/api/reports/history": "private-report-facts",
	} {
		rec := request(router, http.MethodGet, path, "", http.StatusOK)
		if strings.Contains(rec.Body.String(), private) || !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("guest response for %s contains private or cacheable data", path)
		}
	}
	history := request(router, "GET", "/api/reports/history", "", http.StatusOK)
	var reports []struct {
		Encounters []report.Encounter `json:"combat_encounters"`
		Partial    bool               `json:"combat_encounter_coverage_partial"`
	}
	if err := json.Unmarshal(history.Body.Bytes(), &reports); err != nil {
		t.Fatal(err)
	}
	if len(reports) != 1 || len(reports[0].Encounters) != 3 || !reports[0].Partial {
		t.Fatalf("unexpected recap encounter cards: %+v", reports)
	}
	first := reports[0].Encounters[0]
	if first.Player != "Sam (Tess)" || first.Hits != 3 || first.X != 100 || first.Y != 200 ||
		first.Start.IsZero() || first.End.Sub(first.Start).Seconds() != 8 {
		t.Fatalf("incorrect public encounter: %+v", first)
	}
	for _, path := range []string{"/api/players/sam?life=current", "/api/activity", "/api/activity?kind=survivor.injuries"} {
		if rec := request(router, "GET", path, "", http.StatusOK); strings.Contains(rec.Body.String(), "injur") {
			t.Fatalf("injury record leaked to guest through %s: %s", path, rec.Body)
		}
	}
	legacyOpen := makeRouter(api.AuthConfig{})
	if rec := request(legacyOpen, "GET", "/api/players/sam?life=current", "", http.StatusOK); strings.Contains(rec.Body.String(), "injur") {
		t.Fatalf("injury record leaked in the legacy open-access mode: %s", rec.Body)
	}
	for _, route := range [][2]string{
		{"GET", "/api/version"}, {"GET", "/api/jobs"}, {"POST", "/api/jobs/log-sync/run"},
		{"GET", "/api/ingest/runs"}, {"GET", "/api/events"}, {"GET", "/api/personas"},
		{"POST", "/api/personas"}, {"PUT", "/api/personas/1"}, {"DELETE", "/api/personas/1"},
		{"POST", "/api/personas/1/activate"}, {"GET", "/api/settings/ollama"}, {"PUT", "/api/settings/ollama"},
		{"DELETE", "/api/settings/ollama"}, {"GET", "/api/test/config"}, {"POST", "/api/test/ping"},
		{"POST", "/api/test/obituary"}, {"POST", "/api/reports/session-recap/preview"},
		{"POST", "/api/deaths/1/obituary/regenerate"},
	} {
		request(router, route[0], route[1], `{}`, http.StatusUnauthorized)
	}
	legacy := makeRouter(api.AuthConfig{Password: "test-password"})
	request(legacy, "GET", "/api/activity", "", http.StatusUnauthorized)
	login := request(router, "POST", "/api/login", `{"password":"test-password"}`, http.StatusOK)
	session = login.Result().Cookies()[0]
	if rec := request(router, "GET", "/api/players/sam?life=current", "", http.StatusOK); !strings.Contains(rec.Body.String(), `"bleeding":3`) {
		t.Fatalf("signed-in admin could not view injury timeline: %s", rec.Body)
	}
	if rec := request(router, "GET", "/api/events?kind=survivor.injuries", "", http.StatusOK); strings.Contains(rec.Body.String(), "bleeding") {
		t.Fatalf("raw events contained private injury data: %s", rec.Body)
	}
	admin := request(router, "GET", "/api/version", "", http.StatusOK)
	if !strings.Contains(admin.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("admin response is cacheable")
	}
	for path, private := range map[string]string{
		"/api/players/sam": "private-steam-id", "/api/server/status": "private-upstream-error",
		"/api/reports/history": "private-report-facts",
	} {
		if rec := request(router, "GET", path, "", http.StatusOK); !strings.Contains(rec.Body.String(), private) {
			t.Fatalf("admin response for %s lost its detail", path)
		}
	}
	request(router, "POST", "/api/logout", "", http.StatusNoContent)
	request(router, "GET", "/api/version", "", http.StatusUnauthorized)
	request(router, "GET", "/api/activity", "", http.StatusOK)
}
