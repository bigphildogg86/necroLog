package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Dmetrikx/necrolog/internal/api"
	"github.com/Dmetrikx/necrolog/internal/appsettings"
	"github.com/Dmetrikx/necrolog/internal/basemap"
	"github.com/Dmetrikx/necrolog/internal/config"
	"github.com/Dmetrikx/necrolog/internal/ingest"
	"github.com/Dmetrikx/necrolog/internal/ingest/files"
	"github.com/Dmetrikx/necrolog/internal/llm"
	"github.com/Dmetrikx/necrolog/internal/notify"
	"github.com/Dmetrikx/necrolog/internal/notify/discord"
	"github.com/Dmetrikx/necrolog/internal/obituary"
	"github.com/Dmetrikx/necrolog/internal/prometheus"
	"github.com/Dmetrikx/necrolog/internal/rcon"
	"github.com/Dmetrikx/necrolog/internal/report"
	"github.com/Dmetrikx/necrolog/internal/repository"
	"github.com/Dmetrikx/necrolog/internal/scheduler"
	"github.com/Dmetrikx/necrolog/internal/server"
	"github.com/Dmetrikx/necrolog/internal/telemetry"
	"github.com/Dmetrikx/necrolog/internal/version"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelDebug,
	}))
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		slog.Error("invalid configuration", "err", err)
		os.Exit(1)
	}
	metrics, err := prometheus.New(cfg.Prometheus.URL, cfg.Prometheus.Job)
	if err != nil {
		slog.Error("invalid Prometheus configuration", "err", err)
		os.Exit(1)
	}
	slog.Info("starting necrolog", "version", version.String(), "env", cfg.Server.Env)

	// ── Database ─────────────────────────────────────────────────────────────
	// Log the resolved absolute path, not the configured one. "necrolog.db" and
	// "/data/necrolog.db" look equally fine in config but differ by whether the
	// data survives a deploy, and answering "where is the database" from the
	// logs is much cheaper than an SSH session into the machine.
	dbPath, err := filepath.Abs(cfg.Server.DatabasePath)
	if err != nil {
		slog.Error("failed to resolve database path", "path", cfg.Server.DatabasePath, "err", err)
		os.Exit(1)
	}
	slog.Info("opening database", "path", dbPath)

	db, err := repository.Open(cfg.Server.DatabasePath)
	if err != nil {
		slog.Error("failed to open database", "err", err)
		os.Exit(1)
	}
	defer db.Close()

	if err := repository.Migrate(db, logger); err != nil {
		slog.Error("failed to run migrations", "err", err)
		os.Exit(1)
	}
	if err := repository.ConfigureWorld(context.Background(), db, cfg.World.ID, cfg.World.Name); err != nil {
		slog.Error("failed to configure world", "world", cfg.World.ID, "err", err)
		os.Exit(1)
	}
	ollamaDefaultModel := llm.DefaultModel(llm.ProviderOllama)
	if cfg.Obituary.Provider == llm.ProviderOllama {
		ollamaDefaultModel = cfg.Obituary.Model
	}
	ollamaSettings, err := appsettings.NewOllamaStore(context.Background(), db, appsettings.OllamaConfig{
		Model: ollamaDefaultModel, MaxTokens: cfg.Obituary.MaxTokens,
		Timeout: cfg.Obituary.OllamaTimeout, Think: cfg.Obituary.OllamaThink,
		KeepAlive: cfg.Obituary.OllamaKeepAlive,
	})
	if err != nil {
		slog.Error("failed to load Ollama settings", "err", err)
		os.Exit(1)
	}

	// ── Background jobs ──────────────────────────────────────────────────────
	// bgCtx outlives every HTTP request and is cancelled only on shutdown, so
	// an in-flight ingest finishes rather than being torn down mid-transaction.
	bgCtx, stopBackground := context.WithCancel(context.Background())
	defer stopBackground()

	jobs := scheduler.NewRegistry(logger)

	// ── Notifications ────────────────────────────────────────────────────────
	// The outbox is constructed before any producer so nothing can be enqueued
	// into a nil queue. discord.New returns nil when unconfigured, and the
	// dispatcher drops nil sinks — an unconfigured channel is not an error.
	outbox := notify.NewOutbox(db, cfg.Notify.EnabledKinds)
	prodSink := discord.New(discord.Config{
		WebhookURL:  cfg.Notify.Discord.WebhookURL,
		BotToken:    cfg.Notify.Discord.BotToken,
		BotChannel:  cfg.Notify.Discord.BotChannel,
		MentionRole: cfg.Notify.Discord.MentionRole,
		BaseURL:     cfg.Server.PublicBaseURL,
	})

	// The test webhook is built here but deliberately NOT registered with the
	// dispatcher. A sink receives every notification, so registering it would
	// mirror all live traffic into the dev channel. Only the admin page's test
	// harness posts to it, and only on request.
	testSink := discord.New(discord.Config{
		WebhookURL: cfg.Notify.Discord.TestWebhookURL,
		BaseURL:    cfg.Server.PublicBaseURL,
	})

	reportRoutes := make(map[string]*discord.Sink, len(cfg.ReportWebhooks))
	for kind, webhook := range cfg.ReportWebhooks {
		reportRoutes[kind] = discord.New(discord.Config{WebhookURL: webhook, BaseURL: cfg.Server.PublicBaseURL})
	}
	dispatcher := notify.NewDispatcher(outbox, logger, discord.WithRoutes(prodSink, reportRoutes))
	if sinks := dispatcher.SinkNames(); len(sinks) == 0 {
		slog.Warn("no notification sinks configured — events are recorded but not delivered")
	} else {
		slog.Info("notification sinks configured", "sinks", sinks)
	}
	jobs.Register("notify-drain", cfg.Notify.DrainInterval, dispatcher.Drain)

	// ── Ingest ───────────────────────────────────────────────────────────────
	for i, name := range cfg.World.ExcludedPlayers {
		cfg.World.ExcludedPlayers[i] = ingest.PlayerID(name)
	}
	if err := repository.ConfigureExcludedPlayers(context.Background(), db, cfg.World.ExcludedPlayers); err != nil {
		slog.Error("configure excluded players", "err", err)
		os.Exit(1)
	}
	store := ingest.NewStore(db, outbox, cfg.World.ExcludedPlayers...)

	if cfg.RCON.Enabled() {
		poller := ingest.NewRCONPoller(
			rcon.New(cfg.RCON.Addr(), cfg.RCON.Password, cfg.RCON.Timeout),
			store, cfg.Notify.ServerDownAfter, logger,
		)
		jobs.Register("rcon-poll", cfg.RCON.PollInterval, poller.Poll)
	} else {
		slog.Warn("RCON polling disabled: RCON_HOST not set")
	}

	if cfg.Files.Enabled() {
		var source files.Source
		logDir := cfg.Files.LogDir
		switch {
		case cfg.Files.Source == "local":
			source = files.NewLocalSource(cfg.Files.LocalRoot)
			logDir = "."
			slog.Info("local log ingestion enabled", "root", cfg.Files.LocalRoot)
		case cfg.Files.Protocol == "sftp":
			source = files.NewSFTPSource(cfg.Files.Host, cfg.Files.Port, cfg.Files.User, cfg.Files.Pass)
		default:
			source = files.NewFTPSource(cfg.Files.Host, cfg.Files.Port, cfg.Files.User, cfg.Files.Pass,
				cfg.Files.TLS, cfg.Files.TLSSkipVerify)
		}
		syncer := ingest.NewLogSyncer(
			source, logDir, cfg.Files.TimeZone, store, cfg.Notify.IngestFailedAfter, logger,
		)
		syncer.VehicleHitLogs = cfg.Files.VehicleHitLogs
		jobs.Register("log-sync", cfg.Files.SyncInterval, syncer.Sync)

		// The archive shares the connection but not the schedule: it transfers
		// whole files rather than parsed deltas, so it runs far less often.
		if cfg.Files.ArchiveEnabled() {
			archiver := ingest.NewArchiver(
				source, cfg.Files.LogDir, cfg.Files.ArchiveDir,
				cfg.Files.ArchiveExclude, store, logger,
			)
			jobs.Register("log-archive", cfg.Files.ArchiveInterval, archiver.Archive)
		} else if cfg.Files.Source == "remote" {
			slog.Warn("log archiving disabled: LOG_ARCHIVE_DIR not set — " +
				"log history is lost at every game server restart")
		}
	} else {
		slog.Warn("log ingest disabled: FTP_HOST not set")
	}
	if cfg.Files.ArchiveImportRoot != "" {
		importer := ingest.NewArchiveImporter(cfg.Files.ArchiveImportRoot, cfg.Files.TimeZone, store)
		jobs.Register("archive-import", cfg.Files.ArchiveImportInterval, importer.Run)
	}

	// ── Obituaries ───────────────────────────────────────────────────────────
	// This job announces deaths, whether or not it can write them up first.
	// It is registered unconditionally: with no API key it falls back to the
	// plain embed, which is exactly what necroLog did before obituaries
	// existed. Registering it only when enabled would mean an unset key
	// silently stops deaths being announced at all.
	providerFor := func(name string) (llm.Provider, error) {
		if name == llm.ProviderOllama {
			return llm.NewReloading(name, func() llm.Config {
				s, _ := ollamaSettings.Get()
				return llm.Config{
					Provider: name, BaseURL: cfg.Obituary.BaseURL, Model: s.Model,
					MaxTokens: s.MaxTokens, OllamaThink: s.Think,
					OllamaKeepAlive: s.KeepAlive, OllamaTimeout: s.Timeout,
				}
			}), nil
		}
		model := llm.DefaultModel(name)
		if name == cfg.Obituary.Provider {
			model = cfg.Obituary.Model
		}
		return llm.New(llm.Config{
			Provider: name, APIKey: cfg.Obituary.KeyFor(name),
			Model: model, MaxTokens: cfg.Obituary.MaxTokens,
		})
	}
	provider, err := providerFor(cfg.Obituary.Provider)
	if err != nil {
		slog.Error("invalid obituary provider", "err", err)
		os.Exit(1)
	}
	generator := obituary.NewGenerator(provider)
	if generator.Enabled() {
		effectiveOllama, _ := ollamaSettings.Get()
		model := cfg.Obituary.Model
		if cfg.Obituary.Provider == llm.ProviderOllama {
			model = effectiveOllama.Model
		}
		slog.Info("obituary generation enabled",
			"provider", cfg.Obituary.Provider, "model", model)
	} else {
		slog.Warn("obituary generation disabled: no API key for provider " +
			cfg.Obituary.Provider + " — deaths get the plain embed")
	}

	obituaryJob := obituary.NewJob(db, outbox, generator, obituary.Options{
		MaxPerRun:   cfg.Obituary.MaxPerRun,
		MaxAttempts: cfg.Obituary.MaxAttempts,
		MaxDeathAge: cfg.Obituary.MaxDeathAge,
	}, logger)
	jobs.Register("obituary-generate", cfg.Obituary.Interval, obituaryJob.Run)

	reportProvider, err := providerFor(llm.ProviderOllama)
	if err != nil {
		slog.Error("invalid report provider", "err", err)
		os.Exit(1)
	}
	var worldTelemetry *telemetry.Source
	if cfg.TelemetryRoot != "" {
		worldTelemetry, err = telemetry.Open(cfg.TelemetryRoot, cfg.TelemetryMaxAge)
		if err != nil {
			slog.Error("open configured world telemetry directory", "err", err)
			os.Exit(1)
		}
		defer worldTelemetry.Close()
	}
	if cfg.TelemetryFromLogs {
		worldTelemetry = telemetry.WithLog(worldTelemetry, db, cfg.TelemetryMaxAge)
	}
	var reportMovement report.MovementSource
	if cfg.ReportMovement && metrics != nil {
		reportMovement = metrics
	}
	reportService := report.New(db, reportProvider, worldTelemetry, reportMovement)
	if cfg.DailyObituaries {
		var published report.Published
		if cfg.DailyObituaryDiscord {
			published = report.Delivery(outbox, cfg.Server.PublicBaseURL)
		}
		jobs.Register("daily-obituaries", time.Minute, func(ctx context.Context) error {
			return reportService.RunDailyObituaries(ctx, time.Now(), cfg.DailyObituaryZone, published)
		})
	}
	for _, opts := range cfg.Reports {
		if opts.Interval > 0 {
			var published report.Published
			if opts.Discord {
				published = report.Delivery(outbox, cfg.Server.PublicBaseURL)
			}
			jobs.Register("report-"+string(opts.Kind), min(opts.Interval, time.Minute), func(ctx context.Context) error {
				return reportService.Run(ctx, opts, time.Now(), published)
			})
		}
	}

	jobs.Start(bgCtx)

	// ── Auth ──────────────────────────────────────────────────────────────────
	if cfg.Server.DashboardPassword == "" {
		slog.Warn("DASHBOARD_PASSWORD is not set — the dashboard is publicly readable")
	}
	authCfg := api.AuthConfig{
		Password:   cfg.Server.DashboardPassword,
		Production: !cfg.IsDevelopment(),
		GuestView:  cfg.Server.DashboardGuestView,
	}
	sessions := api.NewSessionStore()
	authHandler := api.NewAuthHandler(authCfg, sessions)
	opsHandler := api.NewOpsHandler(bgCtx, jobs)
	dashboard := api.NewDashboardHandler(db, cfg.World.ID)
	personas := api.NewPersonaHandler(db)
	ollamaSettingsHandler := api.NewOllamaSettingsHandler(ollamaSettings)
	worldsHandler := api.NewWorldHandler(db, api.WorldFeatures{
		MovementMap: cfg.MovementMap, RecapPreview: cfg.RecapPreview, Telemetry: worldTelemetry != nil,
	})
	var telemetryHandler *api.TelemetryHandler
	if worldTelemetry != nil {
		telemetryHandler = api.NewTelemetryHandler(dashboard, worldTelemetry)
	}
	var recap *api.RecapHandler
	if cfg.RecapPreview {
		recap = api.NewRecapHandler(dashboard, reportService, cfg.Reports, logger)
	}
	var movement *api.MovementHandler
	if cfg.MovementMap {
		pyramid, err := basemap.Open(cfg.Basemap.Pyramid, cfg.Basemap.Worlds)
		if err != nil {
			slog.Error("invalid map tile configuration", "err", err)
			os.Exit(1)
		}
		if pyramid != nil {
			defer pyramid.Close()
		}
		movement = api.NewMovementHandler(db, dashboard, metrics, pyramid, logger)
	}
	testing := api.NewTestHandler(api.TestDeps{
		DB:                 db,
		Generator:          generator,
		ProdSink:           prodSink,
		TestSink:           testSink,
		ConfiguredProvider: cfg.Obituary.Provider,
		ProviderFor:        providerFor,
	})

	// ── HTTP Server ───────────────────────────────────────────────────────────
	router := server.NewRouter(server.Deps{
		Auth:           authCfg,
		Sessions:       sessions,
		AuthHandler:    authHandler,
		OpsHandler:     opsHandler,
		Dashboard:      dashboard,
		Personas:       personas,
		Testing:        testing,
		OllamaSettings: ollamaSettingsHandler,
		Worlds:         worldsHandler,
		Metrics:        api.NewMetricsHandler(dashboard, metrics, logger),
		Movement:       movement,
		Recap:          recap,
		Telemetry:      telemetryHandler,
	})
	srv := server.New(":"+cfg.Server.Port, router)

	// Graceful shutdown on SIGINT / SIGTERM
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		if err := srv.Start(); err != nil {
			slog.Error("server error", "err", err)
			os.Exit(1)
		}
	}()

	<-quit
	slog.Info("shutting down")

	// Stop accepting requests first, then let background work wind down.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("shutdown error", "err", err)
	}
	stopBackground()
}
