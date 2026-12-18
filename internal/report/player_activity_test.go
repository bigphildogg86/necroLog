package report

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dmetrikx/necrolog/internal/repository"
)

func TestReportedSkillGainsAndEncountersUseWorldWindowAndLife(t *testing.T) {
	db, err := repository.Open(filepath.Join(t.TempDir(), "activity.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := repository.Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
		INSERT INTO worlds(id,name) VALUES ('other','Other');
		INSERT INTO players(id,display_name,first_seen_at,last_seen_at) VALUES ('sam','Sam',1,90000);
		INSERT INTO deaths(player_id,died_at) VALUES ('sam',50000);
		INSERT INTO events(ts,kind,actor,payload,source,source_ref) VALUES
		 (1000,'skill.snapshot','sam','{"skills":{"Woodwork":2}}','logs','old-snapshot'),
		 (11000,'skill.level_changed','sam','{"skills":{"Woodwork":3}}','logs','gain'),
		 (12000,'skill.level_changed','sam','{"skills":{"Woodwork":3}}','logs','duplicate-reading'),
		 (13000,'player.zombie_attack','sam','{"x":50,"y":100,"z":0}','logs','first-hit'),
		 (14000,'player.zombie_attack','sam','{"x":51,"y":101,"z":0}','logs','nearby-hit'),
		 (15000,'player.zombie_attack','sam','{"x":80,"y":100,"z":0}','logs','remote-hit'),
		 (51000,'character.created','sam','{}','logs','created'),
		 (52000,'skill.level_changed','sam','{"skills":{"Woodwork":1}}','logs','new-life'),
		 (52500,'survivor.xp_gain','sam','{"perk":"Woodwork","xp_milli":"4530"}','logs','xp'),
		 (53000,'survivor.injuries','sam','{"bites":"1","scratches":"2","bleeding":"3"}','logs','private'),
		 (90000,'skill.level_changed','sam','{"skills":{"Woodwork":8}}','logs','outside');
		INSERT INTO events(world_id,ts,kind,actor,payload,source,source_ref) VALUES
		 ('other',17000,'skill.level_changed','sam','{"skills":{"Axe":9}}','logs','other-world');`)
	if err != nil {
		t.Fatal(err)
	}
	facts, err := New(db, nil, nil, nil).Collect(context.Background(), SessionRecap, "default", time.UnixMilli(10000), time.UnixMilli(90000))
	if err != nil {
		t.Fatal(err)
	}
	if len(facts.SkillGains) != 2 || facts.SkillGains[0].Previous == nil || *facts.SkillGains[0].Previous != 2 ||
		facts.SkillGains[0].Level != 3 || facts.SkillGains[1].Level != 1 || facts.SkillGains[1].Previous != nil {
		t.Fatalf("incorrect related-life gains: %+v", facts.SkillGains)
	}
	if len(facts.Encounters) != 2 || facts.Encounters[0].Hits != 2 || facts.Encounters[1].Hits != 1 ||
		facts.ZombieKills != 0 || facts.ZombieAttacks != 3 {
		t.Fatalf("incorrect hit grouping: %+v", facts.Encounters)
	}
	if len(facts.SurvivorActivity) != 1 || facts.SurvivorActivity[0].XP != 4.53 {
		t.Fatalf("incorrect survivor observations: %+v", facts.SurvivorActivity)
	}
	factJSON, err := facts.JSON()
	if err != nil || strings.Contains(factJSON, "bleeding") || !strings.Contains(facts.Summary(), "from 2 to 3") {
		t.Fatalf("unsafe or incorrect recap facts: %s (%v)", factJSON, err)
	}
}

func TestSurvivorProseRequiresIndependentObservations(t *testing.T) {
	facts := `{"combat_encounters":[{"player":"Sam"}],"survivor_activity":[{"player":"Sam","mode":"passenger"}]}`
	if !impliesSurvivorActivitySequence(facts, "Sam took two zombie hits while riding as a passenger.") {
		t.Fatal("accepted an unobserved relationship")
	}
	if impliesSurvivorActivitySequence(facts, "Sam took two recorded zombie hits. Lee died after 18 hours of survival.") {
		t.Fatal("rejected a recorded survival duration beside an independent encounter")
	}
	if !impliesSurvivorActivitySequence(facts, "Lee died after 18 hours while driving.") {
		t.Fatal("accepted an unsupported circumstance alongside a survival duration")
	}
	if impliesSurvivorActivitySequence(facts, "Sam took two recorded zombie hits. Sam was also observed as a passenger.") {
		t.Fatal("rejected independent observations")
	}
}
