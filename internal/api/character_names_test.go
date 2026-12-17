package api

import (
	"context"
	"testing"

	"github.com/Dmetrikx/necrolog/internal/ingest"
	"github.com/Dmetrikx/necrolog/internal/repository"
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
	for death, want := range map[int64]string{20000: "First Survivor", 40000: ""} {
		name, err := repository.DeathCharacterName(ctx, db, "default", "sam", death, ingest.DeathMergeWindow.Milliseconds())
		if err != nil || name != want {
			t.Fatalf("wrong character for death %d: %q, %v", death, name, err)
		}
	}
	records, err := h.zombieKillRecords(ctx, "default", "sam", false)
	if err != nil || len(records) != 1 || records[0].CurrentCharacter != "New Survivor" || records[0].ZombieKills != 12 {
		t.Fatalf("incorrect current character: %+v, %v", records, err)
	}
}
