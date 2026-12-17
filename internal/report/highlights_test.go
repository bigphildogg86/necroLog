package report

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dmetrikx/necrolog/internal/repository"
)

func TestFullDayKeepsEarlyGameplayHighlightsAndWindowTotals(t *testing.T) {
	db, err := repository.Open(filepath.Join(t.TempDir(), "highlights.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := repository.Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	if err := repository.ConfigureExcludedPlayers(context.Background(), db, []string{"admin"}); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO players(id,display_name,first_seen_at,last_seen_at) VALUES
		 ('alice','Alice',0,0),('bob','Bob',0,0),('chris','Chris',0,0),('dana','Dana',0,0),('admin','Admin',0,0)`,
		`INSERT INTO deaths(player_id,died_at,hours_alive) VALUES ('alice',1000,18),('alice',2000,1),
		 ('alice',3000,2),('bob',4000,8),('chris',5000,4),('dana',86400000,90),('admin',900,99)`,
		`WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<45)
		 INSERT INTO events(ts,kind,actor,payload,source,source_ref)
		 SELECT 86300000+x,'character.created','alice','{}','logs','created-'||x FROM n`,
		`INSERT INTO events(ts,kind,actor,payload,source,source_ref) VALUES
		 (10000,'skill.snapshot','bob','{"skills":{"Cooking":3}}','logs','skill'),
		 (11000,'player.zombie_attack','alice','{}','logs','hit'),
		 (12000,'player.connected','alice','{}','logs','join'),
		 (12001,'player.connected','admin','{}','logs','admin-join')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Unix(0, 0)
	facts, err := New(db, nil, nil, nil).Collect(context.Background(), SessionRecap, "default", start, start.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if facts.Deaths != 5 || facts.Creations != 45 || facts.ZombieAttacks != 1 || facts.Connections != 1 || !facts.MoreEvents {
		t.Fatalf("unexpected full-window totals: %#v", facts)
	}
	want := []string{"Alice", "Bob", "Chris"}
	if len(facts.Events) != 6 {
		t.Fatalf("expected six highlights, got %#v", facts.Events)
	}
	for i, player := range want {
		if facts.Events[i].Kind != "player.died" || facts.Events[i].Player != player {
			t.Fatalf("expected early deaths across three survivors, got %#v", facts.Events)
		}
	}
	if facts.Events[3].Kind != "skill.snapshot" || facts.Events[3].Skills[0].Name != "Cooking" {
		t.Fatalf("early skill was crowded out by late creations: %#v", facts.Events)
	}
	summary := facts.Summary()
	if !strings.Contains(summary, "Alice died with 18 recorded survival hours") ||
		!strings.Contains(summary, "Bob had a recorded Cooking level of 3") ||
		strings.Contains(summary, "connections") {
		t.Fatalf("fallback should retain detailed gameplay highlights: %s", summary)
	}
}
