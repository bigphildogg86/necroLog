package api

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestLifeTimelineCombinesRecordedEventsWithinLife(t *testing.T) {
	db := harnessDB(t)
	_, err := db.Exec(`
		INSERT INTO worlds(id,name) VALUES ('archive','Archive'),('other','Other');
		INSERT INTO players(world_id,id,display_name,first_seen_at,last_seen_at) VALUES
			('archive','sam','Sam',0,8500),('archive','jo','Jo',0,8500),('other','sam','Other Sam',0,8500);
		INSERT INTO deaths(world_id,player_id,died_at,zombie_kills) VALUES ('archive','sam',5500,8);
		INSERT INTO events(world_id,ts,kind,actor,source,source_ref,payload) VALUES
			('archive',1390,'skill.level_changed','sam','logs','life-timeline-1','{"skills":{"Axe":9}}'),
			('archive',1500,'character.created','sam','logs','life-timeline-2','{}'),
			('archive',1600,'skill.snapshot','sam','logs','life-timeline-3','{"skills":{"Axe":2}}'),
			('archive',1700,'skill.level_changed','sam','logs','life-timeline-4','{"skills":{"Axe":3},"x":0,"y":420,"extra":"private"}'),
			('archive',1701,'skill.level_changed','sam','logs','life-timeline-5','{"skills":{"Axe":3}}'),
			('archive',1750,'skill.level_changed','sam','logs','life-timeline-6','{"skills":{"Axe":2}}'),
			('archive',1800,'player.zombie_kill_snapshot','sam','logs','life-timeline-7','{"zombie_kills":"3"}'),
			('archive',1900,'player.zombie_kill_snapshot','sam','logs','life-timeline-8','{"zombie_kills":"3"}'),
			('archive',2000,'player.zombie_kill_snapshot','sam','logs','life-timeline-9','{"zombie_kills":"2"}'),
			('archive',2100,'player.zombie_kill_snapshot','sam','logs','life-timeline-10','{"zombie_kills":"5"}'),
			('archive',2200,'player.book_pages','sam','logs','life-timeline-11','{"book_type":"Base.Book","title":"A book","before":4,"page":10,"length":14}'),
			('archive',2250,'player.book_pages','sam','logs','life-timeline-12','{"book_type":"Base.Book","title":"A book","before":3,"page":10,"length":14}'),
			('archive',2300,'player.book_pages','sam','logs','life-timeline-13','{"book_type":"Base.Book","title":"A book","before":5,"page":14,"length":14}'),
			('archive',2400,'player.zombie_attack','sam','logs','life-timeline-14','{"x":310,"y":420,"z":0}'),
			('archive',2450,'player.zombie_attack','sam','logs','life-timeline-15','{"x":312,"y":422,"z":0}'),
			('archive',2460,'player.zombie_attack','sam','logs','life-timeline-16','{"x":400,"y":420,"z":0}'),
			('archive',2500,'player.zombie_attack','sam','logs','life-timeline-17','{"x":"400","y":420}'),
			('archive',3000,'survivor.injuries','sam','logs','life-timeline-18','{"x":55,"y":90}'),
			('archive',5600,'player.zombie_kill_snapshot','sam','logs','life-timeline-19','{"zombie_kills":"9"}'),
			('archive',6000,'character.created','sam','logs','life-timeline-20','{}'),
			('archive',6200,'skill.level_changed','sam','logs','life-timeline-21','{"skills":{"Cooking":4}}'),
			('archive',1700,'skill.level_changed','jo','logs','life-timeline-22','{"skills":{"Axe":7}}'),
			('other',1700,'skill.level_changed','sam','logs','life-timeline-23','{"skills":{"Axe":8}}');`)
	if err != nil {
		t.Fatal(err)
	}
	h := NewDashboardHandler(db, "default")
	ctx := t.Context()
	life, err := h.characterLife(ctx, "archive", "sam", 5500, false)
	if err != nil {
		t.Fatal(err)
	}
	page, err := h.lifeTimeline(ctx, "archive", "sam", life.start, life.end, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertEntries := func(page *lifeTimelinePage, want []string) {
		t.Helper()
		if len(page.Items) != len(want) {
			t.Fatalf("got %d items, want %d: %s", len(page.Items), len(want), page.Items)
		}
		for i, encoded := range page.Items {
			var item, expected map[string]any
			if err := json.Unmarshal(encoded, &item); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(want[i]), &expected); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(item, expected) {
				t.Errorf("entry %d = %s, want %s", i, encoded, want[i])
			}
		}
	}
	assertEntries(page, []string{
		`{"at":1700,"kind":"skill","perk":"Axe","level":3,"previous_level":2,"x":0,"y":420}`,
		`{"at":1800,"kind":"kills","total":3,"previous_total":null}`,
		`{"at":2100,"kind":"kills","total":5,"previous_total":3}`,
		`{"at":2200,"kind":"reading","title":"A book","previous_pages":4,"pages":10,"length":14}`,
		`{"at":2300,"kind":"reading","title":"A book","previous_pages":10,"pages":14,"length":14}`,
		`{"at":2400,"kind":"encounter","end":2450,"hits":2,"x":310,"y":420}`,
		`{"at":2460,"kind":"encounter","end":2460,"hits":1,"x":400,"y":420}`,
	})
	current, err := h.characterLife(ctx, "archive", "sam", currentLifeEnd, true)
	if err != nil {
		t.Fatal(err)
	}
	page, err = h.lifeTimeline(ctx, "archive", "sam", current.start, current.end, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertEntries(page, []string{`{"at":6200,"kind":"skill","perk":"Cooking","level":4,"previous_level":null}`})
}

func TestLifeTimelinePagesInChronologicalOrder(t *testing.T) {
	db := harnessDB(t)
	for i := int64(1); i <= lifeTimelineLimit+3; i++ {
		_, err := db.Exec(`INSERT INTO events(world_id,ts,kind,actor,source,source_ref,payload)
			VALUES ('default',?1,'player.zombie_kill_snapshot','sam','logs','timeline-page-'||?1,json_object('zombie_kills',?1))`, i)
		if err != nil {
			t.Fatal(err)
		}
	}
	h := NewDashboardHandler(db, "default")
	newest, err := h.lifeTimeline(t.Context(), "default", "sam", 0, 9999, 0)
	if err != nil {
		t.Fatal(err)
	}
	older, err := h.lifeTimeline(t.Context(), "default", "sam", 0, 9999, lifeTimelineLimit)
	if err != nil {
		t.Fatal(err)
	}
	if !newest.HasOlder || len(newest.Items) != lifeTimelineLimit || older.HasOlder || len(older.Items) != 3 {
		t.Fatalf("unexpected timeline pages: newest %d, older %d", len(newest.Items), len(older.Items))
	}
	for i, encoded := range append(older.Items, newest.Items...) {
		var item struct {
			At int `json:"at"`
		}
		if err := json.Unmarshal(encoded, &item); err != nil {
			t.Fatal(err)
		}
		if item.At != i+1 {
			t.Fatalf("event %d has timestamp %d", i, item.At)
		}
	}
}
