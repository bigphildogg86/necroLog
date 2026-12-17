package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDashboardTableQueriesFilterBeforePaging(t *testing.T) {
	db := harnessDB(t)
	_, err := db.Exec(`
		INSERT INTO worlds(id,name) VALUES ('table-fixture','Table fixture'),('archive','Archive');
		INSERT INTO players(world_id,id,display_name,first_seen_at,last_seen_at,total_playtime_ms) VALUES
		  ('table-fixture','zed','Zed',0,10,100),('table-fixture','amy','Amy',0,5,20),
		  ('archive','zed','Zed in archive',0,10,500);
		INSERT INTO deaths(world_id,player_id,died_at,hours_alive) VALUES
		  ('table-fixture','zed',30000,2),('table-fixture','amy',50000,12),('archive','zed',30000,30);
		INSERT INTO events(world_id,ts,kind,actor,source,source_ref,payload) VALUES
		  ('table-fixture',31000,'player.died','zed','logs','final-zed','{"character_name":"Mae Finch"}'),
		  ('table-fixture',32000,'player.died','zed','logs','second-death-log','{}'),
		  ('table-fixture',55000,'player.zombie_kill_snapshot','zed','logs','kills-zed','{"character_name":"Cal Finch"}'),
		  ('table-fixture',56000,'player.connected','zed','logs','join-zed','{}'),
		  ('table-fixture',57000,'player.connected','amy','logs','join-amy','{}'),
		  ('table-fixture',58000,'survivor.injuries','zed','logs','private-injury','{}'),
		  ('archive',31000,'player.died','zed','logs','archive-final','{"character_name":"Another Mae"}');`)
	if err != nil {
		t.Fatal(err)
	}
	h := NewDashboardHandler(db, "table-fixture")

	type result struct {
		Items []map[string]any
		Total int
	}
	read := func(handler http.HandlerFunc, path string) result {
		t.Helper()
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest(http.MethodGet, path, nil))
		var data result
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &data) != nil {
			t.Fatalf("%s: unexpected response %d: %s", path, rec.Code, rec.Body.String())
		}
		return data
	}
	got := read(h.Players, "/players?limit=1&sort=playtime&direction=asc")
	if got.Total != 2 || len(got.Items) != 1 || got.Items[0]["id"] != "amy" {
		t.Fatalf("players did not sort numerically before paging: %+v", got)
	}
	got = read(h.Players, "/players?limit=1&filter=zed+%28cal+finch%29")
	if got.Total != 1 || len(got.Items) != 1 || got.Items[0]["character_name"] != "Cal Finch" {
		t.Fatalf("player character-name filter failed: %+v", got)
	}
	got = read(h.Deaths, "/deaths?limit=1&filter=mae+finch")
	if got.Total != 1 || len(got.Items) != 1 || got.Items[0]["character_name"] != "Mae Finch" {
		t.Fatalf("death character-name filter missed a row from later pages: %+v", got)
	}
	got = read(h.Deaths, "/deaths?sort=survived&direction=desc&limit=1")
	if got.Total != 2 || len(got.Items) != 1 || got.Items[0]["hours_alive"] != float64(12) {
		t.Fatalf("deaths did not use numeric order: %+v", got)
	}
	got = read(h.Activity, "/activity?kind=player.died&filter=mae&sort=survivor&limit=1")
	if got.Total != 1 || len(got.Items) != 1 || got.Items[0]["character_name"] != "Mae Finch" {
		t.Fatalf("activity filter lost canonical death or included a duplicate: %+v", got)
	}
	got = read(h.Activity, "/activity?filter=injuries")
	if got.Total != 0 || len(got.Items) != 0 {
		t.Fatalf("activity search exposed private injury rows: %+v", got)
	}
	got = read(h.Activity, "/activity?kind=player.connected&filter=cal&offset=200")
	if got.Total != 1 || len(got.Items) != 0 {
		t.Fatalf("empty activity page lost its filtered count: %+v", got)
	}
	rec := httptest.NewRecorder()
	h.Players(rec, httptest.NewRequest(http.MethodGet, "/players?sort=unknown", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown sort column returned %d", rec.Code)
	}
}
