package report

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dmetrikx/necrolog/internal/notify"
	"github.com/Dmetrikx/necrolog/internal/repository"
)

func TestObituaryDigestKeepsFullTextAndFitsDiscordLinks(t *testing.T) {
	body := strings.Repeat("A long recorded obituary. ", 65) + "Last sentence."
	digest := ObituaryDigest{World: "A World", Deaths: 10}
	for i := range 10 {
		digest.Entries = append(digest.Entries, DigestEntry{DeathID: int64(i + 1), Player: "Survivor", Text: body})
	}
	if strings.Count(digest.Text(), "Last sentence.") != 10 {
		t.Fatal("site digest dropped the obituary ending")
	}
	post := digest.format("https://pz.example", 3900)
	if len([]rune(post)) > 3900 || strings.Count(post, "[Full obituary]") != 10 ||
		!strings.Contains(post, "https://pz.example/obituaries?death=10&world=A+World") {
		t.Fatal("Discord digest exceeded its budget or dropped an individual obituary link")
	}
}

func TestDailyObituariesPreviewsArchivesButQueuesOnlyLiveDeathsOnce(t *testing.T) {
	ctx := context.Background()
	db, err := repository.Open(filepath.Join(t.TempDir(), "digest.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := repository.Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	// The last completed day spans the US spring-forward change.
	end := time.Date(2026, 3, 9, 0, 0, 0, 0, zone)
	start := end.AddDate(0, 0, -1)
	for _, statement := range []string{
		`INSERT INTO worlds(id,name) VALUES ('other','Other world')`,
		`INSERT INTO players(world_id,id,display_name,first_seen_at,last_seen_at) VALUES
		    ('default','alice','Alice',0,0),('default','bob','Bob',0,0),
		    ('default','old','Archived survivor',0,0),('other','outsider','Other world survivor',0,0)`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`
		INSERT INTO deaths(id,world_id,player_id,died_at,hours_alive,is_pvp,historical) VALUES
		    (1,'default','alice',?,12,0,0), (2,'default','bob',?,5,1,0),
		    (3,'default','old',?,24,0,1), (4,'other','outsider',?,7,0,0),
		    (5,'default','alice',?,2,0,0)`,
		start.UnixMilli(), start.Add(time.Hour).UnixMilli(), start.Add(2*time.Hour).UnixMilli(),
		start.Add(3*time.Hour).UnixMilli(), end.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO obituaries(world_id,death_id,status,body,created_at)
		VALUES ('default',1,'generated','Alice was remembered for her work.',0)`); err != nil {
		t.Fatal(err)
	}

	service := New(db, nil, nil, nil)
	preview, err := service.ObituaryDigest(ctx, "default", start, end, true)
	if err != nil || preview.Deaths != 3 || !strings.Contains(preview.Text(), "Archived survivor") {
		t.Fatalf("unexpected preview %#v: %v", preview, err)
	}
	outbox := notify.NewOutbox(db, nil)
	if err := service.RunDailyObituaries(ctx, end.Add(5*time.Minute), zone, Delivery(outbox, "https://pz.example")); err != nil {
		t.Fatal(err)
	}
	if count, err := outbox.PendingCount(ctx); err != nil || count != 0 {
		t.Fatalf("queued before the settle period: %d, %v", count, err)
	}
	for range 2 {
		if err := service.RunDailyObituaries(ctx, end.Add(30*time.Minute), zone, Delivery(outbox, "https://pz.example")); err != nil {
			t.Fatal(err)
		}
	}
	if count, err := outbox.PendingCount(ctx); err != nil || count != 1 {
		t.Fatalf("expected one outbox entry, got %d, %v", count, err)
	}
	records, err := service.Recent(ctx, "default")
	if err != nil || len(records) != 1 {
		t.Fatalf("unexpected saved digest %#v: %v", records, err)
	}
	record := records[0]
	if record.Kind != DailyObituaries || record.End-record.Start != (23*time.Hour).Milliseconds() ||
		!strings.Contains(record.Body, "2 recorded deaths") || !strings.Contains(record.Body, "Alice was remembered") ||
		!strings.Contains(record.Body, "PvP death recorded") || strings.Contains(record.Body, "Archived survivor") ||
		strings.Contains(record.Body, "Other world survivor") {
		t.Fatalf("unexpected daily digest: %#v", record)
	}
}
