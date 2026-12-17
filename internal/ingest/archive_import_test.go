package ingest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dmetrikx/necrolog/internal/repository"
	sqlitedb "github.com/Dmetrikx/necrolog/internal/repository/sqlite"
)

func archiveFixture(t *testing.T, root, relative, content string) {
	t.Helper()
	dest := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveImportResumesAfterPartialLineAndRejectsEdits(t *testing.T) {
	ctx := context.Background()
	db, syncer, _ := testEnv(t, &fakeSource{})
	root := t.TempDir()
	const relative = "FirstLive/2026-12-16T01-37-48/2026-12-16_01-37_user.txt"
	first := `[16-12-26 01:38:01.000] 76561198010785339 "Bob" fully connected (10,20,0).` + "\n"
	second := `[16-12-26 01:39:01.000] user Bob died at (10,20,0) (non pvp).`
	archiveFixture(t, root, relative, first+second)
	importer := NewArchiveImporter(root, time.UTC, syncer.store)
	if err := importer.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if offset := count(t, db, "SELECT byte_offset FROM archive_import_files"); offset != len(first) {
		t.Fatalf("partial tail checkpoint = %d, want %d", offset, len(first))
	}
	archiveFixture(t, root, relative, first+second+"\n")
	if err := importer.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM events"); n != 2 {
		t.Fatalf("events after append = %d, want 2", n)
	}

	fixture := first + second + "\n"
	for _, tc := range []struct{ body, message string }{
		{strings.Replace(fixture, "Bob", "Eve", 1), "previously imported archive bytes changed"},
		{first, "archive file was truncated"},
	} {
		archiveFixture(t, root, relative, tc.body)
		if err := importer.Run(ctx); err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Fatalf("modified archive error = %v, want %q", err, tc.message)
		}
	}
	if n := count(t, db, "SELECT COUNT(*) FROM events"); n != 2 {
		t.Errorf("changed files modified committed events: %d", n)
	}
	if offset := count(t, db, "SELECT byte_offset FROM archive_import_files"); offset != len(fixture) {
		t.Fatalf("changed archive moved checkpoint to %d, want %d", offset, len(fixture))
	}
	if n := count(t, db, "SELECT COUNT(*) FROM notifications"); n != 0 {
		t.Fatalf("archive failures enqueued %d notifications", n)
	}
}

func TestArchiveImportKeepsCommittedBatchesAfterFileError(t *testing.T) {
	ctx := context.Background()
	db, syncer, _ := testEnv(t, &fakeSource{})
	root := t.TempDir()
	const name = "FirstLive/2026-12-16T01-37-48/2026-12-16_01-37_user.txt"
	first := `[16-12-26 01:38:01.000] 76561198010785339 "Bob" fully connected (10,20,0).` + "\n"
	second := `[16-12-26 01:39:01.000] user Bob died at (10,20,0) (non pvp).` + "\n"
	padding := strings.Repeat("a", archiveBatchBytes/2) + "\n"
	committed := first + padding + padding
	archiveFixture(t, root, name, committed+strings.Repeat("z", archiveBatchBytes+1)+"\n")
	importer := NewArchiveImporter(root, time.UTC, syncer.store)
	if err := importer.Run(ctx); err == nil {
		t.Fatal("oversized input line returned success")
	}
	if n := count(t, db, "SELECT COUNT(*) FROM events"); n != 1 {
		t.Fatalf("events in committed batch = %d, want 1", n)
	}
	if offset := count(t, db, "SELECT byte_offset FROM archive_import_files"); offset != len(committed) {
		t.Fatalf("checkpoint = %d, want %d", offset, len(committed))
	}
	archiveFixture(t, root, name, committed+second)
	if err := importer.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM events"); n != 2 {
		t.Fatalf("events after retry = %d, want 2", n)
	}
}

func TestArchiveImportAndLiveSyncShareEventIdentity(t *testing.T) {
	ctx := context.Background()
	src := realFixtures(t)
	db, live, _ := testEnv(t, src)
	if err := repository.ConfigureWorld(ctx, db, "FirstLive", "First live"); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for name, body := range src.files {
		archiveFixture(t, root, "FirstLive/2026-12-16T01-37-48/"+name, body)
	}
	if err := NewArchiveImporter(root, time.UTC, live.store).Run(ctx); err != nil {
		t.Fatal(err)
	}
	before := count(t, db, "SELECT COUNT(*) FROM events")
	if before == 0 {
		t.Fatal("archive produced no events")
	}
	if err := live.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if after := count(t, db, "SELECT COUNT(*) FROM events"); before != after {
		t.Fatalf("live sync duplicated archived events: %d -> %d", before, after)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM deaths WHERE historical = 0"); n != 0 {
		t.Fatalf("replaying archived death made %d deaths eligible to announce", n)
	}
}

func TestArchiveZombieAttackIgnoresReplayOffsetsAndPlayerProjections(t *testing.T) {
	ctx := context.Background()
	db, syncer, _ := testEnv(t, &fakeSource{})
	root := t.TempDir()
	line := `[15-12-26 02:55:13.907][INFO] Combat: wielder="Bob" coords="(10,20,0)" hit target="Bob" coords="(10,20,0)" weapon="zombie" damage=-1.000000.` + "\n"
	archiveFixture(t, root, "servertest/startup-one/old_pvp.txt", line)
	archiveFixture(t, root, "servertest/startup-copy/different_pvp.txt", "header before the hit\n"+line)
	archiveFixture(t, root, "FirstLive/startup-two/logs_previous/old_pvp.txt", line)
	importer := NewArchiveImporter(root, time.UTC, syncer.store)
	for range 2 {
		if err := importer.Run(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, db, "SELECT COUNT(*) FROM events WHERE world_id='servertest' AND kind='player.zombie_attack'"); n != 1 {
		t.Fatalf("expected one attack across archive copies, got %d", n)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM events WHERE world_id='FirstLive'"); n != 0 {
		t.Fatalf("nested combat logs leaked %d events into FirstLive", n)
	}
	for _, table := range []string{"players", "sessions", "deaths", "notifications"} {
		if n := count(t, db, "SELECT COUNT(*) FROM "+table); n != 0 {
			t.Fatalf("attacks unexpectedly wrote %d rows to %s", n, table)
		}
	}
}

func TestArchiveDisconnectOnlyClosesItsOwnLogSession(t *testing.T) {
	ctx := context.Background()
	liveConnect := `[16-12-26 02:05:01.000] 76561198010785339 "Bob" fully connected (10,20,0).` + "\n"
	db, live, _ := testEnv(t, &fakeSource{files: map[string]string{"2026-12-16_02-00_user.txt": liveConnect}})
	if err := repository.ConfigureWorld(ctx, db, "FirstLive", "First live"); err != nil {
		t.Fatal(err)
	}
	if err := live.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	const first = "FirstLive/2026-12-16T01-00-00/2026-12-16_01-00_user.txt"
	connect := `[16-12-26 01:05:01.000] 76561198010785339 "Bob" fully connected (10,20,0).` + "\n"
	disconnect := `[16-12-26 01:07:01.000] 76561198010785339 "Bob" disconnected player (10,20,0).` + "\n"
	laterDisconnect := strings.Replace(disconnect, "01:07:01", "03:07:01", 1)
	archiveFixture(t, root, first, connect)
	archiveFixture(t, root, "FirstLive/2026-12-16T03-00-00/2026-12-16_03-00_user.txt", laterDisconnect)
	importer := NewArchiveImporter(root, time.UTC, live.store)
	if err := importer.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM sessions WHERE ended_at IS NOT NULL"); n != 0 {
		t.Fatalf("unrelated disconnect closed %d sessions", n)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM events WHERE kind = 'player.disconnected'"); n != 1 {
		t.Fatalf("parser recorded %d disconnect events, want 1", n)
	}
	archiveFixture(t, root, first, connect+disconnect)
	if err := importer.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if duration := count(t, db, "SELECT duration_ms FROM sessions WHERE end_reason = 'disconnect'"); duration != 120000 {
		t.Fatalf("matching archive session duration = %d, want 120000", duration)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM sessions WHERE archive_log = '' AND ended_at IS NULL"); n != 1 {
		t.Fatalf("live open sessions = %d, want 1", n)
	}
}

func TestArchiveSkillsPreserveLaterLiveLevels(t *testing.T) {
	ctx := context.Background()
	db, live, _ := testEnv(t, &fakeSource{})
	if err := repository.ConfigureWorld(ctx, db, "FirstLive", "First live"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
INSERT INTO players (world_id, id, display_name, first_seen_at, last_seen_at)
VALUES ('FirstLive', 'dmetrikx', 'dmetrikx', 2000000000000, 2000000000000);
INSERT INTO skill_levels (world_id, player_id, perk, level, updated_at)
VALUES ('FirstLive', 'dmetrikx', 'Axe', 4, 2000000000000);`); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	archiveFixture(t, root, "FirstLive/2026-07-31T02-52-00/2026-07-31_02-52_PerkLog.txt", loadFixture(t, "PerkLog.txt"))
	if err := NewArchiveImporter(root, time.UTC, live.store).Run(ctx); err != nil {
		t.Fatal(err)
	}
	if level := count(t, db, "SELECT level FROM skill_levels WHERE player_id = 'dmetrikx' AND perk = 'Axe'"); level != 4 {
		t.Fatalf("archived snapshot overwrote live Axe level: %d", level)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM skill_events WHERE player_id = 'dmetrikx' AND perk = 'Axe' AND level = 1"); n != 1 {
		t.Fatalf("historical Axe level observations = %d, want 1", n)
	}
}

func TestArchiveImportIgnoresCrossWorldCopiesInRotatedFolders(t *testing.T) {
	ctx := context.Background()
	db, syncer, _ := testEnv(t, &fakeSource{})
	root := t.TempDir()
	const first = "2026-12-15_23-04_user.txt"
	const second = "2026-12-16_01-37_user.txt"
	const firstLiveLine = `[16-12-26 01:39:01.000] user Alice died at (10,20,0) (non pvp).` + "\n"
	const serverTestLine = `[15-12-26 23:06:01.000] user Bob died at (30,40,0) (non pvp).` + "\n"
	archiveFixture(t, root, "FirstLive/2026-12-16T14-40-12/"+second, firstLiveLine)
	archiveFixture(t, root, "FirstLive/2026-12-16T14-40-12/logs_2026-12-15_23-11/"+first, serverTestLine)
	archiveFixture(t, root, "servertest/2026-12-15T22-01-56/"+first, serverTestLine)
	archiveFixture(t, root, "servertest/2026-12-15T22-01-56/logs_2026-12-16_01-40/"+second, firstLiveLine)

	importer := NewArchiveImporter(root, time.UTC, syncer.store)
	for range 2 {
		if err := importer.Run(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, db, `SELECT COUNT(*) FROM events
WHERE (world_id = 'FirstLive' AND actor = 'alice') OR (world_id = 'servertest' AND actor = 'bob')`); n != 2 {
		t.Fatalf("events assigned to their direct startup folder's world = %d, want 2", n)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM events"); n != 2 {
		t.Errorf("events = %d, want 2 without rotated copies", n)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM archive_import_files"); n != 2 {
		t.Errorf("checkpoints = %d, want only 2 direct files", n)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM notifications"); n != 0 {
		t.Errorf("backfill enqueued %d notifications", n)
	}
}

func TestArchiveImportIsWorldScopedAndSilentAcrossReplays(t *testing.T) {
	ctx := context.Background()
	src := realFixtures(t)
	db, syncer, _ := testEnv(t, src)
	if err := repository.ConfigureWorld(ctx, db, "FirstLive", "First live"); err != nil {
		t.Fatal(err)
	}
	if err := syncer.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	live := count(t, db, "SELECT COUNT(*) FROM events WHERE world_id = 'FirstLive'")
	root := t.TempDir()
	for name, body := range src.files {
		archiveFixture(t, root, "FirstLive/2026-12-16T01-37-48/"+name, body)
		archiveFixture(t, root, "servertest/2026-12-16T01-37-48/"+name, body)
		archiveFixture(t, root, "servertest/2026-12-16T14-40-12/"+name, body)
	}
	importer := NewArchiveImporter(root, time.UTC, syncer.store)
	for range 2 {
		if err := importer.Run(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for _, world := range []string{"FirstLive", "servertest"} {
		if n := count(t, db, "SELECT COUNT(*) FROM events WHERE world_id = ?", world); n != live {
			t.Errorf("%s events = %d, want %d", world, n, live)
		}
	}
	if n := count(t, db, "SELECT COUNT(*) FROM archive_import_files"); n != 6 {
		t.Errorf("checkpoints = %d, want six world-relative files", n)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM ingest_runs WHERE source = 'archive-import' AND events_ingested = 0"); n != 1 {
		t.Errorf("zero-event archive runs = %d, want one replay", n)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM deaths WHERE world_id = 'servertest' AND historical = 1"); n != 3 {
		t.Errorf("historical deaths = %d, want 3", n)
	}
	rows, err := sqlitedb.New(db).ListDeathsAwaitingObituary(ctx, sqlitedb.ListDeathsAwaitingObituaryParams{
		SettledBefore: time.Now().AddDate(1, 0, 0).UnixMilli(), MaxAttempts: 3, MaxRows: 100,
	})
	if err != nil || len(rows) != 3 {
		t.Fatalf("announcement queue = %d, %v, want only three live deaths", len(rows), err)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM notifications"); n != 0 {
		t.Errorf("backfill enqueued %d notifications", n)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM active_world WHERE world_id = 'FirstLive'"); n != 1 {
		t.Fatal("backfill changed active world")
	}
}

func TestSkillLevelChangesDeduplicateAcrossLiveAndArchive(t *testing.T) {
	ctx := context.Background()
	const first = `[16-12-26 01:38:01.000] [76561198010785339][Bob][10,20,0][Level Changed][Woodwork][2][Hours Survived: 41].` + "\n"
	const second = `[16-12-26 01:39:01.000] [76561198010785339][Bob][10,20,0][Level Changed][Woodwork][3][Hours Survived: 41].` + "\n"
	source := &fakeSource{files: map[string]string{"2026-12-16_01-37_PerkLog.txt": second}}
	db, syncer, _ := testEnv(t, source)
	if err := repository.ConfigureWorld(ctx, db, "FirstLive", "FirstLive"); err != nil {
		t.Fatal(err)
	}
	if err := syncer.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	archiveFixture(t, root, "FirstLive/2026-12-16T01-37-00/2026-12-16_01-37_PerkLog.txt", first+second)
	importer := NewArchiveImporter(root, time.UTC, syncer.store)
	for range 2 {
		if err := importer.Run(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, db, "SELECT COUNT(*) FROM events WHERE world_id='FirstLive' AND kind='skill.level_changed'"); n != 2 {
		t.Fatalf("level change events = %d, want 2", n)
	}
	if level := count(t, db, "SELECT level FROM skill_levels WHERE world_id='FirstLive' AND player_id='bob' AND perk='Woodwork'"); level != 3 {
		t.Fatalf("latest Woodwork level = %d, want 3", level)
	}
}
