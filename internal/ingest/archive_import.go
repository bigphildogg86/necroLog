package ingest

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Dmetrikx/necrolog/internal/ingest/logs"
	"github.com/Dmetrikx/necrolog/internal/repository"
	sqlitedb "github.com/Dmetrikx/necrolog/internal/repository/sqlite"
)

// ArchiveImporter backfills a read-only tree rooted at <world>/<startup>.
type ArchiveImporter struct {
	dir   string
	loc   *time.Location
	store *Store
}

func NewArchiveImporter(dir string, loc *time.Location, store *Store) *ArchiveImporter {
	if loc == nil {
		loc = time.UTC
	}
	return &ArchiveImporter{dir: dir, loc: loc, store: store}
}

func (a *ArchiveImporter) Run(ctx context.Context) error {
	run, err := a.store.startRun(ctx, SourceArchiveImport, "archive")
	if err != nil {
		return err
	}
	total, err := a.run(ctx)
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return errors.Join(err, a.store.finishRun(finishCtx, run, total, err))
}

func (a *ArchiveImporter) run(ctx context.Context) (int, error) {
	root, err := os.OpenRoot(a.dir)
	if err != nil {
		return 0, fmt.Errorf("open archive root: %w", err)
	}
	defer root.Close()
	worlds, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return 0, err
	}

	total := 0
	var firstErr error
	for _, entry := range worlds {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		n, err := a.importWorld(ctx, root, entry)
		if err != nil && firstErr == nil {
			firstErr = fmt.Errorf("%s: %w", entry.Name(), err)
		}
		total += n
	}
	return total, firstErr
}

func (a *ArchiveImporter) importWorld(ctx context.Context, archive *os.Root, entry fs.DirEntry) (int, error) {
	id := entry.Name()
	if !repository.ValidWorldID(id) {
		return 0, fmt.Errorf("invalid world folder name")
	}
	expected, err := entry.Info()
	if err != nil {
		return 0, err
	}
	root, err := archive.OpenRoot(id)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	actual, err := root.Stat(".")
	if err != nil {
		return 0, err
	}
	if !os.SameFile(expected, actual) {
		return 0, fmt.Errorf("world folder changed during scan")
	}
	candidates, err := archiveFiles(ctx, root)
	if err != nil || len(candidates) == 0 {
		return 0, err
	}
	if err := a.store.q.EnsureArchiveWorld(ctx, sqlitedb.EnsureArchiveWorldParams{
		WorldID: id, CreatedAt: time.Now().UnixMilli(),
	}); err != nil {
		return 0, err
	}

	total := 0
	var firstErr error
	for _, name := range candidates {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, err := a.importFile(ctx, root, id, name)
		if err != nil && firstErr == nil {
			firstErr = fmt.Errorf("%s: %w", name, err)
		}
		total += n
	}
	return total, firstErr
}

func archiveFiles(ctx context.Context, root *os.Root) ([]string, error) {
	var names []string
	err := fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		depth := strings.Count(name, "/")
		if entry.IsDir() {
			// Some startup snapshots also hold the game's rotated Logs folders.
			if depth >= 2 || (depth == 1 && !strings.HasPrefix(entry.Name(), "logs_")) ||
				(name != "." && strings.HasPrefix(entry.Name(), ".")) {
				return fs.SkipDir
			}
			return nil
		}
		if depth >= 1 && entry.Type().IsRegular() {
			if family, _ := logs.FamilyForFile(entry.Name()); family == logs.FamilyUser || family == logs.FamilyPerk {
				names = append(names, name)
			}
		}
		return nil
	})
	slices.SortFunc(names, func(a, b string) int {
		if order := strings.Compare(path.Base(a), path.Base(b)); order != 0 {
			return order
		}
		return strings.Compare(a, b)
	})
	return names, err
}

const archiveBatchBytes = 256 * 1024

func (a *ArchiveImporter) importFile(ctx context.Context, root *os.Root, world, name string) (int, error) {
	expected, err := root.Lstat(name)
	if err != nil {
		return 0, err
	}
	if !expected.Mode().IsRegular() {
		return 0, fmt.Errorf("archive entry is not a regular file")
	}
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() || !os.SameFile(expected, info) {
		return 0, fmt.Errorf("archive file changed while opening")
	}
	checkpoint, err := a.store.q.GetArchiveImportFile(ctx, sqlitedb.GetArchiveImportFileParams{WorldID: world, RelativePath: name})
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}

	// Check everything already committed before applying any appended lines.
	// Read through the size captured at open so a writer cannot extend this run.
	reader := bufio.NewReaderSize(io.NewSectionReader(f, 0, info.Size()), archiveBatchBytes)
	digest := sha256.New()
	if checkpoint.ByteOffset > 0 {
		for remaining := checkpoint.ByteOffset; remaining > 0; remaining -= archiveBatchBytes {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			if _, err := io.CopyN(digest, reader, min(remaining, archiveBatchBytes)); err != nil {
				return 0, fmt.Errorf("archive file was truncated since import: %w", err)
			}
		}
		if hex.EncodeToString(digest.Sum(nil)) != checkpoint.PrefixSha256 {
			return 0, fmt.Errorf("previously imported archive bytes changed")
		}
	}

	base := path.Base(name)
	family, _ := logs.FamilyForFile(base)
	projection := logProjection{archiveWorld: sql.NullString{String: world, Valid: true}}
	offset, total := checkpoint.ByteOffset, 0
	var batch bytes.Buffer
	flush := func() error {
		if batch.Len() == 0 {
			return nil
		}
		digest.Write(batch.Bytes())
		update := sqlitedb.UpsertArchiveImportFileParams{
			WorldID: world, RelativePath: name, ByteOffset: offset + int64(batch.Len()),
			PrefixSha256: hex.EncodeToString(digest.Sum(nil)), ObservedSize: info.Size(),
			ObservedMtime: info.ModTime().UnixMilli(), ImportedAt: time.Now().UnixMilli(),
		}
		n, err := a.store.applyLogLines(ctx, projection, a.loc, family, base, offset, batch.Bytes(),
			func(q *sqlitedb.Queries) error { return q.UpsertArchiveImportFile(ctx, update) })
		if err != nil {
			return err
		}
		total += n
		offset = update.ByteOffset
		batch.Reset()
		return nil
	}
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		line, err := reader.ReadSlice('\n')
		if errors.Is(err, io.EOF) {
			// Leave an incomplete tail for a later snapshot or append.
			err = flush()
			return total, err
		}
		if err != nil {
			return total, fmt.Errorf("read archive line: %w", err)
		}
		batch.Write(line)
		if batch.Len() >= archiveBatchBytes {
			if err := flush(); err != nil {
				return total, err
			}
		}
	}
}
