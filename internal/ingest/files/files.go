// Package files provides read-only access to the game server's log directory
// through a local directory, FTP, explicit FTPS, or SFTP.
//
// SAFETY INVARIANT: the Source interface must never grow a write method.
// necroLog only ever lists, stats, and reads; it must be structurally
// impossible for this package to modify or delete anything on a live game
// server. If a future feature seems to need a write, it belongs behind an
// explicit, separately-reviewed interface — not here.
//
// Network implementations dial a fresh connection per call. Game-host control
// panels aggressively close idle control connections, and a pooled client
// that looks alive but isn't produces confusing mid-transfer failures.
package files

import (
	"context"
	"io"
	"time"
)

// FileInfo describes a file at a point in time.
type FileInfo struct {
	Name    string
	Size    int64
	ModTime time.Time
}

// Source is a read-only view of a log directory.
//
// ReadRange is what makes tailing cheap: log files only grow, so once a file
// has been read to offset N, the next sync transfers just the bytes past N
// rather than re-downloading a file that may be tens of megabytes.
type Source interface {
	// List returns the files directly inside dir. Directories are omitted.
	List(ctx context.Context, dir string) ([]FileInfo, error)

	// Stat describes a single file.
	Stat(ctx context.Context, path string) (FileInfo, error)

	// ReadRange streams the bytes of path starting at offset into w and
	// returns how many were written. An offset at EOF writes nothing.
	// A known past-EOF offset may return ErrFileShrank.
	ReadRange(ctx context.Context, path string, offset int64, w io.Writer) (int64, error)
}

// dialTimeout bounds the initial connection. Game panels are often slow but
// not this slow; past this something is wrong and a fast failure is better
// than a hung sync.
const dialTimeout = 20 * time.Second
