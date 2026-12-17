package learning

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/Dmetrikx/necrolog/internal/repository"
)

func TestLearningCreditsOnlyNewPagesAndClipsExposure(t *testing.T) {
	db, err := repository.Open(filepath.Join(t.TempDir(), "learning.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := repository.Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	setup := []string{
		"INSERT INTO worlds(id,name,created_at) VALUES ('other','Other',1)",
		"INSERT INTO players(id,display_name,first_seen_at,last_seen_at) VALUES ('alice','Alice',1,30000)",
		"INSERT INTO deaths(player_id,died_at,hours_alive) VALUES ('alice',15000,1)",
	}
	for _, stmt := range setup {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	add := func(world string, ts int, kind, payload string) {
		t.Helper()
		if _, err := db.Exec("INSERT INTO events(world_id,ts,kind,actor,payload,source,source_ref) VALUES (?,?,?,'alice',?,'logs',?)",
			world, ts, kind, payload, fmt.Sprintf("%s-%d", kind, ts)); err != nil {
			t.Fatal(err)
		}
	}
	book := func(before, page int) string {
		return fmt.Sprintf(`{"book_type":"Base.BookCarpentry1","title":"Carpentry 1","before":%d,"page":%d,"length":40}`, before, page)
	}
	add("default", 1000, KindReading, book(0, 20))
	add("default", 2000, KindReading, book(0, 20))
	add("default", 3000, KindReading, book(10, 40))
	add("other", 4000, KindReading, book(0, 40))
	add("default", 17000, KindReading, book(0, 5))
	add("default", 20000, KindTV, `{"game_seconds":120,"elapsed_ms":5000}`)
	add("default", 25000, KindTV, `{"game_seconds":30,"elapsed_ms":5000}`)

	ctx := context.Background()
	profile, err := ForPlayer(ctx, db, "default", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if profile == nil || profile.Activity != (Activity{Player: "Alice", Pages: 45, Finished: 1, TVSeconds: 150}) ||
		len(profile.Books) != 1 || profile.Books[0].Page != 5 {
		t.Fatalf("unexpected profile %+v", profile)
	}
	entries, err := InWindow(ctx, db, "default", 17500, 22500)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0] != (Activity{Player: "Alice", TVSeconds: 75}) {
		t.Fatalf("unexpected window totals %+v", entries)
	}
}
