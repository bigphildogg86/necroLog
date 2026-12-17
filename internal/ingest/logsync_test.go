package ingest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dmetrikx/necrolog/internal/ingest/files"
	"github.com/Dmetrikx/necrolog/internal/notify"
	"github.com/Dmetrikx/necrolog/internal/rcon"
	"github.com/Dmetrikx/necrolog/internal/repository"
)

// fakeSource serves in-memory files, so the ingest pipeline can be exercised
// end to end without touching the network.
type fakeSource struct {
	files    map[string]string
	readErrs map[string]error
	reads    int
}

func (f *fakeSource) List(_ context.Context, _ string) ([]files.FileInfo, error) {
	out := make([]files.FileInfo, 0, len(f.files))
	for name, body := range f.files {
		out = append(out, files.FileInfo{Name: name, Size: int64(len(body)), ModTime: time.Now()})
	}
	return out, nil
}

func (f *fakeSource) Stat(_ context.Context, p string) (files.FileInfo, error) {
	body, ok := f.files[filepath.Base(p)]
	if !ok {
		return files.FileInfo{}, os.ErrNotExist
	}
	return files.FileInfo{Name: filepath.Base(p), Size: int64(len(body))}, nil
}

func (f *fakeSource) ReadRange(_ context.Context, p string, offset int64, w io.Writer) (int64, error) {
	if err := f.readErrs[filepath.Base(p)]; err != nil {
		return 0, err
	}
	body, ok := f.files[filepath.Base(p)]
	if !ok {
		return 0, os.ErrNotExist
	}
	if offset > int64(len(body)) {
		return 0, fmt.Errorf("%w: %s", files.ErrFileShrank, p)
	}
	f.reads++
	n, err := io.WriteString(w, body[offset:])
	return int64(n), err
}

func TestSync_ReportsFailureWhenAllRecognizedLogsAreUnreadable(t *testing.T) {
	const name = "2026-07-31_02-52_user.txt"
	src := &fakeSource{
		files:    map[string]string{name: "unreadable", "startup_chat.txt": "ignored"},
		readErrs: map[string]error{name: os.ErrPermission},
	}
	db, syncer, _ := testEnv(t, src)
	if err := syncer.Sync(context.Background()); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("Sync error = %v, want permission denied", err)
	}
	src.files["2026-07-31_03-52_user.txt"] = loadFixture(t, "user.txt")
	if err := syncer.Sync(context.Background()); err != nil {
		t.Fatalf("mixed readable/unreadable sync: %v", err)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM events"); n == 0 {
		t.Fatal("readable log produced no events")
	}
}

func testEnv(t *testing.T, src files.Source) (*sql.DB, *LogSyncer, *notify.Outbox) {
	t.Helper()
	db, err := repository.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := repository.Migrate(db, nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	outbox := notify.NewOutbox(db, nil)
	store := NewStore(db, outbox)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return db, NewLogSyncer(src, "logs", time.UTC, store, 3, logger), outbox
}

func TestSync_LocalLogsResumeAcrossTruncationAndRotation(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db, syncer, _ := testEnv(t, files.NewLocalSource(root))
	syncer.dir = "."
	if err := repository.ConfigureWorld(ctx, db, "rosewood-42", "Rosewood"); err != nil {
		t.Fatal(err)
	}
	sync := func() {
		t.Helper()
		if err := syncer.Sync(ctx); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	name := "2026-07-31_02-52_user.txt"
	line := `[31-07-26 03:08:56.759] 76561198010785339 "dmetrikx" fully connected (10770,10271,0).`
	second := strings.Replace(line, "03:08:56.759", "03:09:00.000", 1)
	write(name, line+"\n"+second)
	sync()
	if n := count(t, db, "SELECT COUNT(*) FROM events WHERE world_id = 'rosewood-42'"); n != 1 {
		t.Fatalf("events after partial line = %d, want 1", n)
	}
	write(name, "")
	sync()
	if offset := count(t, db, "SELECT byte_offset FROM ingest_files WHERE name = ?", name); offset != 0 {
		t.Fatalf("offset after truncation = %d, want 0", offset)
	}
	write(name, line+"\n"+second+"\n")
	sync()
	write("2026-07-31_04-00_user.txt", strings.Replace(line, "03:08:56.759", "04:00:00.000", 1)+"\n")
	sync()
	sync()
	if n := count(t, db, "SELECT COUNT(*) FROM events WHERE world_id = 'rosewood-42'"); n != 3 {
		t.Fatalf("events after regrowth, rotation, and replay = %d, want 3", n)
	}
}

func loadFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "ingest", "logs", "testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return string(b)
}

func count(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

// realFixtures builds a source from the captured server logs, named the way
// the server actually names them.
func realFixtures(t *testing.T) *fakeSource {
	return &fakeSource{files: map[string]string{
		"2026-07-31_02-52_user.txt":    loadFixture(t, "user.txt"),
		"2026-07-31_02-52_PerkLog.txt": loadFixture(t, "PerkLog.txt"),
	}}
}

func TestSync_IngestsRealFixtures(t *testing.T) {
	ctx := context.Background()
	src := realFixtures(t)
	db, syncer, _ := testEnv(t, src)

	if err := syncer.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	if n := count(t, db, `SELECT COUNT(*) FROM players`); n != 4 {
		t.Errorf("players = %d, want 4", n)
	}
	// Three real deaths, each logged twice across the two files.
	if n := count(t, db, `SELECT COUNT(*) FROM deaths`); n != 3 {
		t.Errorf("deaths = %d, want 3", n)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM skill_levels`); n == 0 {
		t.Error("no skill levels were recorded")
	}
}

func TestSync_IsIdempotent(t *testing.T) {
	ctx := context.Background()
	src := realFixtures(t)
	db, syncer, _ := testEnv(t, src)

	if err := syncer.Sync(ctx); err != nil {
		t.Fatalf("first Sync: %v", err)
	}
	before := map[string]int{
		"events":        count(t, db, `SELECT COUNT(*) FROM events`),
		"deaths":        count(t, db, `SELECT COUNT(*) FROM deaths`),
		"sessions":      count(t, db, `SELECT COUNT(*) FROM sessions`),
		"notifications": count(t, db, `SELECT COUNT(*) FROM notifications`),
	}

	// Re-running against unchanged files must be a complete no-op. This is
	// the single most important property of the ingest pipeline: without it,
	// every sync re-announces every historical death.
	if err := syncer.Sync(ctx); err != nil {
		t.Fatalf("second Sync: %v", err)
	}
	for table, want := range before {
		got := count(t, db, `SELECT COUNT(*) FROM `+table)
		if got != want {
			t.Errorf("%s: %d -> %d after re-sync, want unchanged", table, want, got)
		}
	}

	var offsets, sizes int64
	if err := db.QueryRow(
		`SELECT COALESCE(SUM(byte_offset),0), COALESCE(SUM(size),0) FROM ingest_files`,
	).Scan(&offsets, &sizes); err != nil {
		t.Fatalf("checkpoints: %v", err)
	}
	if offsets != sizes {
		t.Errorf("checkpoint offsets %d != file sizes %d", offsets, sizes)
	}
}

func TestSync_MergesDuplicateDeathRecords(t *testing.T) {
	ctx := context.Background()
	db, syncer, _ := testEnv(t, realFixtures(t))

	if err := syncer.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	// Choopatroopa's 21:26:57 (user.txt) and 21:27:00 (PerkLog.txt) records
	// are the same death three seconds apart. One obituary, carrying the pvp
	// flag from one file and hours survived from the other.
	rows, err := db.Query(`
		SELECT died_at, is_pvp, hours_alive, x FROM deaths
		WHERE player_id = 'choopatroopa' ORDER BY died_at`)
	if err != nil {
		t.Fatalf("query deaths: %v", err)
	}
	defer rows.Close()

	n := 0
	for rows.Next() {
		var diedAt int64
		var isPvP int
		var hours, x sql.NullFloat64
		if err := rows.Scan(&diedAt, &isPvP, &hours, &x); err != nil {
			t.Fatalf("scan: %v", err)
		}
		n++
		if !hours.Valid {
			t.Errorf("death at %d has no hours_alive — the PerkLog record didn't merge in", diedAt)
		}
		if !x.Valid {
			t.Errorf("death at %d has no coordinates", diedAt)
		}
	}
	if n != 2 {
		t.Errorf("choopatroopa has %d deaths, want 2", n)
	}

	// Ingest records deaths; it does not announce them. Announcement is the
	// obituary-generate job's job, for two reasons worth not undoing:
	//
	//   - Alerting here means alerting from whichever of the two log files
	//     arrived first, which is half a record.
	//   - Generating an obituary is a network call, and nothing on this
	//     goroutine may do I/O.
	//
	// So a sync must leave the outbox untouched.
	if got := count(t, db,
		`SELECT COUNT(*) FROM notifications WHERE kind IN (?, ?)`,
		notify.KindPlayerDeath, notify.KindPlayerObituary); got != 0 {
		t.Errorf("%d death alerts queued by ingest, want 0", got)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM deaths`); got != 3 {
		t.Errorf("%d deaths recorded, want 3 (the queue the obituary job reads)", got)
	}
}

func TestSync_MergesObservedZombieKillsWithoutChangingOtherDeaths(t *testing.T) {
	ctx := context.Background()
	source := realFixtures(t)
	db, syncer, _ := testEnv(t, source)
	if err := syncer.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	source.files["2026-07-31_02-52_necrolog.txt"] = "[31-07-26 21:26:58.000] v1|player_death|choopatroopa|0.\n"
	for range 2 {
		if err := syncer.Sync(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if got := count(t, db, "SELECT COUNT(*) FROM deaths"); got != 3 {
		t.Fatalf("death count after probe ingest = %d, want 3", got)
	}
	if got := count(t, db, "SELECT COUNT(*) FROM deaths WHERE zombie_kills=0 AND player_id='choopatroopa' AND hours_alive IS NOT NULL"); got != 1 {
		t.Fatalf("enriched deaths = %d, want 1", got)
	}
	if got := count(t, db, "SELECT COUNT(*) FROM deaths WHERE zombie_kills IS NULL"); got != 2 {
		t.Fatalf("deaths without a count = %d, want 2", got)
	}
	if got := count(t, db, "SELECT COUNT(*) FROM notifications WHERE kind IN (?, ?)", notify.KindPlayerDeath, notify.KindPlayerObituary); got != 0 {
		t.Fatalf("death notifications from ingest = %d, want 0", got)
	}
}

func TestSync_SessionDurationsAreNeverNegative(t *testing.T) {
	ctx := context.Background()
	db, syncer, _ := testEnv(t, realFixtures(t))

	// A session already open from "now" — the state the RCON poller leaves
	// behind for a player who is currently online. Log lines from yesterday
	// must not close it, or the duration goes negative.
	future := time.Now().Add(time.Hour).UnixMilli()
	if _, err := db.Exec(
		`INSERT INTO players (id, display_name, first_seen_at, last_seen_at) VALUES ('choopatroopa','Choopatroopa',?,?)`,
		future, future); err != nil {
		t.Fatalf("seed player: %v", err)
	}
	if _, err := db.Exec(
		`INSERT INTO sessions (player_id, started_at) VALUES ('choopatroopa', ?)`, future); err != nil {
		t.Fatalf("seed session: %v", err)
	}

	if err := syncer.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	if n := count(t, db, `SELECT COUNT(*) FROM sessions WHERE duration_ms < 0`); n != 0 {
		t.Errorf("%d sessions have a negative duration", n)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM players WHERE total_playtime_ms < 0`); n != 0 {
		t.Errorf("%d players have negative total playtime", n)
	}
}

func TestSync_ResumesFromCheckpoint(t *testing.T) {
	ctx := context.Background()
	full := loadFixture(t, "user.txt")
	lines := strings.SplitAfter(full, "\n")
	half := strings.Join(lines[:len(lines)/2], "")

	src := &fakeSource{files: map[string]string{"2026-07-31_02-52_user.txt": half}}
	db, syncer, _ := testEnv(t, src)

	if err := syncer.Sync(ctx); err != nil {
		t.Fatalf("first Sync: %v", err)
	}
	firstPass := count(t, db, `SELECT COUNT(*) FROM events`)

	// The server appends the rest of the file.
	src.files["2026-07-31_02-52_user.txt"] = full
	if err := syncer.Sync(ctx); err != nil {
		t.Fatalf("second Sync: %v", err)
	}

	secondPass := count(t, db, `SELECT COUNT(*) FROM events`)
	if secondPass <= firstPass {
		t.Errorf("appended lines were not ingested: %d -> %d", firstPass, secondPass)
	}
	// Re-reading the head would produce duplicates; the unique key prevents
	// them, but the checkpoint should mean we never re-read at all.
	if n := count(t, db,
		`SELECT COUNT(*) FROM (SELECT source_ref FROM events GROUP BY source_ref HAVING COUNT(*) > 1)`); n != 0 {
		t.Errorf("%d duplicated source_refs", n)
	}
}

func TestSync_DoesNotConsumePartialTrailingLine(t *testing.T) {
	ctx := context.Background()
	// A line still being written: no trailing newline.
	partial := `[31-07-26 03:08:56.759] 76561198010785339 "dmetrikx" fully connected (10770,10271,0).`

	src := &fakeSource{files: map[string]string{"2026-07-31_02-52_user.txt": partial}}
	db, syncer, _ := testEnv(t, src)

	if err := syncer.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	if n := count(t, db, `SELECT COUNT(*) FROM events`); n != 0 {
		t.Errorf("consumed %d events from an incomplete line", n)
	}
	// The checkpoint must not have advanced past bytes we never saw whole.
	if n := count(t, db, `SELECT COALESCE(SUM(byte_offset),0) FROM ingest_files`); n != 0 {
		t.Errorf("checkpoint advanced to %d over an incomplete line", n)
	}

	// Once the newline lands, the line is ingested.
	src.files["2026-07-31_02-52_user.txt"] = partial + "\n"
	if err := syncer.Sync(ctx); err != nil {
		t.Fatalf("second Sync: %v", err)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM events`); n != 1 {
		t.Errorf("events = %d after the line completed, want 1", n)
	}
}

func TestSync_IgnoresUnconsumedFamilies(t *testing.T) {
	ctx := context.Background()
	src := &fakeSource{files: map[string]string{
		"2026-07-31_02-52_DebugLog-server.txt": "noise\nmore noise\n",
		"2026-07-31_02-52_cmd.txt":             "noise\n",
		"2026-07-31_02-52_chat.txt":            "noise\n",
	}}
	db, syncer, _ := testEnv(t, src)

	if err := syncer.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM ingest_files`); n != 0 {
		t.Errorf("checkpointed %d unconsumed files — DebugLog alone is 512KB", n)
	}
	if src.reads != 0 {
		t.Errorf("downloaded %d unconsumed files", src.reads)
	}
}

func TestSync_SkillEventsOnlyOnIncrease(t *testing.T) {
	ctx := context.Background()
	db, syncer, _ := testEnv(t, realFixtures(t))

	if err := syncer.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	// A new player's 35 zeroed perks must not each register as a level-up.
	if n := count(t, db, `SELECT COUNT(*) FROM skill_events WHERE level = 0`); n != 0 {
		t.Errorf("%d skill events recorded at level 0", n)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM skill_events`); n == 0 {
		t.Error("no skill events recorded at all")
	}
}

func TestExcludedPlayerSkippedByLiveLogsArchiveAndRCON(t *testing.T) {
	ctx := context.Background()
	const admin = `[16-12-26 01:38:01.000] [76561198010785339][Admin][10,20,0][Level Changed][Woodwork][2][Hours Survived: 41].` + "\n"
	const survivor = `[16-12-26 01:39:01.000] [76561198010785340][Survivor][10,20,0][Level Changed][Woodwork][3][Hours Survived: 41].` + "\n"
	const filename = "2026-12-16_01-37_PerkLog.txt"
	db, syncer, outbox := testEnv(t, &fakeSource{files: map[string]string{filename: admin + survivor}})
	syncer.store = NewStore(db, outbox, "admin")
	if err := syncer.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	archiveFixture(t, root, "archive/startup/"+filename, admin+survivor)
	if err := NewArchiveImporter(root, time.UTC, syncer.store).Run(ctx); err != nil {
		t.Fatal(err)
	}
	poller := NewRCONPoller(nil, syncer.store, 3, syncer.logger)
	if _, err := poller.apply(ctx, time.Now(), []rcon.Player{{Name: "ADMIN"}, {Name: "Survivor"}}, 0, nil); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]int{
		"SELECT COUNT(*) FROM events WHERE actor='admin'":  0,
		"SELECT COUNT(*) FROM players WHERE id='admin'":    0,
		"SELECT COUNT(*) FROM players WHERE id='survivor'": 2,
		"SELECT player_count FROM server_pings":            1,
	} {
		if got := count(t, db, query); got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}
}
