// Package rcon speaks the Valve RCON protocol to a Project Zomboid dedicated
// server.
//
// SAFETY INVARIANT: this package must never expose a command that mutates
// game state. Query commands only — no kick, ban, save, quit, or servermsg.
// Exec is deliberately unexported so a mutating command cannot be issued from
// outside this file; every supported query gets its own named method, which
// makes "does necroLog write to the server?" answerable by reading the method
// list.
//
// A fresh connection is dialed per call. Game-host panels drop idle TCP
// connections without warning, and a pooled client that looks alive but isn't
// produces confusing mid-command failures.
package rcon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

// Packet types from the Source RCON protocol.
const (
	typeResponseValue = 0
	typeExecCommand   = 2
	typeAuthResponse  = 2 // same wire value as ExecCommand; direction disambiguates
	typeAuth          = 3
)

const (
	// maxBodySize bounds a single packet's payload. The protocol caps
	// responses at 4096 bytes; anything larger is a desync or a hostile peer.
	maxBodySize = 4096

	// headerSize is the id and type fields that follow the length prefix.
	headerSize = 8

	// authFailedID is what the server returns in the auth response when the
	// password is wrong.
	authFailedID = -1
)

// ErrAuthFailed means the server rejected RCON_PASSWORD.
var ErrAuthFailed = errors.New("rcon: authentication failed")

// Client issues read-only queries against a server.
type Client struct {
	addr     string
	password string
	timeout  time.Duration
}

func New(addr, password string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &Client{addr: addr, password: password, timeout: timeout}
}

// session is one authenticated connection.
type session struct {
	conn net.Conn
	r    *bufio.Reader
	id   int32
}

func (c *Client) dial(ctx context.Context) (*session, error) {
	d := net.Dialer{Timeout: c.timeout}
	conn, err := d.DialContext(ctx, "tcp", c.addr)
	if err != nil {
		return nil, fmt.Errorf("rcon dial %s: %w", c.addr, err)
	}

	// One deadline covers the whole exchange. If ctx has an earlier deadline,
	// honour that instead.
	deadline := time.Now().Add(c.timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := conn.SetDeadline(deadline); err != nil {
		conn.Close()
		return nil, err
	}

	s := &session{conn: conn, r: bufio.NewReader(conn), id: 1}
	if err := s.auth(c.password); err != nil {
		conn.Close()
		return nil, err
	}
	return s, nil
}

func (s *session) auth(password string) error {
	if err := s.write(typeAuth, password); err != nil {
		return fmt.Errorf("rcon: send auth: %w", err)
	}

	// The server may send an empty RESPONSE_VALUE before the auth response.
	// Skip it rather than treating it as the answer.
	for {
		id, typ, _, err := s.read()
		if err != nil {
			return fmt.Errorf("rcon: read auth response: %w", err)
		}
		if typ == typeResponseValue {
			continue
		}
		if typ != typeAuthResponse {
			return fmt.Errorf("rcon: unexpected packet type %d during auth", typ)
		}
		if id == authFailedID {
			return ErrAuthFailed
		}
		return nil
	}
}

// exec sends one command and returns the concatenated response body.
//
// Unexported on purpose — see the package safety invariant. Adding a query
// means adding a method below, not calling this from another package.
func (s *session) exec(cmd string) (string, error) {
	if err := s.write(typeExecCommand, cmd); err != nil {
		return "", fmt.Errorf("rcon: send %q: %w", cmd, err)
	}

	// Responses over 4096 bytes arrive as several packets. The server gives
	// no length up front, so read until one arrives that isn't full — the
	// standard heuristic, and correct for the small query responses we issue.
	var out bytes.Buffer
	for {
		_, typ, body, err := s.read()
		if err != nil {
			if errors.Is(err, io.EOF) && out.Len() > 0 {
				break
			}
			return "", fmt.Errorf("rcon: read response to %q: %w", cmd, err)
		}
		if typ != typeResponseValue {
			continue
		}
		out.WriteString(body)
		if len(body) < maxBodySize-headerSize-2 {
			break
		}
	}
	return out.String(), nil
}

func (s *session) write(typ int32, body string) error {
	payload := make([]byte, 0, headerSize+len(body)+2)
	payload = binary.LittleEndian.AppendUint32(payload, uint32(s.id))
	payload = binary.LittleEndian.AppendUint32(payload, uint32(typ))
	payload = append(payload, body...)
	payload = append(payload, 0, 0) // body terminator + empty string terminator

	frame := binary.LittleEndian.AppendUint32(nil, uint32(len(payload)))
	if _, err := s.conn.Write(append(frame, payload...)); err != nil {
		return err
	}
	return nil
}

func (s *session) read() (id, typ int32, body string, err error) {
	var length int32
	if err = binary.Read(s.r, binary.LittleEndian, &length); err != nil {
		return 0, 0, "", err
	}
	if length < headerSize || length > maxBodySize {
		return 0, 0, "", fmt.Errorf("rcon: implausible packet length %d", length)
	}

	buf := make([]byte, length)
	if _, err = io.ReadFull(s.r, buf); err != nil {
		return 0, 0, "", err
	}

	id = int32(binary.LittleEndian.Uint32(buf[0:4]))
	typ = int32(binary.LittleEndian.Uint32(buf[4:8]))
	// Trailing NULs terminate the body and the empty string after it.
	body = string(bytes.TrimRight(buf[headerSize:], "\x00"))
	return id, typ, body, nil
}

func (s *session) Close() { _ = s.conn.Close() }

// Ping opens an authenticated connection and closes it, reporting how long
// the round trip took. A failure here is what "the server is down" means.
func (c *Client) Ping(ctx context.Context) (time.Duration, error) {
	start := time.Now()
	s, err := c.dial(ctx)
	if err != nil {
		return 0, err
	}
	defer s.Close()
	return time.Since(start), nil
}

// Players returns the currently connected players.
func (c *Client) Players(ctx context.Context) ([]Player, time.Duration, error) {
	start := time.Now()
	s, err := c.dial(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer s.Close()

	raw, err := s.exec("players")
	if err != nil {
		return nil, 0, err
	}
	return ParsePlayers(raw), time.Since(start), nil
}

// ServerOptions returns the server's configured options as raw text.
// Read-only: showoptions reports, it does not set.
func (c *Client) ServerOptions(ctx context.Context) (string, error) {
	return c.Query(ctx, "showoptions")
}

// readOnlyCommands is the complete set of commands this package will issue.
//
// This allowlist is the enforcement behind the package's safety invariant:
// Query cannot be talked into running `kickuser` or `quit` no matter what it
// is handed, so no caller — including a future one built in a hurry — can
// mutate the server through this package.
var readOnlyCommands = map[string]bool{
	"players":     true,
	"showoptions": true,
	"help":        true,
}

// Query runs one read-only command and returns its raw response. Commands
// outside readOnlyCommands are rejected.
func (c *Client) Query(ctx context.Context, cmd string) (string, error) {
	if !readOnlyCommands[cmd] {
		return "", fmt.Errorf("rcon: %q is not an allowed read-only command", cmd)
	}
	s, err := c.dial(ctx)
	if err != nil {
		return "", err
	}
	defer s.Close()
	return s.exec(cmd)
}
