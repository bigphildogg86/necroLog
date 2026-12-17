// Package config loads and validates every runtime knob from the environment.
//
// Load fails loudly. A typo in a duration or an int is a startup error, not a
// silent fallback to the default — a mis-set poll interval that quietly stays
// at 60s is the kind of thing you only notice weeks later when the data is
// already wrong.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"

	"github.com/Dmetrikx/necrolog/internal/llm"
	"github.com/Dmetrikx/necrolog/internal/report"
	"github.com/Dmetrikx/necrolog/internal/repository"
)

// Config is the whole application configuration, grouped by subsystem.
type Config struct {
	Server               Server
	World                World
	Prometheus           Prometheus
	MovementMap          bool
	ReportMovement       bool
	RecapPreview         bool
	Reports              []report.Options
	ReportWebhooks       map[string]string
	DailyObituaries      bool
	DailyObituaryDiscord bool
	DailyObituaryZone    *time.Location
	TelemetryRoot        string
	TelemetryFromLogs    bool
	TelemetryMaxAge      time.Duration
	Basemap              Basemap
	RCON                 RCON
	Files                Files
	Notify               Notify
	Obituary             Obituary
}

// Prometheus is optional, read-only telemetry for the world dashboard.
type Prometheus struct {
	URL string
	Job string
}

type Basemap struct {
	Pyramid string
	Worlds  []string
}

// World is the stable identity attached to every imported fact. ID is used in
// keys and URLs; Name is the operator-facing label.
type World struct {
	ID              string
	Name            string
	ExcludedPlayers []string
}

// Server covers the HTTP listener, storage, and dashboard auth.
type Server struct {
	Port         string
	DatabasePath string
	Env          string

	// DashboardPassword gates the API behind a single shared password
	// (see internal/api/auth.go). Empty disables auth entirely, which is the
	// default for local development. Set via `fly secrets set` in
	// production — never in fly.toml [env].
	DashboardPassword  string
	DashboardGuestView bool

	// PublicBaseURL is the absolute origin the dashboard is reachable at,
	// used to build links in outbound notifications. Trailing slash trimmed.
	PublicBaseURL string
}

// RCON is the live-state source: a read-only query connection to the Project
// Zomboid dedicated server.
type RCON struct {
	Host         string // empty disables RCON polling entirely
	Port         int
	Password     string
	Timeout      time.Duration
	PollInterval time.Duration // <= 0 disables the scheduled poll (manual only)
}

// Enabled reports whether RCON polling should run.
func (r RCON) Enabled() bool { return r.Host != "" }

// Addr is the dial target.
func (r RCON) Addr() string { return fmt.Sprintf("%s:%d", r.Host, r.Port) }

// Files configures read-only access to the server's log directory.
type Files struct {
	Source        string // "remote" or "local"
	LocalRoot     string // absolute path to the live log directory in local mode
	Protocol      string // "ftp" or "sftp"
	Host          string // empty disables remote ingest
	Port          int
	User          string
	Pass          string
	TLS           bool // explicit FTPS (AUTH TLS); ignored for sftp
	TLSSkipVerify bool // accept self-signed certs (game panels often use them)

	// LogDir is the remote directory holding the timestamped Project Zomboid
	// log files (`Zomboid/Logs` on a vanilla install; `server-data/Logs` on
	// IndifferentBroccoli).
	LogDir string

	// TimeZone is how to interpret the timestamps inside log lines. The game
	// writes them in the host's local zone with no offset marker, so this
	// cannot be inferred from the file. UTC was correct for the observed
	// host; a wrong value shifts the entire timeline without any parse error.
	TimeZone *time.Location

	SyncInterval   time.Duration // <= 0 disables the scheduled sync (manual only)
	VehicleHitLogs bool          // Parse only the stock vehicle-zombie hit records in server debug logs.

	// ArchiveDir is where raw log files are mirrored before the game server
	// rotates them away. Empty disables archiving.
	//
	// Project Zomboid keeps only the current file set and the host keeps no
	// rotated copies, so every restart discards whatever the previous set held
	// that no parser had yet extracted. Mirroring the bytes is what makes a
	// future parser applicable to past logs, one layer earlier than the
	// append-only events table does the same job for parsed facts.
	ArchiveDir string

	// ArchiveExclude skips remote files whose name contains any of these. The
	// default carries DebugLog-server, which is ~80x larger than every other
	// log combined and is operational noise rather than game history.
	ArchiveExclude []string

	ArchiveInterval time.Duration // <= 0 disables the scheduled archive (manual only)

	ArchiveImportRoot     string        // empty disables historical import
	ArchiveImportInterval time.Duration // zero is manual only
}

// Enabled reports whether log ingest should run.
func (f Files) Enabled() bool { return f.Source == "local" || f.Host != "" }

// ArchiveEnabled reports whether to mirror raw logs from the remote source.
func (f Files) ArchiveEnabled() bool {
	return f.Source == "remote" && f.Enabled() && f.ArchiveDir != ""
}

// Notify configures the outbox drain and its sinks.
type Notify struct {
	DrainInterval time.Duration

	// EnabledKinds is the allowlist of notify event kinds that get delivered.
	// Empty means every kind is delivered. This is the knob that makes adding
	// an alert a config change rather than a code change.
	EnabledKinds []string

	// ServerDownAfter is how many consecutive failed RCON polls must occur
	// before a server.down alert fires. Suppresses flapping on a single
	// dropped packet.
	ServerDownAfter int

	// IngestFailedAfter is the same threshold for consecutive log-sync
	// failures.
	IngestFailedAfter int

	Discord Discord
}

// Discord configures the Discord webhook sink.
type Discord struct {
	WebhookURL  string // empty disables the sink (nil-as-no-op)
	BotToken    string // loaded from a private file, never passed through env
	BotChannel  string
	MentionRole string // role id pinged on Critical events; empty = no ping
	MaxPerDrain int    // embeds posted per drain before an overflow summary

	// TestWebhookURL is a second channel used only by the admin page's test
	// harness. It is deliberately NOT registered as a sink: a sink receives
	// every real notification, which would double-post the live channel's
	// traffic into the dev one.
	TestWebhookURL string
}

// Enabled reports whether the Discord sink should be constructed.
func (d Discord) Enabled() bool {
	return d.WebhookURL != "" || (d.BotToken != "" && d.BotChannel != "")
}

// TestEnabled reports whether the test harness has somewhere to post.
func (d Discord) TestEnabled() bool { return d.TestWebhookURL != "" }

// Obituary configures LLM-written death announcements.
type Obituary struct {
	// Provider is "anthropic", "xai", or "ollama". See internal/llm.
	Provider string

	// APIKey is the key for a selected cloud provider. Empty disables cloud
	// generation; the local Ollama provider does not require one. Deaths still
	// get announced with the plain embed whenever generation is disabled.
	APIKey string

	// BaseURL is used by local providers such as Ollama. It should name an
	// internal service or host address, never a public proxy.
	BaseURL string

	// Keys holds every cloud provider's key, not just the active one, so the
	// admin page's test harness can try another provider for a single request.
	// Having both cloud keys set is normal rather than a misconfiguration.
	Keys map[string]string

	Model     string
	MaxTokens int

	// OllamaThink controls reasoning output for local models. Obituaries are a
	// short grounded-writing task, so the default avoids spending the response
	// budget and latency on a hidden reasoning trace.
	OllamaThink bool

	// OllamaKeepAlive asks Ollama to retain the model after a request so the
	// next preview or scheduled obituary does not pay the load cost again.
	OllamaKeepAlive string

	// OllamaTimeout bounds one local inference request. It is longer than the
	// cloud-provider timeout because consumer GPUs can need minutes for a cold
	// prompt while still making healthy progress.
	OllamaTimeout time.Duration

	// Interval is how often the obituary-generate job runs. <= 0 disables the
	// schedule (manual only), consistent with the other jobs.
	Interval time.Duration

	// MaxPerRun caps deaths handled per tick. This is the cost ceiling: a
	// backlog drains at MaxPerRun per Interval instead of all at once.
	MaxPerRun int

	// MaxAttempts is how many times a death may fail generation before it
	// falls back to the plain embed and stops being retried.
	MaxAttempts int

	// MaxDeathAge is how old a death may be and still be announced. Anything
	// older is marked skipped and never posted.
	//
	// This is the blast radius limiter on the announce queue. Migration 0002
	// seeds pre-existing deaths as skipped so a deploy cannot replay history
	// into Discord, but that only works on a database that already holds the
	// history -- an empty one has nothing to seed, and the first log sync then
	// re-ingests months of deaths that all look unannounced. A window makes the
	// guarantee independent of how the database got into that state.
	MaxDeathAge time.Duration
}

// Enabled reports whether obituary generation should run. Cloud providers
// need a key; Ollama runs locally without one.
func (o Obituary) Enabled() bool {
	return !llm.RequiresAPIKey(o.Provider) || o.APIKey != ""
}

// KeyFor returns the API key for any provider, not just the active one.
func (o Obituary) KeyFor(provider string) string { return o.Keys[provider] }

// IsDevelopment reports whether we're running outside production. Controls the
// Secure flag on the session cookie.
func (c *Config) IsDevelopment() bool { return c.Server.Env == "development" }

// Load reads configuration from the environment, overlaying a git-ignored
// .env file if one exists (real environment variables always win), then
// validates the result.
func Load() (*Config, error) {
	// Missing .env is not an error — production sets real env vars.
	_ = godotenv.Load()

	var errs []error
	str := func(key, fallback string) string {
		if v := os.Getenv(key); v != "" {
			return v
		}
		return fallback
	}
	num := func(key string, fallback int) int {
		v := os.Getenv(key)
		if v == "" {
			return fallback
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %q is not an integer", key, v))
			return fallback
		}
		return n
	}
	dur := func(key string, fallback time.Duration) time.Duration {
		v := os.Getenv(key)
		if v == "" {
			return fallback
		}
		d, err := time.ParseDuration(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %q is not a duration (try 30s, 5m, 1h)", key, v))
			return fallback
		}
		return d
	}
	boolean := func(key string, fallback bool) bool {
		v := os.Getenv(key)
		if v == "" {
			return fallback
		}
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %q is not a boolean (try true/false)", key, v))
			return fallback
		}
		return b
	}

	logTZ := time.UTC
	if name := str("PZ_LOG_TZ", "UTC"); name != "UTC" {
		loc, err := time.LoadLocation(name)
		if err != nil {
			errs = append(errs, fmt.Errorf("PZ_LOG_TZ: %q is not a known timezone", name))
		} else {
			logTZ = loc
		}
	}

	obituaryProvider := strings.ToLower(str("OBITUARY_PROVIDER", llm.ProviderAnthropic))
	obituaryKeys := make(map[string]string, len(llm.Providers()))
	for _, p := range llm.Providers() {
		if env := obituaryKeyEnv(p); env != "" {
			obituaryKeys[p] = str(env, "")
		}
	}

	protocol := strings.ToLower(str("FTP_PROTOCOL", "ftp"))
	// Default the port to the protocol's convention so an SFTP host isn't
	// silently dialed on 21.
	defaultFilePort := 21
	if protocol == "sftp" {
		defaultFilePort = 22
	}

	cfg := &Config{
		Server: Server{
			Port:               str("PORT", "8080"),
			DatabasePath:       str("DATABASE_PATH", "necrolog.db"),
			Env:                str("ENV", "development"),
			DashboardPassword:  str("DASHBOARD_PASSWORD", ""),
			DashboardGuestView: boolean("DASHBOARD_GUEST_VIEW", false),
			PublicBaseURL:      strings.TrimRight(str("PUBLIC_BASE_URL", ""), "/"),
		},
		World: World{
			ExcludedPlayers: splitCSV(str("PZ_EXCLUDED_PLAYERS", "")),
			ID:              str("PZ_WORLD_ID", "default"),
			Name:            str("PZ_WORLD_NAME", "Default World"),
		},
		MovementMap:       boolean("PZ_MOVEMENT_MAP_ENABLED", false),
		ReportMovement:    boolean("PZ_REPORT_MOVEMENT_ENABLED", false),
		RecapPreview:      boolean("PZ_SESSION_RECAP_PREVIEW_ENABLED", false),
		TelemetryRoot:     str("PZ_WORLD_TELEMETRY_ROOT", ""),
		TelemetryFromLogs: boolean("PZ_WORLD_TELEMETRY_FROM_LOGS", false),
		TelemetryMaxAge:   dur("PZ_WORLD_TELEMETRY_MAX_AGE", 5*time.Minute),
		Basemap: Basemap{
			Pyramid: str("PZ_BASEMAP_PYRAMID", ""),
			Worlds:  splitCSV(str("PZ_BASEMAP_WORLDS", "")),
		},
		Prometheus: Prometheus{
			URL: str("PROMETHEUS_URL", ""),
			Job: str("PROMETHEUS_JOB", "pzserver"),
		},
		RCON: RCON{
			Host:         str("RCON_HOST", ""),
			Port:         num("RCON_PORT", 27015),
			Password:     str("RCON_PASSWORD", ""),
			Timeout:      dur("RCON_TIMEOUT", 10*time.Second),
			PollInterval: dur("RCON_POLL_INTERVAL", time.Minute),
		},
		Files: Files{
			Source:         strings.ToLower(str("PZ_LOG_SOURCE", "remote")),
			LocalRoot:      str("PZ_LOCAL_LOG_ROOT", ""),
			Protocol:       protocol,
			Host:           str("FTP_HOST", ""),
			Port:           num("FTP_PORT", defaultFilePort),
			User:           str("FTP_USER", ""),
			Pass:           str("FTP_PASS", ""),
			TLS:            boolean("FTP_TLS", false),
			TLSSkipVerify:  boolean("FTP_TLS_SKIP_VERIFY", false),
			LogDir:         str("PZ_LOG_DIR", "Zomboid/Logs"),
			TimeZone:       logTZ,
			SyncInterval:   dur("LOG_SYNC_INTERVAL", 5*time.Minute),
			VehicleHitLogs: boolean("PZ_VEHICLE_HIT_LOGS", false),

			ArchiveDir:            str("LOG_ARCHIVE_DIR", ""),
			ArchiveExclude:        splitCSV(str("LOG_ARCHIVE_EXCLUDE", "DebugLog-server")),
			ArchiveInterval:       dur("LOG_ARCHIVE_INTERVAL", 6*time.Hour),
			ArchiveImportRoot:     str("PZ_ARCHIVE_IMPORT_ROOT", ""),
			ArchiveImportInterval: dur("PZ_ARCHIVE_IMPORT_INTERVAL", 0),
		},
		Notify: Notify{
			DrainInterval:     dur("NOTIFY_DRAIN_INTERVAL", 30*time.Second),
			EnabledKinds:      splitCSV(str("NOTIFY_ENABLED_KINDS", "")),
			ServerDownAfter:   num("NOTIFY_SERVER_DOWN_AFTER", 3),
			IngestFailedAfter: num("NOTIFY_INGEST_FAILED_AFTER", 3),
			Discord: Discord{
				WebhookURL:     str("DISCORD_WEBHOOK_URL", ""),
				BotChannel:     str("DISCORD_BOT_CHANNEL_ID", ""),
				MentionRole:    str("DISCORD_MENTION_ROLE_ID", ""),
				MaxPerDrain:    num("DISCORD_MAX_PER_DRAIN", 10),
				TestWebhookURL: str("DISCORD_TEST_WEBHOOK_URL", ""),
			},
		},
		Obituary: Obituary{
			Provider: obituaryProvider,
			// Both keys can be set at once so switching providers is a
			// one-variable change rather than a secrets rotation.
			APIKey:          obituaryKeys[obituaryProvider],
			Keys:            obituaryKeys,
			BaseURL:         strings.TrimRight(str("OLLAMA_BASE_URL", llm.DefaultBaseURL(llm.ProviderOllama)), "/"),
			Model:           str("OBITUARY_MODEL", llm.DefaultModel(obituaryProvider)),
			MaxTokens:       num("OBITUARY_MAX_TOKENS", 2048),
			OllamaThink:     boolean("OLLAMA_THINK", false),
			OllamaKeepAlive: str("OLLAMA_KEEP_ALIVE", "10m"),
			OllamaTimeout:   dur("OLLAMA_REQUEST_TIMEOUT", llm.DefaultOllamaRequestTimeout),
			Interval:        dur("OBITUARY_INTERVAL", 30*time.Second),
			MaxPerRun:       num("OBITUARY_MAX_PER_RUN", 5),
			MaxAttempts:     num("OBITUARY_MAX_ATTEMPTS", 3),
			MaxDeathAge:     dur("OBITUARY_MAX_DEATH_AGE", 24*time.Hour),
		},
	}

	botTokenFile := str("DISCORD_BOT_TOKEN_FILE", "")
	if botTokenFile != "" || cfg.Notify.Discord.BotChannel != "" {
		discord := &cfg.Notify.Discord
		switch {
		case discord.WebhookURL != "":
			errs = append(errs, errors.New("configure either DISCORD_WEBHOOK_URL or bot delivery as the default Discord destination"))
		case botTokenFile == "" || discord.BotChannel == "":
			errs = append(errs, errors.New("Discord bot delivery requires DISCORD_BOT_TOKEN_FILE and DISCORD_BOT_CHANNEL_ID"))
		default:
			id, idErr := strconv.ParseUint(discord.BotChannel, 10, 64)
			raw, fileErr := os.ReadFile(botTokenFile)
			token := strings.TrimSpace(string(raw))
			if idErr != nil || id == 0 || strconv.FormatUint(id, 10) != discord.BotChannel {
				errs = append(errs, errors.New("DISCORD_BOT_CHANNEL_ID must be a numeric Discord channel ID"))
			} else if fileErr != nil || len(token) == 0 || len(token) > 512 || strings.ContainsAny(token, " \t\r\n") {
				errs = append(errs, errors.New("DISCORD_BOT_TOKEN_FILE must contain a readable bot token"))
			} else {
				discord.BotToken = token
			}
		}
	}
	cfg.ReportWebhooks = make(map[string]string)
	cfg.DailyObituaries = boolean("PZ_DAILY_OBITUARIES_ENABLED", false)
	cfg.DailyObituaryDiscord = boolean("PZ_DAILY_OBITUARIES_DISCORD", false)
	if webhook := str("PZ_DAILY_OBITUARIES_WEBHOOK_URL", ""); webhook != "" {
		cfg.ReportWebhooks[report.DailyObituaries.NotificationKind()] = webhook
	}
	if cfg.DailyObituaryDiscord && cfg.ReportWebhooks[report.DailyObituaries.NotificationKind()] == "" && !cfg.Notify.Discord.Enabled() {
		errs = append(errs, errors.New("daily obituary delivery requires a digest webhook or a default Discord destination"))
	}
	dailyZone := str("PZ_DAILY_OBITUARIES_TIME_ZONE", "UTC")
	if loc, err := time.LoadLocation(dailyZone); err == nil && dailyZone != "Local" {
		cfg.DailyObituaryZone = loc
	} else {
		errs = append(errs, fmt.Errorf("invalid PZ_DAILY_OBITUARIES_TIME_ZONE %q", dailyZone))
	}
	var reportZone *time.Location
	if name := str("PZ_REPORT_SCHEDULE_TIME_ZONE", ""); name != "" {
		location, err := time.LoadLocation(name)
		if err != nil || name == "Local" {
			errs = append(errs, fmt.Errorf("invalid PZ_REPORT_SCHEDULE_TIME_ZONE %q", name))
		} else {
			reportZone = location
		}
	}
	for _, kind := range report.Kinds {
		prefix := "PZ_REPORT_" + strings.ToUpper(strings.ReplaceAll(string(kind), "-", "_"))
		lookback := 24 * time.Hour
		if kind == report.Weekly {
			lookback *= 7
		}
		opts := report.Options{
			Kind: kind, Interval: dur(prefix+"_INTERVAL", 0), Lookback: dur(prefix+"_LOOKBACK", lookback),
			Persona: str(prefix+"_PERSONA", ""), Model: str(prefix+"_MODEL", ""), MaxTokens: num(prefix+"_MAX_TOKENS", 0),
			Discord:      boolean(prefix+"_DISCORD", false),
			CalendarZone: reportZone, CalendarDelay: dur(prefix+"_SCHEDULE_DELAY", 0),
		}
		firstEnd := str(prefix+"_FIRST_PERIOD_END", "")
		if reportZone == nil {
			if firstEnd != "" || opts.CalendarDelay != 0 {
				errs = append(errs, fmt.Errorf("%s calendar settings require PZ_REPORT_SCHEDULE_TIME_ZONE", prefix))
			}
		} else if opts.Interval > 0 {
			const day = 24 * time.Hour
			if (opts.Interval != day && opts.Interval != 7*day) || opts.Lookback%day != 0 {
				errs = append(errs, fmt.Errorf("%s calendar schedules require a 24h or 168h interval and a whole-day lookback", prefix))
			}
			if opts.CalendarDelay < 0 || opts.CalendarDelay >= day {
				errs = append(errs, fmt.Errorf("%s_SCHEDULE_DELAY must be between zero and 24h", prefix))
			}
			if firstEnd != "" {
				date, err := time.ParseInLocation(time.DateOnly, firstEnd, reportZone)
				if err != nil {
					errs = append(errs, fmt.Errorf("%s_FIRST_PERIOD_END must be YYYY-MM-DD", prefix))
				} else {
					opts.FirstPeriodEnd = date
				}
			}
		}
		if opts.Interval < 0 || opts.Interval > report.MaxWindow || opts.Interval%time.Second != 0 {
			errs = append(errs, fmt.Errorf("%s_INTERVAL must be a whole number of seconds from zero to 31 days", prefix))
		}
		if opts.Lookback <= 0 || opts.Lookback > report.MaxWindow || opts.Lookback%time.Second != 0 {
			errs = append(errs, fmt.Errorf("%s_LOOKBACK must be a positive whole number of seconds up to 31 days", prefix))
		}
		if opts.MaxTokens < 0 || opts.MaxTokens > 16384 || len(opts.Persona) > 1000 {
			errs = append(errs, fmt.Errorf("%s max tokens or persona exceeds the supported range", prefix))
		}
		if webhook := str(prefix+"_WEBHOOK_URL", ""); webhook != "" {
			cfg.ReportWebhooks[kind.NotificationKind()] = webhook
		}
		if opts.Discord && cfg.ReportWebhooks[kind.NotificationKind()] == "" && !cfg.Notify.Discord.Enabled() {
			errs = append(errs, fmt.Errorf("%s_DISCORD requires a report webhook or a default Discord destination", prefix))
		}
		cfg.Reports = append(cfg.Reports, opts)
	}
	errs = append(errs, cfg.validate()...)
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return cfg, nil
}

// validate catches configurations that would start successfully and then fail
// or misbehave at the first tick.
func (c *Config) validate() []error {
	var errs []error
	if c.Server.DashboardGuestView && strings.TrimSpace(c.Server.DashboardPassword) == "" {
		errs = append(errs, errors.New("DASHBOARD_GUEST_VIEW requires DASHBOARD_PASSWORD for admin access"))
	}

	if (c.TelemetryRoot != "" && !filepath.IsAbs(c.TelemetryRoot)) ||
		((c.TelemetryRoot != "" || c.TelemetryFromLogs) && c.TelemetryMaxAge <= 0) {
		errs = append(errs, errors.New("world telemetry requires an absolute root and positive max age"))
	}

	if c.Server.Env != "development" && c.Server.Env != "production" {
		errs = append(errs, fmt.Errorf("ENV: %q must be \"development\" or \"production\"", c.Server.Env))
	}
	if !repository.ValidWorldID(c.World.ID) {
		errs = append(errs, fmt.Errorf(
			"PZ_WORLD_ID: %q must be 1-64 ASCII letters, numbers, dots, underscores, or hyphens",
			c.World.ID))
	}
	if strings.TrimSpace(c.World.Name) == "" || len([]rune(c.World.Name)) > 100 {
		errs = append(errs, errors.New("PZ_WORLD_NAME must be 1-100 characters"))
	}

	// In production, anything relative resolves against the container's working
	// directory, which is a fresh image layer wiped by every deploy. This
	// shipped: DATABASE_PATH was set as a Fly secret (secrets shadow
	// fly.toml [env], silently), so the database lived on ephemeral storage and
	// every deploy destroyed it. Nothing looked wrong, because everything except
	// personas is re-derivable by re-ingesting the logs.
	if c.Server.Env == "production" {
		if !filepath.IsAbs(c.Server.DatabasePath) {
			errs = append(errs, fmt.Errorf(
				"DATABASE_PATH: %q is relative — in production it must be an absolute path on "+
					"the mounted volume (e.g. /data/necrolog.db). A relative path puts the "+
					"database on ephemeral container storage, where every deploy destroys it",
				c.Server.DatabasePath))
		}
		if c.Files.ArchiveEnabled() && !filepath.IsAbs(c.Files.ArchiveDir) {
			errs = append(errs, fmt.Errorf(
				"LOG_ARCHIVE_DIR: %q is relative — in production it must be an absolute path on "+
					"the mounted volume (e.g. /data/log-archive). The archive exists to outlive "+
					"restarts, and on ephemeral storage it is wiped by the deploys it is meant "+
					"to survive while looking healthy the whole time",
				c.Files.ArchiveDir))
		}
	}

	if c.RCON.Enabled() {
		if c.RCON.Password == "" {
			errs = append(errs, errors.New("RCON_PASSWORD is required when RCON_HOST is set"))
		}
		if c.RCON.Port <= 0 || c.RCON.Port > 65535 {
			errs = append(errs, fmt.Errorf("RCON_PORT: %d is not a valid port", c.RCON.Port))
		}
		if c.RCON.Timeout <= 0 {
			errs = append(errs, errors.New("RCON_TIMEOUT must be positive"))
		}
	}

	switch c.Files.Source {
	case "local":
		if !filepath.IsAbs(c.Files.LocalRoot) {
			errs = append(errs, fmt.Errorf("PZ_LOCAL_LOG_ROOT must be an absolute path when PZ_LOG_SOURCE=local"))
		}
		if c.Files.ArchiveDir != "" {
			errs = append(errs, fmt.Errorf("LOG_ARCHIVE_DIR must be empty when PZ_LOG_SOURCE=local"))
		}
	case "remote":
	default:
		errs = append(errs, fmt.Errorf("PZ_LOG_SOURCE: %q must be \"remote\" or \"local\"", c.Files.Source))
	}
	if c.Files.ArchiveImportRoot != "" && !filepath.IsAbs(c.Files.ArchiveImportRoot) {
		errs = append(errs, fmt.Errorf("PZ_ARCHIVE_IMPORT_ROOT must be an absolute path"))
	}
	if c.Files.ArchiveImportInterval < 0 || (c.Files.ArchiveImportRoot == "" && c.Files.ArchiveImportInterval > 0) {
		errs = append(errs, fmt.Errorf("PZ_ARCHIVE_IMPORT_INTERVAL must be nonnegative and requires an archive root when positive"))
	}

	if c.Files.Source == "remote" && c.Files.Enabled() {
		if c.Files.Protocol != "ftp" && c.Files.Protocol != "sftp" {
			errs = append(errs, fmt.Errorf("FTP_PROTOCOL: %q must be \"ftp\" or \"sftp\"", c.Files.Protocol))
		}
		if c.Files.User == "" {
			errs = append(errs, errors.New("FTP_USER is required when FTP_HOST is set"))
		}
		if c.Files.Port <= 0 || c.Files.Port > 65535 {
			errs = append(errs, fmt.Errorf("FTP_PORT: %d is not a valid port", c.Files.Port))
		}
		if c.Files.LogDir == "" {
			errs = append(errs, errors.New("PZ_LOG_DIR must not be empty when FTP_HOST is set"))
		}
	}

	if c.Notify.DrainInterval <= 0 {
		errs = append(errs, errors.New("NOTIFY_DRAIN_INTERVAL must be positive"))
	}
	if c.Notify.ServerDownAfter < 1 {
		errs = append(errs, errors.New("NOTIFY_SERVER_DOWN_AFTER must be at least 1"))
	}
	if c.Notify.IngestFailedAfter < 1 {
		errs = append(errs, errors.New("NOTIFY_INGEST_FAILED_AFTER must be at least 1"))
	}
	if c.Notify.Discord.MaxPerDrain < 1 {
		errs = append(errs, errors.New("DISCORD_MAX_PER_DRAIN must be at least 1"))
	}

	if !slices.Contains(llm.Providers(), c.Obituary.Provider) {
		errs = append(errs, fmt.Errorf(
			"OBITUARY_PROVIDER: %q must be one of %v", c.Obituary.Provider, llm.Providers()))
	}
	// Checked unconditionally, unlike the knobs below: the job announces deaths
	// whether or not it can write them up first, so the age ceiling is load
	// bearing even with no API key set. Zero would skip every death.
	if c.Obituary.MaxDeathAge <= 0 {
		errs = append(errs, errors.New("OBITUARY_MAX_DEATH_AGE must be positive"))
	}
	if c.Obituary.Enabled() {
		// Only checked when a key is present. An unset key means the feature
		// is off, which is a valid configuration -- deaths fall back to the
		// plain embed rather than going unannounced.
		if c.Obituary.Model == "" {
			errs = append(errs, errors.New("OBITUARY_MODEL must not be empty"))
		}
		if c.Obituary.MaxTokens < 1 {
			errs = append(errs, errors.New("OBITUARY_MAX_TOKENS must be at least 1"))
		}
		if c.Obituary.MaxPerRun < 1 {
			errs = append(errs, errors.New("OBITUARY_MAX_PER_RUN must be at least 1"))
		}
		if c.Obituary.MaxAttempts < 1 {
			errs = append(errs, errors.New("OBITUARY_MAX_ATTEMPTS must be at least 1"))
		}
	}

	if c.Server.PublicBaseURL != "" &&
		!strings.HasPrefix(c.Server.PublicBaseURL, "http://") &&
		!strings.HasPrefix(c.Server.PublicBaseURL, "https://") {
		errs = append(errs, fmt.Errorf("PUBLIC_BASE_URL: %q must start with http:// or https://", c.Server.PublicBaseURL))
	}

	return errs
}

// obituaryKeyEnv maps a provider to the environment variable holding its key.
// Each provider keeps its own conventional name so an existing ANTHROPIC_API_KEY
// or XAI_API_KEY in the environment is picked up without renaming.
func obituaryKeyEnv(provider string) string {
	switch provider {
	case llm.ProviderXAI:
		return "XAI_API_KEY"
	case llm.ProviderOllama:
		return ""
	default:
		return "ANTHROPIC_API_KEY"
	}
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
