package config

import (
	"strings"
	"testing"
	"time"
)

// loadWith sets the given env vars for the duration of the test and loads.
// Unset vars are explicitly cleared so a developer's real .env can't leak in.
func loadWith(t *testing.T, env map[string]string) (*Config, error) {
	t.Helper()
	for _, k := range []string{
		"PORT", "DATABASE_PATH", "ENV", "DASHBOARD_PASSWORD", "PUBLIC_BASE_URL",
		"RCON_HOST", "RCON_PORT", "RCON_PASSWORD", "RCON_TIMEOUT", "RCON_POLL_INTERVAL",
		"FTP_PROTOCOL", "FTP_HOST", "FTP_PORT", "FTP_USER", "FTP_PASS", "FTP_TLS",
		"FTP_TLS_SKIP_VERIFY", "PZ_LOG_DIR", "LOG_SYNC_INTERVAL",
		"NOTIFY_DRAIN_INTERVAL", "NOTIFY_ENABLED_KINDS", "NOTIFY_SERVER_DOWN_AFTER",
		"NOTIFY_INGEST_FAILED_AFTER", "DISCORD_WEBHOOK_URL", "DISCORD_MENTION_ROLE_ID",
		"DISCORD_MAX_PER_DRAIN",
	} {
		t.Setenv(k, "")
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
	return Load()
}

func TestLoad_Defaults(t *testing.T) {
	cfg, err := loadWith(t, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Port != "8080" {
		t.Errorf("Port = %q, want 8080", cfg.Server.Port)
	}
	if cfg.RCON.Enabled() {
		t.Error("RCON should be disabled with no RCON_HOST")
	}
	if cfg.Files.Enabled() {
		t.Error("file ingest should be disabled with no FTP_HOST")
	}
	if cfg.Notify.Discord.Enabled() {
		t.Error("Discord should be disabled with no webhook URL")
	}
}

func TestLoad_RejectsBadDuration(t *testing.T) {
	_, err := loadWith(t, map[string]string{"RCON_POLL_INTERVAL": "60"})
	if err == nil {
		t.Fatal("expected an error for a bare-number duration")
	}
	if !strings.Contains(err.Error(), "RCON_POLL_INTERVAL") {
		t.Errorf("error should name the offending var, got: %v", err)
	}
}

func TestLoad_RejectsBadBool(t *testing.T) {
	_, err := loadWith(t, map[string]string{
		"FTP_HOST": "h", "FTP_USER": "u", "FTP_TLS": "yes-please",
	})
	if err == nil {
		t.Fatal("expected an error for an unparseable boolean")
	}
}

func TestLoad_RCONHostRequiresPassword(t *testing.T) {
	_, err := loadWith(t, map[string]string{"RCON_HOST": "example.com"})
	if err == nil || !strings.Contains(err.Error(), "RCON_PASSWORD") {
		t.Fatalf("expected RCON_PASSWORD error, got: %v", err)
	}
}

func TestLoad_FTPHostRequiresUser(t *testing.T) {
	_, err := loadWith(t, map[string]string{"FTP_HOST": "example.com"})
	if err == nil || !strings.Contains(err.Error(), "FTP_USER") {
		t.Fatalf("expected FTP_USER error, got: %v", err)
	}
}

func TestLoad_SFTPDefaultsToPort22(t *testing.T) {
	cfg, err := loadWith(t, map[string]string{
		"FTP_PROTOCOL": "sftp", "FTP_HOST": "example.com", "FTP_USER": "u",
	})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	// An sftp host silently dialed on 21 is a confusing, slow failure.
	if cfg.Files.Port != 22 {
		t.Errorf("sftp default port = %d, want 22", cfg.Files.Port)
	}
}

func TestLoad_ReportsAllErrorsAtOnce(t *testing.T) {
	_, err := loadWith(t, map[string]string{
		"RCON_POLL_INTERVAL": "nope",
		"ENV":                "staging",
	})
	if err == nil {
		t.Fatal("expected errors")
	}
	msg := err.Error()
	if !strings.Contains(msg, "RCON_POLL_INTERVAL") || !strings.Contains(msg, "ENV") {
		t.Errorf("expected both errors reported, got: %v", err)
	}
}

func TestLoad_TrimsPublicBaseURL(t *testing.T) {
	cfg, err := loadWith(t, map[string]string{"PUBLIC_BASE_URL": "https://necrolog.fly.dev/"})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.PublicBaseURL != "https://necrolog.fly.dev" {
		t.Errorf("PublicBaseURL = %q, want no trailing slash", cfg.Server.PublicBaseURL)
	}
}

func TestLoad_ParsesEnabledKinds(t *testing.T) {
	cfg, err := loadWith(t, map[string]string{
		"NOTIFY_ENABLED_KINDS": " player.death , server.down ,, ",
	})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := []string{"player.death", "server.down"}
	if len(cfg.Notify.EnabledKinds) != len(want) {
		t.Fatalf("EnabledKinds = %v, want %v", cfg.Notify.EnabledKinds, want)
	}
	for i := range want {
		if cfg.Notify.EnabledKinds[i] != want[i] {
			t.Errorf("EnabledKinds[%d] = %q, want %q", i, cfg.Notify.EnabledKinds[i], want[i])
		}
	}
}

func TestLoad_CustomDurations(t *testing.T) {
	cfg, err := loadWith(t, map[string]string{
		"RCON_HOST": "h", "RCON_PASSWORD": "p", "RCON_POLL_INTERVAL": "90s",
	})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.RCON.PollInterval != 90*time.Second {
		t.Errorf("PollInterval = %v, want 90s", cfg.RCON.PollInterval)
	}
	if cfg.RCON.Addr() != "h:27015" {
		t.Errorf("Addr() = %q, want h:27015", cfg.RCON.Addr())
	}
}
