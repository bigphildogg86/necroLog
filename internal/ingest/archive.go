package ingest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Dmetrikx/necrolog/internal/ingest/files"
)

// Archiver mirrors whole log files from the game server into local storage.
//
// It exists because Project Zomboid's log directory holds exactly one file set
// — the one written since the last server restart — and the host keeps no
// rotated copies. Verified on 2026-08-01: server-data/Logs contained a single
// set, no archives, no zips. When the server restarts, everything the previous
// set held that necroLog had not already parsed is gone for good.
//
// That "had not already parsed" is the point. Ingest only extracts the facts
// today's parsers understand, from the two families they cover. The archive
// keeps the raw bytes of every family, so a parser written next month can be
// run against last month's logs — the same reason the events table is
// append-only, applied one layer earlier.
//
// This does not recover history from before it was first enabled. Nothing can;
// that data is already gone. It stops the loss from continuing.
type Archiver struct {
	source  files.Source
	dir     string
	destDir string
	exclude []string
	store   *Store
	logger  *slog.Logger
}

func NewArchiver(
	source files.Source, dir, destDir string, exclude []string, store *Store, logger *slog.Logger,
) *Archiver {
	return &Archiver{
		source: source, dir: dir, destDir: destDir,
		exclude: exclude, store: store, logger: logger,
	}
}

// Archive copies any bytes that have appeared since the last run.
func (a *Archiver) Archive(ctx context.Context) error {
	runID, err := a.store.startRun(ctx, SourceArchive, "schedule")
	if err != nil {
		return err
	}

	updated, err := a.archive(ctx)
	if finErr := a.store.finishRun(ctx, runID, updated, err); finErr != nil {
		a.logger.Error("failed to record archive run", "err", finErr)
	}
	return err
}

func (a *Archiver) archive(ctx context.Context) (int, error) {
	if err := os.MkdirAll(a.destDir, 0o755); err != nil {
		return 0, fmt.Errorf("create archive dir: %w", err)
	}

	entries, err := a.source.List(ctx, a.dir)
	if err != nil {
		return 0, fmt.Errorf("list %s: %w", a.dir, err)
	}

	updated := 0
	for _, entry := range entries {
		if a.skip(entry.Name) {
			continue
		}

		n, err := a.archiveFile(ctx, entry)
		if err != nil {
			// One unreadable file must not cost us the others, exactly as in
			// log-sync: a locked DebugLog should not also lose today's deaths.
			a.logger.Error("archive failed", "file", entry.Name, "err", err)
			continue
		}
		if n > 0 {
			updated++
			a.logger.Debug("archived", "file", entry.Name, "bytes", n)
		}
	}
	return updated, nil
}

// skip reports whether a filename matches the exclusion list.
func (a *Archiver) skip(name string) bool {
	for _, pattern := range a.exclude {
		if strings.Contains(name, pattern) {
			return true
		}
	}
	return false
}

// archiveFile appends whatever is new to the local copy and returns how many
// bytes were written.
//
// The local file's own size is the checkpoint. There is deliberately no
// database table here: the bytes on disk and the offset to resume from cannot
// disagree if they are the same number, so a crash mid-copy needs no
// reconciliation — the next run simply resumes from wherever the file ends.
func (a *Archiver) archiveFile(ctx context.Context, entry files.FileInfo) (int64, error) {
	// The remote server chooses these names, so treat them as untrusted input:
	// joining one containing ".." or a separator would write outside destDir.
	// Note that filepath.Base("..") is "..", so a base check alone is not
	// enough.
	if !safeFilename(entry.Name) {
		return 0, fmt.Errorf("refusing unsafe remote filename %q", entry.Name)
	}
	local := filepath.Join(a.destDir, entry.Name)

	var offset int64
	switch info, err := os.Stat(local); {
	case err == nil:
		offset = info.Size()
	case !errors.Is(err, os.ErrNotExist):
		return 0, fmt.Errorf("stat %s: %w", local, err)
	}

	switch {
	case offset == entry.Size:
		return 0, nil // nothing new
	case offset > entry.Size:
		// The host truncated or replaced the file under a name we already hold.
		// Our copy is now of a different file; start it over rather than
		// appending one file's bytes onto another's.
		a.logger.Warn("remote log shrank, re-archiving from scratch",
			"file", entry.Name, "had", offset, "remote", entry.Size)
		if err := os.Truncate(local, 0); err != nil {
			return 0, fmt.Errorf("truncate %s: %w", local, err)
		}
		offset = 0
	}

	f, err := os.OpenFile(local, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return 0, fmt.Errorf("open %s: %w", local, err)
	}
	defer f.Close() //nolint:errcheck // an append-only mirror; Sync below is what matters

	// Nothing here stops at a line boundary the way log-sync does. This is a
	// byte mirror, not a parse: a half-written trailing line is still the
	// file's real bytes, and the next run resumes at exactly the offset it
	// stopped at, so the halves rejoin.
	n, err := a.source.ReadRange(ctx, path.Join(a.dir, entry.Name), offset, f)
	if err != nil {
		// Includes files.ErrFileShrank, when the file was replaced between the
		// List above and this read. No bytes are written in that case, and the
		// next run's size comparison restarts the copy.
		return n, err
	}
	if err := f.Sync(); err != nil {
		return n, fmt.Errorf("sync %s: %w", local, err)
	}
	return n, nil
}

// safeFilename reports whether a remote-supplied name can be joined onto the
// archive directory without escaping it.
func safeFilename(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.ContainsRune(name, '/') || strings.ContainsRune(name, filepath.Separator) {
		return false
	}
	return name == filepath.Base(name)
}
