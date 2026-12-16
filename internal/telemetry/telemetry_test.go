package telemetry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTelemetryRejectsWrongWorldPartialAndStaleFiles(t *testing.T) {
	root := t.TempDir()
	source, err := Open(root, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	observed := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	sample := `{"version":1,"world":"FirstLive","observed_at":"2026-12-16T18:00:00Z","game_time":"09:30","rain":0}`
	write := func(world, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, world+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("FirstLive", sample)
	write("servertest", sample)
	if reading := source.Read("FirstLive", observed.Add(time.Minute)); reading.Status != "ready" ||
		reading.Sample.Rain == nil || *reading.Sample.Rain != 0 || reading.Sample.GameTime != "09:30" {
		t.Fatalf("unexpected ready sample: %#v", reading)
	}
	for _, tc := range []struct {
		world, status string
		asOf          time.Time
	}{
		{"FirstLive", "stale", observed.Add(6 * time.Minute)},
		{"FirstLive", "missing", observed.Add(-time.Second)},
		{"servertest", "invalid", observed},
		{"unused", "missing", observed},
		{"../FirstLive", "invalid", observed},
	} {
		if got := source.Read(tc.world, tc.asOf).Status; got != tc.status {
			t.Errorf("%s at %s: got %s, want %s", tc.world, tc.asOf, got, tc.status)
		}
	}
	for _, invalid := range []string{
		sample[:len(sample)-1], sample + "{}", strings.Replace(sample, "09:30", "26:00", 1),
		strings.Replace(sample, `"version":1`, `"version":2`, 1), strings.Repeat(" ", maxFileSize+1),
	} {
		write("FirstLive", invalid)
		if got := source.Read("FirstLive", observed).Status; got != "invalid" {
			t.Errorf("malformed sample returned %s", got)
		}
	}
}
