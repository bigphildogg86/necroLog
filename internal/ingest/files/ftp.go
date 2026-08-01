package files

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"path"
	"strconv"

	"github.com/jlaffaye/ftp"
)

// ErrFileShrank means a remote file is smaller than our stored read offset —
// the host rotated or truncated it in place. The caller should reset that
// file's checkpoint rather than seeking past EOF forever.
var ErrFileShrank = errors.New("remote file is smaller than the stored offset")

// FTPSource implements Source over plain FTP or explicit FTPS.
type FTPSource struct {
	addr       string
	host       string
	user       string
	pass       string
	useTLS     bool
	skipVerify bool
}

func NewFTPSource(host string, port int, user, pass string, useTLS, skipVerify bool) *FTPSource {
	return &FTPSource{
		addr:       net.JoinHostPort(host, strconv.Itoa(port)),
		host:       host,
		user:       user,
		pass:       pass,
		useTLS:     useTLS,
		skipVerify: skipVerify,
	}
}

func (s *FTPSource) connect(ctx context.Context) (*ftp.ServerConn, error) {
	if s.user == "" {
		return nil, fmt.Errorf("FTP_USER is empty — check that the env vars reach the server process")
	}

	opts := []ftp.DialOption{
		ftp.DialWithContext(ctx),
		ftp.DialWithTimeout(dialTimeout),
	}
	if s.useTLS {
		opts = append(opts, ftp.DialWithExplicitTLS(&tls.Config{
			ServerName:         s.host,
			InsecureSkipVerify: s.skipVerify, //nolint:gosec // opt-in for self-signed panel certs
		}))
	}

	c, err := ftp.Dial(s.addr, opts...)
	if err != nil {
		return nil, fmt.Errorf("ftp dial %s: %w", s.addr, err)
	}
	if err := c.Login(s.user, s.pass); err != nil {
		_ = c.Quit()
		return nil, fmt.Errorf("ftp login as %s: %w", s.user, err)
	}
	return c, nil
}

func (s *FTPSource) List(ctx context.Context, dir string) ([]FileInfo, error) {
	c, err := s.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer c.Quit() //nolint:errcheck

	entries, err := c.List(dir)
	if err != nil {
		return nil, fmt.Errorf("ftp list %s: %w", dir, err)
	}

	out := make([]FileInfo, 0, len(entries))
	for _, e := range entries {
		if e.Type != ftp.EntryTypeFile {
			continue
		}
		out = append(out, FileInfo{
			Name:    e.Name,
			Size:    int64(e.Size),
			ModTime: e.Time,
		})
	}
	return out, nil
}

func (s *FTPSource) Stat(ctx context.Context, p string) (FileInfo, error) {
	c, err := s.connect(ctx)
	if err != nil {
		return FileInfo{}, err
	}
	defer c.Quit() //nolint:errcheck

	size, err := c.FileSize(p)
	if err != nil {
		return FileInfo{}, fmt.Errorf("ftp size %s: %w", p, err)
	}
	// GetTime is unsupported by some panels; a zero ModTime is tolerable
	// because size is what drives the tailing decision.
	modTime, _ := c.GetTime(p)

	return FileInfo{Name: path.Base(p), Size: size, ModTime: modTime}, nil
}

func (s *FTPSource) ReadRange(ctx context.Context, p string, offset int64, w io.Writer) (int64, error) {
	c, err := s.connect(ctx)
	if err != nil {
		return 0, err
	}
	defer c.Quit() //nolint:errcheck

	if offset > 0 {
		size, err := c.FileSize(p)
		if err != nil {
			return 0, fmt.Errorf("ftp size %s: %w", p, err)
		}
		if offset > size {
			return 0, fmt.Errorf("%w: %s is %d bytes but checkpoint is %d",
				ErrFileShrank, p, size, offset)
		}
		if offset == size {
			return 0, nil
		}
	}

	// RetrFrom issues REST before RETR, so the server sends only the tail.
	r, err := c.RetrFrom(p, uint64(offset))
	if err != nil {
		return 0, fmt.Errorf("ftp retr %s from %d: %w", p, offset, err)
	}
	defer r.Close() //nolint:errcheck

	n, err := io.Copy(w, r)
	if err != nil {
		return n, fmt.Errorf("ftp read %s: %w", p, err)
	}
	return n, nil
}
