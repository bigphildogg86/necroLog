package report

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dmetrikx/necrolog/internal/repository"
)

func TestKillHighlightsUseBoundedIncreasesAndOneFinalTallyPerLife(t *testing.T) {
	db, err := repository.Open(filepath.Join(t.TempDir(), "kills.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := repository.Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`INSERT INTO worlds(id,name) VALUES ('other','Other')`,
		`INSERT INTO players(world_id,id,display_name,first_seen_at,last_seen_at) VALUES
			('default','sam','Sam',1,90000),('other','sam','Other Sam',1,90000),
			('default','lin','Lin',1,90000),('default','lee','Lee',1,90000),
			('default','jo','Jo',1,90000)`,
		`INSERT INTO deaths(world_id,player_id,died_at,zombie_kills) VALUES
			('default','sam',44000,17),('default','lee',57000,44),('default','jo',45000,NULL)`,
		`INSERT INTO events(world_id,ts,kind,actor,payload,source,source_ref) VALUES
			('default',19000,'player.zombie_kill_snapshot','sam','{"zombie_kills":"2","character_name":"Bill"}','logs','a'),
			('default',22000,'player.zombie_kill_snapshot','sam','{"zombie_kills":"10","character_name":"Bill"}','logs','b'),
			('default',29000,'player.zombie_kill_snapshot','sam','{"zombie_kills":"15","character_name":"Bill"}','logs','c'),
			('default',29000,'player.zombie_kill_snapshot','sam','{"zombie_kills":"15","character_name":"Bill"}','logs','copy'),
			('default',32000,'player.zombie_kill_snapshot','sam','{"zombie_kills":"12","character_name":"Bill"}','logs','lower'),
			('default',43000,'player.died','sam','{"zombie_kills":"17","character_name":"Bill"}','logs','d'),
			('default',43100,'player.died','sam','{"zombie_kills":"17","character_name":"Bill"}','logs','d-copy'),
			('default',50000,'character.created','sam','{}','logs','e'),
			('default',51000,'player.zombie_kill_snapshot','sam','{"zombie_kills":"2","character_name":"Alex"}','logs','f'),
			('default',60000,'player.zombie_kill_snapshot','sam','{"zombie_kills":"99","character_name":"Alex"}','logs','g'),
			('other',20000,'character.created','sam','{}','logs','h'),
			('other',25000,'player.zombie_kill_snapshot','sam','{"zombie_kills":"55","character_name":"Other"}','logs','i'),
			('default',20000,'character.created','lin','{}','logs','j'),
			('default',27000,'player.zombie_kill_snapshot','lin','{"zombie_kills":"5","character_name":"Casey"}','logs','k'),
			('default',23000,'player.zombie_kill_snapshot','jo','{"zombie_kills":"10"}','logs','l'),
			('default',30000,'player.zombie_kill_snapshot','jo','{"zombie_kills":"11"}','logs','m'),
			('default',47000,'player.zombie_kill_snapshot','jo','{"zombie_kills":"18"}','logs','n')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	facts, err := New(db, nil, nil, nil).Collect(context.Background(), SessionRecap, "default",
		time.UnixMilli(20000), time.UnixMilli(60000))
	if err != nil {
		t.Fatal(err)
	}
	want := []KillHighlight{
		{Player: "Sam", Character: "Bill", Kills: 7},
		{Player: "Lin", Character: "Casey", Kills: 5},
		{Player: "Sam", Character: "Alex", Kills: 2},
		{Player: "Jo", Kills: 1},
	}
	if facts.ZombieKills != 15 || !slices.Equal(facts.KillHighlights, want) {
		t.Fatalf("kills = %d, highlights = %+v, want %+v", facts.ZombieKills, facts.KillHighlights, want)
	}
	if !strings.Contains(facts.Summary(), "Sam (Bill) accounted for 7") {
		t.Fatalf("missing named fallback highlight: %s", facts.Summary())
	}
}

func TestRoadkillsRequireImpactAndEnclosingDriverSamples(t *testing.T) {
	db, err := repository.Open(filepath.Join(t.TempDir(), "roadkills.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := repository.Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO players(world_id,id,display_name,first_seen_at,last_seen_at) VALUES ('default','sam','Sam',1,100000)"); err != nil {
		t.Fatal(err)
	}
	add := func(ts int, kind, payload string) {
		t.Helper()
		_, err := db.Exec("INSERT INTO events(world_id,ts,kind,actor,payload,source,source_ref) VALUES ('default',?,?,'sam',?,'logs',?)", ts, kind, payload, ts)
		if err != nil {
			t.Fatal(err)
		}
	}
	add(1000, "player.zombie_kill_snapshot", `{"zombie_kills":"1","driver_sample":"driver_enter","character_name":"Bill"}`)
	add(3000, "player.vehicle_zombie_hit", "{}")
	add(3100, "player.vehicle_zombie_hit", "{}")
	add(4000, "player.zombie_kill_snapshot", `{"zombie_kills":"3"}`)
	add(5000, "player.zombie_kill_snapshot", `{"zombie_kills":"4","driver_sample":"driver_exit"}`)
	add(6000, "player.zombie_kill_snapshot", `{"zombie_kills":"4"}`)
	add(7000, "player.zombie_kill_snapshot", `{"zombie_kills":"4","driver_sample":"driver_enter"}`)
	add(8000, "player.zombie_kill_snapshot", `{"zombie_kills":"5","driver_sample":"driver_exit"}`)
	add(9000, "player.zombie_kill_snapshot", `{"zombie_kills":"5","driver_sample":"driver_enter"}`)
	add(10000, "player.vehicle_zombie_hit", "{}")
	add(11000, "player.disconnected", "{}")
	add(12000, "player.zombie_kill_snapshot", `{"zombie_kills":"6","driver_sample":"driver_exit"}`)
	collect := func(start int64) Facts {
		t.Helper()
		facts, err := New(db, nil, nil, nil).Collect(context.Background(), SessionRecap, "default",
			time.UnixMilli(start), time.UnixMilli(13000))
		if err != nil {
			t.Fatal(err)
		}
		return facts
	}
	facts := collect(1000)
	if facts.ZombieKills != 5 || len(facts.KillHighlights) != 1 || facts.KillHighlights[0].LikelyRoadkills != 2 {
		t.Fatalf("total = %d, highlights = %+v", facts.ZombieKills, facts.KillHighlights)
	}
	if !strings.Contains(facts.Summary(), "Sam (Bill) had 2 likely roadkills") {
		t.Fatalf("missing roadkills in fallback: %s", facts.Summary())
	}
	total, err := PlayerRoadkills(context.Background(), db, "default", "sam", 1000, 13000)
	if err != nil || total != 2 {
		t.Fatalf("account roadkills = %d, err = %v", total, err)
	}
	other, err := PlayerRoadkills(context.Background(), db, "default", "someone-else", 1000, 13000)
	if err != nil || other != 0 {
		t.Fatalf("other account roadkills = %d, err = %v", other, err)
	}
	clipped := collect(2000)
	if len(clipped.KillHighlights) != 1 || clipped.KillHighlights[0].LikelyRoadkills != 0 {
		t.Fatalf("clipped driver stint credited: %+v", clipped.KillHighlights)
	}
}
