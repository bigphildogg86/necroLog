// Command discover inspects the live game server and writes test fixtures.
//
// It exists so log parsers are written against real bytes rather than from
// memory: run it once, commit the trimmed fixtures, and every parser test
// from then on runs offline against known-good input.
//
// It is read-only, like everything else that touches the game server.
//
//	go run ./cmd/discover -out internal/ingest/logs/testdata
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Dmetrikx/necrolog/internal/config"
	"github.com/Dmetrikx/necrolog/internal/ingest/files"
	"github.com/Dmetrikx/necrolog/internal/rcon"
)

func main() {
	out := flag.String("out", "", "directory to write sample files into (empty = list only)")
	dir := flag.String("dir", "", "remote directory to inspect (default: PZ_LOG_DIR)")
	head := flag.Int("head", 400, "lines to sample from the head of each file")
	tail := flag.Int("tail", 400, "lines to sample from the tail of each file")
	flag.Parse()

	if err := run(*out, *dir, *head, *tail); err != nil {
		fmt.Fprintln(os.Stderr, "discover:", err)
		os.Exit(1)
	}
}

func run(outDir, remoteDir string, head, tail int) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	if cfg.RCON.Enabled() {
		if err := probeRCON(cfg, outDir); err != nil {
			fmt.Fprintf(os.Stderr, "rcon probe failed: %v\n\n", err)
		}
	}

	if cfg.Files.Source != "remote" {
		return fmt.Errorf("discover requires PZ_LOG_SOURCE=remote")
	}
	if !cfg.Files.Enabled() {
		return fmt.Errorf("FTP_HOST is not set")
	}
	if remoteDir == "" {
		remoteDir = cfg.Files.LogDir
	}

	var src files.Source
	if cfg.Files.Protocol == "sftp" {
		src = files.NewSFTPSource(cfg.Files.Host, cfg.Files.Port, cfg.Files.User, cfg.Files.Pass)
	} else {
		src = files.NewFTPSource(cfg.Files.Host, cfg.Files.Port, cfg.Files.User, cfg.Files.Pass,
			cfg.Files.TLS, cfg.Files.TLSSkipVerify)
	}

	ctx := context.Background()
	entries, err := src.List(ctx, remoteDir)
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })

	fmt.Printf("%s — %d files\n\n", remoteDir, len(entries))
	fmt.Printf("%-52s %12s  %s\n", "NAME", "SIZE", "MODIFIED")
	for _, e := range entries {
		fmt.Printf("%-52s %12d  %s\n", e.Name, e.Size, e.ModTime.Format("2006-01-02 15:04:05"))
	}

	if outDir == "" {
		return nil
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}

	fmt.Printf("\nsampling into %s\n", outDir)
	for _, e := range entries {
		if e.Size == 0 {
			continue
		}
		var buf bytes.Buffer
		if _, err := src.ReadRange(ctx, path.Join(remoteDir, e.Name), 0, &buf); err != nil {
			fmt.Fprintf(os.Stderr, "  %s: %v\n", e.Name, err)
			continue
		}

		sample := sampleLines(buf.String(), head, tail)
		dest := filepath.Join(outDir, e.Name)
		if err := os.WriteFile(dest, []byte(sample), 0o644); err != nil {
			return err
		}
		fmt.Printf("  %-52s %d bytes -> %d\n", e.Name, buf.Len(), len(sample))
	}
	return nil
}

// probeRCON captures the raw text of the query commands the poller relies on,
// so their parsers can be tested against real output.
func probeRCON(cfg *config.Config, outDir string) error {
	client := rcon.New(cfg.RCON.Addr(), cfg.RCON.Password, cfg.RCON.Timeout)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	players, latency, err := client.Players(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("RCON %s — %d players online (%v)\n", cfg.RCON.Addr(), len(players), latency.Round(time.Millisecond))
	for _, p := range players {
		fmt.Printf("  - %s\n", p.Name)
	}

	if outDir == "" {
		fmt.Println()
		return nil
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}

	// Capture each query verbatim so the parsers have real bytes to test
	// against, not a transcription of what the output looked like.
	for _, cmd := range []string{"players", "showoptions", "help"} {
		raw, err := client.Query(ctx, cmd)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  %s failed: %v\n", cmd, err)
			continue
		}
		dest := filepath.Join(outDir, "rcon_"+cmd+".txt")
		if err := os.WriteFile(dest, []byte(raw), 0o644); err != nil {
			return err
		}
		fmt.Printf("  wrote rcon_%s.txt (%d bytes)\n", cmd, len(raw))
	}
	fmt.Println()
	return nil
}

// sampleLines keeps the head and tail of a file. The head captures the
// startup/header lines a parser has to skip; the tail captures whatever event
// types are currently happening on the server.
func sampleLines(s string, head, tail int) string {
	lines := strings.Split(s, "\n")
	if len(lines) <= head+tail {
		return s
	}
	var b strings.Builder
	b.WriteString(strings.Join(lines[:head], "\n"))
	fmt.Fprintf(&b, "\n\n... %d lines omitted ...\n\n", len(lines)-head-tail)
	b.WriteString(strings.Join(lines[len(lines)-tail:], "\n"))
	return b.String()
}
