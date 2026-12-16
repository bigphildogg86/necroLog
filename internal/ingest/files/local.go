package files

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"syscall"
)

// LocalSource reads regular files directly inside a configured log directory.
type LocalSource struct {
	dir string
}

func NewLocalSource(dir string) *LocalSource {
	return &LocalSource{dir: dir}
}

func (s *LocalSource) List(ctx context.Context, dir string) ([]FileInfo, error) {
	if dir != "." {
		return nil, fmt.Errorf("local log source only lists its root: %q", dir)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	out := make([]FileInfo, 0, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !localLogName(entry.Name()) || !entry.Type().IsRegular() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			if os.IsNotExist(err) {
				continue // The game rotated the file during the listing.
			}
			return nil, err
		}
		if info.Mode().IsRegular() {
			out = append(out, localFileInfo(info))
		}
	}
	return out, nil
}

func (s *LocalSource) Stat(ctx context.Context, name string) (FileInfo, error) {
	root, info, err := s.regularFile(ctx, name)
	if err != nil {
		return FileInfo{}, err
	}
	defer root.Close()
	return localFileInfo(info), nil
}

func (s *LocalSource) ReadRange(ctx context.Context, name string, offset int64, w io.Writer) (int64, error) {
	if offset < 0 {
		return 0, fmt.Errorf("negative log offset: %d", offset)
	}
	root, listed, err := s.regularFile(ctx, name)
	if err != nil {
		return 0, err
	}
	defer root.Close()

	// A host process can replace an entry after Lstat. On Unix a blocking
	// open of a FIFO would hang before the regular-file check below.
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() || !os.SameFile(listed, info) {
		return 0, fmt.Errorf("local log changed while opening: %q", name)
	}
	if offset > info.Size() {
		return 0, fmt.Errorf("%w: %q", ErrFileShrank, name)
	}
	return io.Copy(w, &logReader{ctx: ctx, reader: io.NewSectionReader(file, offset, info.Size()-offset)})
}

func (s *LocalSource) regularFile(ctx context.Context, name string) (*os.Root, fs.FileInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !localLogName(name) {
		return nil, nil, fmt.Errorf("invalid local log filename: %q", name)
	}
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return nil, nil, err
	}
	info, err := root.Lstat(name)
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("local log is not a regular file: %q", name)
	}
	if err != nil {
		root.Close()
		return nil, nil, err
	}
	return root, info, nil
}

func localLogName(name string) bool {
	return fs.ValidPath(name) && name != "." && !strings.ContainsAny(name, `/\:`)
}

func localFileInfo(info fs.FileInfo) FileInfo {
	return FileInfo{Name: info.Name(), Size: info.Size(), ModTime: info.ModTime()}
}

type logReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *logReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
