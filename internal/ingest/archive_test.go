package ingest

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/Dmetrikx/necrolog/internal/notify"
	"github.com/Dmetrikx/necrolog/internal/repository"
	sqlitedb "github.com/Dmetrikx/necrolog/internal/repository/sqlite"
)

func testArchiver(t *testing.T, src *fakeSource, exclude []string) (*Archiver, string) {
	t.Helper()
	db, err := repository.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := repository.Migrate(db, nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	dest := filepath.Join(t.TempDir(), "archive")
	store := NewStore(db, notify.NewOutbox(db, nil))
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return NewArchiver(src, "logs", dest, exclude, store, logger), dest
}

func readArchived(t *testing.T, dest, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dest, name))
	if err != nil {
		t.Fatalf("read archived %s: %v", name, err)
	}
	return string(b)
}

// The archive must mirror bytes exactly, and a second run must transfer only
// what was appended since the first — the whole point of resuming from the
// local file's size rather than re-downloading.
func TestArchiveAppendsIncrementally(t *testing.T) {
	src := &fakeSource{files: map[string]string{
		"2026-07-31_02-52_user.txt": "line one\nline two\n",
	}}
	a, dest := testArchiver(t, src, nil)

	if err := a.Archive(context.Background()); err != nil {
		t.Fatalf("first archive: %v", err)
	}
	if got := readArchived(t, dest, "2026-07-31_02-52_user.txt"); got != "line one\nline two\n" {
		t.Fatalf("first copy = %q", got)
	}

	readsAfterFirst := src.reads
	src.files["2026-07-31_02-52_user.txt"] += "line three\n"

	if err := a.Archive(context.Background()); err != nil {
		t.Fatalf("second archive: %v", err)
	}
	want := "line one\nline two\nline three\n"
	if got := readArchived(t, dest, "2026-07-31_02-52_user.txt"); got != want {
		t.Fatalf("after append = %q, want %q", got, want)
	}
	if src.reads != readsAfterFirst+1 {
		t.Fatalf("expected exactly one more read, got %d then %d", readsAfterFirst, src.reads)
	}
}

// An unchanged file must not be re-transferred. Whole-file copies over SFTP are
// the expensive part of this job.
func TestArchiveSkipsUnchangedFiles(t *testing.T) {
	src := &fakeSource{files: map[string]string{"2026-07-31_02-52_user.txt": "unchanged\n"}}
	a, _ := testArchiver(t, src, nil)

	if err := a.Archive(context.Background()); err != nil {
		t.Fatalf("first archive: %v", err)
	}
	before := src.reads
	if err := a.Archive(context.Background()); err != nil {
		t.Fatalf("second archive: %v", err)
	}
	if src.reads != before {
		t.Fatalf("re-read an unchanged file: %d reads, want %d", src.reads, before)
	}
}

// Archiving families no parser consumes is the reason this job exists: it is
// what lets a parser written later be applied to logs written today.
func TestArchiveCoversUnparsedFamilies(t *testing.T) {
	src := &fakeSource{files: map[string]string{
		"2026-07-31_02-52_user.txt":        "a\n",
		"2026-07-31_02-52_connections.txt": "b\n",
		"2026-07-31_02-52_chat.txt":        "c\n",
		"2026-07-31_02-52_pvp.txt":         "d\n",
	}}
	a, dest := testArchiver(t, src, nil)

	if err := a.Archive(context.Background()); err != nil {
		t.Fatalf("archive: %v", err)
	}
	for name := range src.files {
		if _, err := os.Stat(filepath.Join(dest, name)); err != nil {
			t.Errorf("%s was not archived: %v", name, err)
		}
	}
}

func TestArchiveHonoursExclude(t *testing.T) {
	src := &fakeSource{files: map[string]string{
		"2026-07-31_02-52_user.txt":            "keep\n",
		"2026-07-31_02-52_DebugLog-server.txt": "skip\n",
	}}
	a, dest := testArchiver(t, src, []string{"DebugLog-server"})

	if err := a.Archive(context.Background()); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "2026-07-31_02-52_user.txt")); err != nil {
		t.Errorf("excluded the wrong file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "2026-07-31_02-52_DebugLog-server.txt")); !os.IsNotExist(err) {
		t.Errorf("DebugLog was archived despite the exclusion, err = %v", err)
	}
}

// If the host replaces a file in place with a shorter one, appending would
// splice two different files together. The copy must restart instead.
func TestArchiveRestartsWhenRemoteShrinks(t *testing.T) {
	src := &fakeSource{files: map[string]string{"2026-07-31_02-52_user.txt": "the original longer content\n"}}
	a, dest := testArchiver(t, src, nil)

	if err := a.Archive(context.Background()); err != nil {
		t.Fatalf("first archive: %v", err)
	}
	src.files["2026-07-31_02-52_user.txt"] = "replaced\n"

	if err := a.Archive(context.Background()); err != nil {
		t.Fatalf("second archive: %v", err)
	}
	if got := readArchived(t, dest, "2026-07-31_02-52_user.txt"); got != "replaced\n" {
		t.Fatalf("after shrink = %q, want %q", got, "replaced\n")
	}
}

// Remote filenames are attacker-controllable in principle: the game host, not
// necroLog, chooses them. They must never escape the archive directory.
func TestArchiveRejectsUnsafeFilenames(t *testing.T) {
	for _, name := range []string{"..", ".", "../escaped.txt", "nested/file.txt", ""} {
		if safeFilename(name) {
			t.Errorf("safeFilename(%q) = true, want false", name)
		}
	}
	if !safeFilename("2026-07-31_02-52_user.txt") {
		t.Error("rejected a legitimate log filename")
	}

	// A rejected name must not stop the rest of the directory being archived.
	src := &fakeSource{files: map[string]string{
		"../escaped.txt":            "nope\n",
		"2026-07-31_02-52_user.txt": "yes\n",
	}}
	a, dest := testArchiver(t, src, nil)

	if err := a.Archive(context.Background()); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "2026-07-31_02-52_user.txt")); err != nil {
		t.Errorf("good file was not archived: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dest), "escaped.txt")); !os.IsNotExist(err) {
		t.Errorf("wrote outside the archive directory, err = %v", err)
	}
}

// A silently failing archive is the worst outcome — it looks fine until the
// day the history is needed — so every run reports into ingest_runs.
func TestArchiveRecordsRun(t *testing.T) {
	src := &fakeSource{files: map[string]string{"2026-07-31_02-52_user.txt": "a\n"}}
	a, _ := testArchiver(t, src, nil)

	if err := a.Archive(context.Background()); err != nil {
		t.Fatalf("archive: %v", err)
	}

	runs, err := a.store.q.ListIngestRunsBySource(context.Background(),
		sqlitedb.ListIngestRunsBySourceParams{Source: SourceArchive, Limit: 10})
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("got %d archive runs, want 1", len(runs))
	}
	if runs[0].Status != "ok" {
		t.Errorf("status = %q, want ok", runs[0].Status)
	}
	if runs[0].EventsIngested != 1 {
		t.Errorf("files updated = %d, want 1", runs[0].EventsIngested)
	}
}
