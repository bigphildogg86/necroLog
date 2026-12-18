package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Dmetrikx/necrolog/internal/repository"
)

func TestActivityPaginatesCanonicalDeaths(t *testing.T) {
	db := harnessDB(t)
	for _, query := range []string{
		`INSERT INTO worlds(id,name) VALUES ('archive','Archive')`,
		`INSERT INTO players(world_id,id,display_name,first_seen_at,last_seen_at) VALUES
		  ('archive','sam','Sam',0,0),('default','sam','Other Sam',0,0)`,
		`INSERT INTO deaths(world_id,player_id,died_at,historical,x,y) VALUES
		  ('archive','sam',1000,1,NULL,NULL),('archive','sam',3000,0,0,200.3),('default','sam',3000,0,950,951)`,
		`INSERT INTO events(world_id,ts,kind,actor,source,source_ref,payload) VALUES
		  ('archive',1000,'player.died','sam','logs','perk','{"character_name":"First Survivor"}'),
		  ('archive',1900,'player.died','sam','logs','user','{}'),
		  ('archive',2000,'player.connected','sam','logs','join','{"x":30,"y":-20.5,"ignored":"private"}'),
		  ('archive',3000,'player.died','sam','logs','second','{"character_name":"Second Survivor","x":36,"y":90}')`,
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
	if all[0].Character != "Second Survivor" || all[1].Character != "" || all[2].Character != "First Survivor" {
		t.Fatalf("unexpected character attribution: %v", all)
	}
	if all[0].X == nil || *all[0].X != 0 || all[0].Y == nil || *all[0].Y != 200.3 ||
		all[1].X == nil || *all[1].X != 30 || all[1].Y == nil || *all[1].Y != -20.5 ||
		all[2].X != nil || all[2].Y != nil {
		t.Fatalf("unexpected activity locations: %+v", all)
	}
	matches, count := read(base + "&sort=location&filter=30%2C%20-20")
	if count != 1 || len(matches) != 1 || matches[0].ID != all[1].ID {
		t.Fatalf("unexpected location filter: %+v", matches)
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
	if total != 1 || len(other) != 1 || other[0].Actor != "Other Sam" || other[0].Character != "" {
		t.Fatalf("unexpected default-world activity: %v (total %d)", other, total)
	}
}

func TestActivityGroupsReadingBeforeFilteringAndPaging(t *testing.T) {
	db := harnessDB(t)
	_, err := db.Exec(`
		INSERT INTO players(world_id,id,display_name,first_seen_at,last_seen_at) VALUES
			('default','sam','Sam',0,308000),('default','jo','Jo',0,308000);
		INSERT INTO deaths(world_id,player_id,died_at) VALUES ('default','sam',5000);
		INSERT INTO events(ts,kind,actor,source,source_ref,payload) VALUES
			(1000,'player.book_pages','sam','logs','read-1','{"book_type":"Base.Carpentry","title":"Carpentry I","before":0,"page":20,"length":220}'),
			(1500,'player.book_pages','jo','logs','read-2','{"book_type":"Base.Carpentry","title":"Carpentry I","before":0,"page":15,"length":220}'),
			(2000,'player.book_pages','sam','logs','read-3','{"book_type":"Base.Carpentry","title":"Carpentry I","before":20,"page":40,"length":220}'),
			(3000,'player.book_pages','sam','logs','read-4','{"book_type":"Base.Carpentry","title":"Carpentry I","before":40,"page":60,"length":220}'),
			(4000,'player.book_pages','sam','logs','read-5','{"book_type":"Base.Carpentry","title":"Carpentry I","before":40,"page":60,"length":220}'),
			(6000,'player.book_pages','sam','logs','read-6','{"book_type":"Base.Carpentry","title":"Carpentry I","before":60,"page":80,"length":220}'),
			(7000,'player.book_pages','sam','logs','read-7','{"book_type":"Base.Carpentry","title":"Carpentry I","before":90,"page":100,"length":220}'),
			(308000,'player.book_pages','sam','logs','read-8','{"book_type":"Base.Carpentry","title":"Carpentry I","before":100,"page":110,"length":220}');`)
	if err != nil {
		t.Fatal(err)
	}
	h := NewDashboardHandler(db, "default")
	rec := httptest.NewRecorder()
	h.Activity(rec, httptest.NewRequest(http.MethodGet, "/activity?kind=player.book_pages&filter=Carpentry&sort=when&limit=1", nil))
	var result struct {
		Items []activityRow
		Total int
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &result) != nil {
		t.Fatalf("unexpected activity response: %d %s", rec.Code, rec.Body.String())
	}
	if result.Total != 5 || len(result.Items) != 1 {
		t.Fatalf("expected five reading runs and one result on the first page: %s", rec.Body.String())
	}
	row := result.Items[0]
	if row.Time != 1000 || row.Reading == nil || *row.Reading != (activityReading{"Carpentry I", 1, 60, 4000}) {
		t.Fatalf("unexpected reading summary: %s", rec.Body.String())
	}
}

func TestCharacterNameHonorsWorldAndLifeBoundaries(t *testing.T) {
	db := harnessDB(t)
	_, err := db.Exec(`
		INSERT INTO worlds(id,name) VALUES ('archive','Archive');
		INSERT INTO players(world_id,id,display_name,first_seen_at,last_seen_at) VALUES
		  ('archive','sam','Sam',0,0),('default','sam','Sam',0,0);
		INSERT INTO deaths(world_id,player_id,died_at) VALUES ('archive','sam',3000);
		INSERT INTO events(world_id,ts,kind,actor,source,source_ref,payload) VALUES
		  ('archive',2000,'player.zombie_kill_snapshot','sam','logs','life1','{"character_name":"First Survivor"}'),
		  ('archive',4000,'character.created','sam','logs','new','{}'),
		  ('archive',5000,'player.zombie_kill_snapshot','sam','logs','life2','{"character_name":"Second Survivor"}'),
		  ('default',5000,'player.zombie_kill_snapshot','sam','logs','other','{"character_name":"Other World"}');`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		world      string
		start, end int64
		want       string
	}{
		{"archive", 2100, 2900, "First Survivor"},
		{"archive", 3500, 3900, ""},
		{"archive", 4000, 6000, "Second Survivor"},
		{"archive", 2000, 6000, ""},
		{"default", 4000, 6000, "Other World"},
	} {
		got, err := repository.CharacterName(t.Context(), db, tc.world, "sam", tc.start, tc.end)
		if err != nil || got != tc.want {
			t.Fatalf("%+v: got %q, %v", tc, got, err)
		}
	}
	_, err = db.Exec(`
		INSERT INTO deaths(world_id,player_id,died_at) VALUES ('archive','sam',7000);
		INSERT INTO events(world_id,ts,kind,actor,source,source_ref,payload) VALUES
		  ('archive',3000,'player.died','sam','logs','named-death','{"character_name":"First Survivor"}');`)
	if err != nil {
		t.Fatal(err)
	}
	name, err := repository.DeathCharacterName(t.Context(), db, "archive", "sam", 7000, 5000)
	if err != nil || name != "" {
		t.Fatalf("unnamed death inherited the previous life: %q, %v", name, err)
	}
}
