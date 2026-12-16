package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// loadWith sets the given env vars for the duration of the test and loads.
// Unset vars are explicitly cleared so a developer's real .env can't leak in.
func loadWith(t *testing.T, env map[string]string) (*Config, error) {
	t.Helper()
	for _, k := range []string{
		"PORT", "DATABASE_PATH", "ENV", "DASHBOARD_PASSWORD", "DASHBOARD_GUEST_VIEW", "PUBLIC_BASE_URL",
		"PZ_WORLD_ID", "PZ_WORLD_NAME",
		"PZ_MOVEMENT_MAP_ENABLED",
		"PZ_BASEMAP_PYRAMID", "PZ_BASEMAP_WORLDS",
		"PROMETHEUS_URL", "PROMETHEUS_JOB",
		"RCON_HOST", "RCON_PORT", "RCON_PASSWORD", "RCON_TIMEOUT", "RCON_POLL_INTERVAL",
		"FTP_PROTOCOL", "FTP_HOST", "FTP_PORT", "FTP_USER", "FTP_PASS", "FTP_TLS",
		"FTP_TLS_SKIP_VERIFY", "PZ_LOG_DIR", "LOG_SYNC_INTERVAL",
		"PZ_LOG_SOURCE", "PZ_LOCAL_LOG_ROOT",
		"PZ_ARCHIVE_IMPORT_ROOT", "PZ_ARCHIVE_IMPORT_INTERVAL",
		"NOTIFY_DRAIN_INTERVAL", "NOTIFY_ENABLED_KINDS", "NOTIFY_SERVER_DOWN_AFTER",
		"NOTIFY_INGEST_FAILED_AFTER", "DISCORD_WEBHOOK_URL", "DISCORD_MENTION_ROLE_ID",
		"DISCORD_BOT_TOKEN_FILE", "DISCORD_BOT_CHANNEL_ID",
		"PZ_DAILY_OBITUARIES_ENABLED", "PZ_DAILY_OBITUARIES_DISCORD", "PZ_DAILY_OBITUARIES_WEBHOOK_URL",
		"DISCORD_MAX_PER_DRAIN", "LOG_ARCHIVE_DIR", "DISCORD_TEST_WEBHOOK_URL",
		"OBITUARY_PROVIDER", "ANTHROPIC_API_KEY", "XAI_API_KEY", "OLLAMA_BASE_URL",
		"OLLAMA_THINK", "OLLAMA_KEEP_ALIVE", "OLLAMA_REQUEST_TIMEOUT",
		"OBITUARY_MODEL", "OBITUARY_MAX_TOKENS", "OBITUARY_INTERVAL",
		"OBITUARY_MAX_PER_RUN", "OBITUARY_MAX_ATTEMPTS", "OBITUARY_MAX_DEATH_AGE",
	} {
		t.Setenv(k, "")
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
	return Load()
}

func TestLoadGuestViewRequiresDashboardPassword(t *testing.T) {
	if _, err := loadWith(t, map[string]string{"DASHBOARD_GUEST_VIEW": "true"}); err == nil || !strings.Contains(err.Error(), "requires DASHBOARD_PASSWORD") {
		t.Fatalf("guest view without a dashboard password returned %v", err)
	}
	cfg, err := loadWith(t, map[string]string{"DASHBOARD_GUEST_VIEW": "true", "DASHBOARD_PASSWORD": "test-password"})
	if err != nil || !cfg.Server.DashboardGuestView {
		t.Fatalf("could not enable guest view: %v", err)
	}
}

func TestLoad_DiscordBotEnablesDailyDeliveryWithoutWebhook(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("fixture.bot.token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadWith(t, map[string]string{
		"DISCORD_BOT_CHANNEL_ID":      "123456789012345678",
		"DISCORD_BOT_TOKEN_FILE":      tokenFile,
		"PZ_DAILY_OBITUARIES_ENABLED": "true",
		"PZ_DAILY_OBITUARIES_DISCORD": "true",
	})
	if err != nil || !cfg.Notify.Discord.Enabled() || cfg.Notify.Discord.BotToken != "fixture.bot.token" ||
		cfg.Notify.Discord.WebhookURL != "" {
		t.Fatalf("could not configure bot-only delivery: %v", err)
	}
	for _, env := range []map[string]string{
		{"DISCORD_BOT_CHANNEL_ID": "123456789012345678"},
		{"DISCORD_BOT_CHANNEL_ID": "123/another-channel", "DISCORD_BOT_TOKEN_FILE": tokenFile},
		{"DISCORD_BOT_CHANNEL_ID": "123456789012345678", "DISCORD_BOT_TOKEN_FILE": tokenFile,
			"DISCORD_WEBHOOK_URL": "https://example.invalid/webhook"},
	} {
		if _, err := loadWith(t, env); err == nil {
			t.Error("accepted invalid bot credentials or conflicting delivery settings")
		}
	}
}

func TestLoad_LocalLogSource(t *testing.T) {
	root := filepath.Join(t.TempDir(), "logs")
	cfg, err := loadWith(t, map[string]string{
		"PZ_LOG_SOURCE": "local", "PZ_LOCAL_LOG_ROOT": root, "FTP_HOST": "legacy-host",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Files.Enabled() || cfg.Files.Source != "local" || cfg.Files.LocalRoot != root {
		t.Fatalf("local source settings: source=%q root=%q enabled=%v",
			cfg.Files.Source, cfg.Files.LocalRoot, cfg.Files.Enabled())
	}
}

func TestLoad_ArchiveImportCanRunWithoutLiveIngest(t *testing.T) {
	root := t.TempDir()
	cfg, err := loadWith(t, map[string]string{"PZ_ARCHIVE_IMPORT_ROOT": root})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Files.Enabled() || cfg.Files.ArchiveImportRoot != root || cfg.Files.ArchiveImportInterval != 0 {
		t.Fatal("archive settings did not enable manual import independently of live ingest")
	}
	if _, err := loadWith(t, map[string]string{"PZ_ARCHIVE_IMPORT_INTERVAL": "1h"}); err == nil {
		t.Fatal("enabled archive schedule without a root")
	}
	if _, err := loadWith(t, map[string]string{"PZ_ARCHIVE_IMPORT_ROOT": "relative"}); err == nil {
		t.Fatal("accepted relative archive path")
	}
}

func TestLoad_RejectsInvalidLocalLogSource(t *testing.T) {
	for _, tc := range []struct{ source, root, archive, want string }{
		{"local", "", "", "PZ_LOCAL_LOG_ROOT"},
		{"local", "relative", "", "PZ_LOCAL_LOG_ROOT"},
		{"local", t.TempDir(), t.TempDir(), "LOG_ARCHIVE_DIR"},
		{"unknown", "", "", "PZ_LOG_SOURCE"},
	} {
		t.Run(tc.source+"/"+tc.want+"/"+tc.root, func(t *testing.T) {
			_, err := loadWith(t, map[string]string{
				"PZ_LOG_SOURCE": tc.source, "PZ_LOCAL_LOG_ROOT": tc.root, "LOG_ARCHIVE_DIR": tc.archive,
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load error = %v, want %s", err, tc.want)
			}
		})
	}
}

func TestLoad_OllamaIsEnabledWithoutAPIKey(t *testing.T) {
	cfg, err := loadWith(t, map[string]string{"OBITUARY_PROVIDER": "ollama"})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.Obituary.Enabled() {
		t.Error("Ollama should be enabled without an API key")
	}
	if cfg.Obituary.Model != "qwen3.5:9b" {
		t.Errorf("Model = %q, want qwen3.5:9b", cfg.Obituary.Model)
	}
	if cfg.Obituary.BaseURL != "http://localhost:11434" {
		t.Errorf("BaseURL = %q, want http://localhost:11434", cfg.Obituary.BaseURL)
	}
	if cfg.Obituary.OllamaThink {
		t.Error("OllamaThink = true, want false by default")
	}
	if cfg.Obituary.OllamaKeepAlive != "10m" {
		t.Errorf("OllamaKeepAlive = %q, want 10m", cfg.Obituary.OllamaKeepAlive)
	}
	if cfg.Obituary.OllamaTimeout != 3*time.Minute {
		t.Errorf("OllamaTimeout = %v, want 3m", cfg.Obituary.OllamaTimeout)
	}
}

func TestLoad_CloudProviderStillRequiresAPIKey(t *testing.T) {
	cfg, err := loadWith(t, map[string]string{"OBITUARY_PROVIDER": "anthropic"})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Obituary.Enabled() {
		t.Error("Anthropic should be disabled without an API key")
	}
}

func TestLoad_OllamaCustomBaseURL(t *testing.T) {
	cfg, err := loadWith(t, map[string]string{
		"OBITUARY_PROVIDER": "ollama", "OLLAMA_BASE_URL": "http://ollama:11434/",
		"OLLAMA_THINK": "true", "OLLAMA_KEEP_ALIVE": "24h", "OLLAMA_REQUEST_TIMEOUT": "5m",
	})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Obituary.BaseURL != "http://ollama:11434" {
		t.Errorf("BaseURL = %q, want trailing slash removed", cfg.Obituary.BaseURL)
	}
	if !cfg.Obituary.OllamaThink {
		t.Error("OllamaThink = false, want true")
	}
	if cfg.Obituary.OllamaKeepAlive != "24h" {
		t.Errorf("OllamaKeepAlive = %q, want 24h", cfg.Obituary.OllamaKeepAlive)
	}
	if cfg.Obituary.OllamaTimeout != 5*time.Minute {
		t.Errorf("OllamaTimeout = %v, want 5m", cfg.Obituary.OllamaTimeout)
	}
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
	if cfg.World.ID != "default" || cfg.World.Name != "Default World" {
		t.Errorf("World = %+v, want default identity", cfg.World)
	}
	if cfg.Prometheus.URL != "" || cfg.Prometheus.Job != "pzserver" {
		t.Errorf("Prometheus = %+v, want disabled with the native scrape job", cfg.Prometheus)
	}
}

func TestLoad_CustomWorldIdentity(t *testing.T) {
	cfg, err := loadWith(t, map[string]string{
		"PZ_WORLD_ID": "rosewood-42", "PZ_WORLD_NAME": "Rosewood Build 42",
	})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.World.ID != "rosewood-42" || cfg.World.Name != "Rosewood Build 42" {
		t.Fatalf("World = %+v", cfg.World)
	}
}

func TestLoad_RejectsUnsafeWorldIdentity(t *testing.T) {
	_, err := loadWith(t, map[string]string{"PZ_WORLD_ID": "../other-world"})
	if err == nil || !strings.Contains(err.Error(), "PZ_WORLD_ID") {
		t.Fatalf("expected PZ_WORLD_ID error, got %v", err)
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

// A relative storage path in production means ephemeral container storage,
// which every deploy wipes. This shipped once: DATABASE_PATH was set as a Fly
// secret (secrets shadow fly.toml [env]) and the database was silently
// discarded on every release.
func TestLoad_ProductionRejectsRelativeDatabasePath(t *testing.T) {
	_, err := loadWith(t, map[string]string{"ENV": "production", "DATABASE_PATH": "necrolog.db"})
	if err == nil || !strings.Contains(err.Error(), "DATABASE_PATH") {
		t.Fatalf("expected DATABASE_PATH error, got: %v", err)
	}
	if !strings.Contains(err.Error(), "ephemeral") {
		t.Errorf("error should say why a relative path is wrong, got: %v", err)
	}
}

func TestLoad_ProductionAcceptsAbsoluteDatabasePath(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "necrolog.db")
	cfg, err := loadWith(t, map[string]string{
		"ENV": "production", "DATABASE_PATH": dbPath,
	})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.DatabasePath != dbPath {
		t.Errorf("DatabasePath = %q, want %q", cfg.Server.DatabasePath, dbPath)
	}
}

// Development is where a relative path is the whole point: `make dev` writes
// necrolog.db into the repo.
func TestLoad_DevelopmentAllowsRelativeDatabasePath(t *testing.T) {
	if _, err := loadWith(t, map[string]string{
		"ENV": "development", "DATABASE_PATH": "necrolog.db",
	}); err != nil {
		t.Fatalf("Load: %v", err)
	}
}

// The archive is the case where ephemeral storage looks healthiest: files are
// written, the job reports success, and the deploy it exists to survive is what
// deletes them.
func TestLoad_ProductionRejectsRelativeArchiveDir(t *testing.T) {
	_, err := loadWith(t, map[string]string{
		"ENV": "production", "DATABASE_PATH": filepath.Join(t.TempDir(), "necrolog.db"),
		"FTP_HOST": "example.com", "FTP_USER": "u", "LOG_ARCHIVE_DIR": "log-archive",
	})
	if err == nil || !strings.Contains(err.Error(), "LOG_ARCHIVE_DIR") {
		t.Fatalf("expected LOG_ARCHIVE_DIR error, got: %v", err)
	}
}

// An unset archive dir is "archiving is off", not a misconfiguration, so it
// must not trip the absolute-path check.
func TestLoad_ProductionAllowsDisabledArchive(t *testing.T) {
	if _, err := loadWith(t, map[string]string{
		"ENV": "production", "DATABASE_PATH": filepath.Join(t.TempDir(), "necrolog.db"),
		"FTP_HOST": "example.com", "FTP_USER": "u",
	}); err != nil {
		t.Fatalf("Load: %v", err)
	}
}
