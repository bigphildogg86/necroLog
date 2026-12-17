package api

import (
	"context"
	"testing"
)

func TestCharacterNamesFollowLivesWithinOneWorld(t *testing.T) {
	db := harnessDB(t)
	h := NewDashboardHandler(db, "default")
	for _, fixture := range []string{
		`INSERT INTO worlds(id,name) VALUES ('another','Another')`,
		`INSERT INTO players(world_id,id,display_name,first_seen_at,last_seen_at) VALUES
			('default','sam','Sam',1,50000),('another','sam','Sam',1,50000)`,
		`INSERT INTO deaths(world_id,player_id,died_at,zombie_kills) VALUES
			('default','sam',20000,7),('default','sam',40000,2)`,
		`INSERT INTO events(world_id,ts,kind,actor,payload,source,source_ref) VALUES
			('default',19000,'player.zombie_kill_snapshot','sam','{"zombie_kills":"6","character_name":"First Survivor"}','logs','1'),
			('default',20500,'player.died','sam','{"zombie_kills":"7","character_name":"First Survivor"}','logs','2'),
			('default',41000,'player.died','sam','{"zombie_kills":"2"}','logs','3'),
			('another',41000,'player.died','sam','{"zombie_kills":"2","character_name":"Other World"}','logs','4'),
			('default',50000,'player.zombie_kill_snapshot','sam','{"zombie_kills":"3","character_name":"New Survivor"}','logs','5')`,
	} {
		if _, err := db.Exec(fixture); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	names, err := h.deathCharacterNames(ctx, "default", "sam")
	if err != nil || len(names) != 1 {
		t.Fatalf("names = %v, err = %v", names, err)
	}
	var firstDeath int64
	if err := db.QueryRow("SELECT id FROM deaths WHERE died_at=20000").Scan(&firstDeath); err != nil {
		t.Fatal(err)
	}
	if names[firstDeath] != "First Survivor" {
		t.Fatalf("incorrect past life names: %v", names)
	}
	records, err := h.zombieKillRecords(ctx, "default", "sam", false)
	if err != nil || len(records) != 1 || records[0].CurrentCharacter != "New Survivor" || records[0].ZombieKills != 12 {
		t.Fatalf("incorrect current character: %+v, %v", records, err)
	}
}
