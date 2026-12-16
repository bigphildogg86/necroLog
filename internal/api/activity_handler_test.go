package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestActivityPaginatesCanonicalDeaths(t *testing.T) {
	db := harnessDB(t)
	for _, query := range []string{
		`INSERT INTO worlds(id,name) VALUES ('archive','Archive')`,
		`INSERT INTO players(world_id,id,display_name,first_seen_at,last_seen_at) VALUES
		  ('archive','sam','Sam',0,0),('default','sam','Other Sam',0,0)`,
		`INSERT INTO deaths(world_id,player_id,died_at,historical) VALUES
		  ('archive','sam',1000,1),('archive','sam',3000,0),('default','sam',3000,0)`,
		`INSERT INTO events(world_id,ts,kind,actor,source,source_ref) VALUES
		  ('archive',1000,'player.died','sam','logs','perk'),
		  ('archive',1900,'player.died','sam','logs','user'),
		  ('archive',2000,'player.connected','sam','logs','join'),
		  ('archive',3000,'player.died','sam','logs','second')`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	h := NewDashboardHandler(db, "default")
	read := func(path string) ([]activityRow, int) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.Activity(rec, httptest.NewRequest(http.MethodGet, path, nil))
		var result struct {
			Items []activityRow `json:"items"`
			Total int           `json:"total"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &result) != nil {
			t.Fatalf("unexpected activity response: %d %s", rec.Code, rec.Body.String())
		}
		return result.Items, result.Total
	}
	base := "/activity?world=archive"
	all, total := read(base)
	if total != 3 || len(all) != 3 || all[0].Time != 3000 || all[1].Kind != "player.connected" || all[2].Time != 1000 || all[2].Actor != "Sam" {
		t.Fatalf("unexpected mixed activity: %v (total %d)", all, total)
	}
	deaths, total := read(base + "&kind=player.died&limit=1&offset=1")
	if total != 2 || len(deaths) != 1 || deaths[0] != all[2] || all[0].ID == all[2].ID {
		t.Fatalf("unexpected paginated deaths: %v (total %d)", deaths, total)
	}
	empty, total := read(base + "&kind=player.died&offset=2")
	if total != 2 || len(empty) != 0 {
		t.Fatalf("unexpected final page: %v (total %d)", empty, total)
	}
	other, total := read("/activity?kind=player.died")
	if total != 1 || len(other) != 1 || other[0].Actor != "Other Sam" {
		t.Fatalf("unexpected default-world activity: %v (total %d)", other, total)
	}
}
