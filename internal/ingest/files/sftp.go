package files

import (
	"context"
	"fmt"
	"io"
	"net"
	"path"
	"strconv"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// SFTPSource implements Source over SSH. Read-only by construction: only
// ReadDir, Stat, and Open are ever issued.
type SFTPSource struct {
	addr string
	user string
	pass string
}

func NewSFTPSource(host string, port int, user, pass string) *SFTPSource {
	return &SFTPSource{
		addr: net.JoinHostPort(host, strconv.Itoa(port)),
		user: user,
		pass: pass,
	}
}

// conn bundles the two closers a single SFTP session needs.
type conn struct {
	ssh  *ssh.Client
	sftp *sftp.Client
}

func (c *conn) Close() {
	_ = c.sftp.Close()
	_ = c.ssh.Close()
}

func (s *SFTPSource) connect(ctx context.Context) (*conn, error) {
	if s.user == "" {
		return nil, fmt.Errorf("FTP_USER is empty — check that the env vars reach the server process")
	}

	// Some sshd configs disable "password" auth in favour of
	// keyboard-interactive. Offering both means one config change on the
	// host doesn't silently break ingest; the interactive handler just
	// answers every prompt with the password.
	interactive := ssh.KeyboardInteractive(
		func(_, _ string, questions []string, _ []bool) ([]string, error) {
			answers := make([]string, len(questions))
			for i := range answers {
				answers[i] = s.pass
			}
			return answers, nil
		})

	sshClient, err := ssh.Dial("tcp", s.addr, &ssh.ClientConfig{
		User: s.user,
		Auth: []ssh.AuthMethod{ssh.Password(s.pass), interactive},
		// A personal dashboard talking to the operator's own game server.
		// Host key pinning would add real setup friction — panels reprovision
		// and rotate keys — for little gain against this threat model.
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), //nolint:gosec
		Timeout:         dialTimeout,
	})
	if err != nil {
		return nil, fmt.Errorf("ssh dial %s: %w", s.addr, err)
	}

	sftpClient, err := sftp.NewClient(sshClient)
	if err != nil {
		_ = sshClient.Close()
		return nil, fmt.Errorf("sftp session: %w", err)
	}
	return &conn{ssh: sshClient, sftp: sftpClient}, nil
}

func (s *SFTPSource) List(ctx context.Context, dir string) ([]FileInfo, error) {
	c, err := s.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer c.Close()

	entries, err := c.sftp.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("sftp readdir %s: %w", dir, err)
	}

	out := make([]FileInfo, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		out = append(out, FileInfo{
			Name:    e.Name(),
			Size:    e.Size(),
			ModTime: e.ModTime(),
		})
	}
	return out, nil
}

func (s *SFTPSource) Stat(ctx context.Context, p string) (FileInfo, error) {
	c, err := s.connect(ctx)
	if err != nil {
		return FileInfo{}, err
	}
	defer c.Close()

	info, err := c.sftp.Stat(p)
	if err != nil {
		return FileInfo{}, fmt.Errorf("sftp stat %s: %w", p, err)
	}
	return FileInfo{Name: path.Base(p), Size: info.Size(), ModTime: info.ModTime()}, nil
}

func (s *SFTPSource) ReadRange(ctx context.Context, p string, offset int64, w io.Writer) (int64, error) {
	c, err := s.connect(ctx)
	if err != nil {
		return 0, err
	}
	defer c.Close()

	f, err := c.sftp.Open(p)
	if err != nil {
		return 0, fmt.Errorf("sftp open %s: %w", p, err)
	}
	defer f.Close() //nolint:errcheck

	if offset > 0 {
		info, err := f.Stat()
		if err != nil {
			return 0, fmt.Errorf("sftp stat %s: %w", p, err)
		}
		// The file shrank since we last read it — the host rotated or
		// truncated it in place. Seeking past EOF would silently return
		// nothing forever, so say so and let the caller reset the checkpoint.
		if offset > info.Size() {
			return 0, fmt.Errorf("%w: %s is %d bytes but checkpoint is %d",
				ErrFileShrank, p, info.Size(), offset)
		}
		if offset == info.Size() {
			return 0, nil // nothing new
		}
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return 0, fmt.Errorf("sftp seek %s to %d: %w", p, offset, err)
		}
	}

	n, err := io.Copy(w, f)
	if err != nil {
		return n, fmt.Errorf("sftp read %s: %w", p, err)
	}
	return n, nil
}
