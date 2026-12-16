package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestMovementUsesSelectedWorldAndTime(t *testing.T) {
	db := harnessDB(t)
	for _, sql := range []string{
		`INSERT INTO worlds(id,name) VALUES ('servertest','Test')`,
		`INSERT INTO players(world_id,id,display_name,first_seen_at,last_seen_at) VALUES
		('default','map-alice','Alice',0,0),('servertest','map-alice','Alice',0,0),('default','map-bob','Bob',0,0)`,
		`INSERT INTO events(world_id,ts,kind,actor,payload,source,source_ref) VALUES
		('servertest',7100000,'player.died','map-alice','{"x":140.5,"y":900,"z":0}','logs','a'),
		('default',7100000,'player.died','map-alice','{"x":0,"y":0}','logs','a'),
		('servertest',3600000,'player.died','map-alice','{"x":9,"y":9}','logs','b'),
		('servertest',7100000,'player.died','map-alice','{"x":"bad","y":2}','logs','c'),
		('servertest',7100000,'player.died','map-alice','not JSON','logs','d')`,
	} {
		if _, err := db.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	h := NewMovementHandler(db, NewDashboardHandler(db, "default"), nil, nil, slog.Default())
	router := chi.NewRouter()
	router.Get("/players/{id}/movement", h.Get)
	router.Get("/map/survivors", h.Survivors)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/players/map-alice/movement?world=servertest&range=1h&end=7200000", nil))
	var result movementResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 200 || result.WorldID != "servertest" || len(result.LogPositions) != 1 ||
		result.LogPositions[0].X != 140.5 || result.LogPositions[0].Z == nil ||
		*result.LogPositions[0].Z != 0 || result.Metrics != "disabled" {
		t.Fatalf("unexpected status %d response %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/map/survivors?world=servertest", nil))
	var survivors []movementSurvivor
	if err := json.Unmarshal(rec.Body.Bytes(), &survivors); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 200 || len(survivors) != 1 || survivors[0].ID != "map-alice" || survivors[0].Name != "Alice" {
		t.Fatalf("unexpected status %d roster %s", rec.Code, rec.Body.String())
	}
	for url, want := range map[string]int{
		"/map/survivors?world=unknown":               404,
		"/players/map-bob/movement?world=servertest": 404,
		"/players/map-alice/movement?world=unknown":  404,
		"/players/map-alice/movement?range=30d":      400,
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
		if rec.Code != want {
			t.Errorf("%s status %d, want %d", url, rec.Code, want)
		}
	}
}
