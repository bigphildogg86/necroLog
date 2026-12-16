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
	"github.com/Dmetrikx/necrolog/internal/config"
	"github.com/Dmetrikx/necrolog/internal/ingest"
	"github.com/Dmetrikx/necrolog/internal/ingest/files"
	"github.com/Dmetrikx/necrolog/internal/llm"
	"github.com/Dmetrikx/necrolog/internal/notify"
	"github.com/Dmetrikx/necrolog/internal/notify/discord"
	"github.com/Dmetrikx/necrolog/internal/obituary"
	"github.com/Dmetrikx/necrolog/internal/rcon"
	"github.com/Dmetrikx/necrolog/internal/repository"
	"github.com/Dmetrikx/necrolog/internal/scheduler"
	"github.com/Dmetrikx/necrolog/internal/server"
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

	dispatcher := notify.NewDispatcher(outbox, logger, prodSink)
	if sinks := dispatcher.SinkNames(); len(sinks) == 0 {
		slog.Warn("no notification sinks configured — events are recorded but not delivered")
	} else {
		slog.Info("notification sinks configured", "sinks", sinks)
	}
	jobs.Register("notify-drain", cfg.Notify.DrainInterval, dispatcher.Drain)

	// ── Ingest ───────────────────────────────────────────────────────────────
	store := ingest.NewStore(db, outbox)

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
		if cfg.Files.Protocol == "sftp" {
			source = files.NewSFTPSource(cfg.Files.Host, cfg.Files.Port, cfg.Files.User, cfg.Files.Pass)
		} else {
			source = files.NewFTPSource(cfg.Files.Host, cfg.Files.Port, cfg.Files.User, cfg.Files.Pass,
				cfg.Files.TLS, cfg.Files.TLSSkipVerify)
		}
		syncer := ingest.NewLogSyncer(
			source, cfg.Files.LogDir, cfg.Files.TimeZone, store, cfg.Notify.IngestFailedAfter, logger,
		)
		jobs.Register("log-sync", cfg.Files.SyncInterval, syncer.Sync)

		// The archive shares the connection but not the schedule: it transfers
		// whole files rather than parsed deltas, so it runs far less often.
		if cfg.Files.ArchiveDir != "" {
			archiver := ingest.NewArchiver(
				source, cfg.Files.LogDir, cfg.Files.ArchiveDir,
				cfg.Files.ArchiveExclude, store, logger,
			)
			jobs.Register("log-archive", cfg.Files.ArchiveInterval, archiver.Archive)
		} else {
			slog.Warn("log archiving disabled: LOG_ARCHIVE_DIR not set — " +
				"log history is lost at every game server restart")
		}
	} else {
		slog.Warn("log ingest disabled: FTP_HOST not set")
	}

	// ── Obituaries ───────────────────────────────────────────────────────────
	// This job announces deaths, whether or not it can write them up first.
	// It is registered unconditionally: with no API key it falls back to the
	// plain embed, which is exactly what necroLog did before obituaries
	// existed. Registering it only when enabled would mean an unset key
	// silently stops deaths being announced at all.
	provider, err := llm.New(llm.Config{
		Provider:        cfg.Obituary.Provider,
		APIKey:          cfg.Obituary.APIKey,
		BaseURL:         cfg.Obituary.BaseURL,
		Model:           cfg.Obituary.Model,
		MaxTokens:       cfg.Obituary.MaxTokens,
		OllamaThink:     cfg.Obituary.OllamaThink,
		OllamaKeepAlive: cfg.Obituary.OllamaKeepAlive,
		OllamaTimeout:   cfg.Obituary.OllamaTimeout,
	})
	if err != nil {
		slog.Error("invalid obituary provider", "err", err)
		os.Exit(1)
	}
	generator := obituary.NewGenerator(provider)
	if generator.Enabled() {
		slog.Info("obituary generation enabled",
			"provider", cfg.Obituary.Provider, "model", cfg.Obituary.Model)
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

	jobs.Start(bgCtx)

	// ── Auth ──────────────────────────────────────────────────────────────────
	if cfg.Server.DashboardPassword == "" {
		slog.Warn("DASHBOARD_PASSWORD is not set — the dashboard is publicly readable")
	}
	authCfg := api.AuthConfig{
		Password:   cfg.Server.DashboardPassword,
		Production: !cfg.IsDevelopment(),
	}
	sessions := api.NewSessionStore()
	authHandler := api.NewAuthHandler(authCfg, sessions)
	opsHandler := api.NewOpsHandler(bgCtx, jobs)
	dashboard := api.NewDashboardHandler(db)
	personas := api.NewPersonaHandler(db)
	testing := api.NewTestHandler(api.TestDeps{
		DB:                 db,
		Generator:          generator,
		ProdSink:           prodSink,
		TestSink:           testSink,
		ConfiguredProvider: cfg.Obituary.Provider,
		ProviderFor: func(name string) (llm.Provider, error) {
			return llm.New(llm.Config{
				Provider:        name,
				APIKey:          cfg.Obituary.KeyFor(name),
				BaseURL:         cfg.Obituary.BaseURL,
				MaxTokens:       cfg.Obituary.MaxTokens,
				OllamaThink:     cfg.Obituary.OllamaThink,
				OllamaKeepAlive: cfg.Obituary.OllamaKeepAlive,
				OllamaTimeout:   cfg.Obituary.OllamaTimeout,
			})
		},
	})

	// ── HTTP Server ───────────────────────────────────────────────────────────
	router := server.NewRouter(server.Deps{
		Auth:        authCfg,
		Sessions:    sessions,
		AuthHandler: authHandler,
		OpsHandler:  opsHandler,
		Dashboard:   dashboard,
		Personas:    personas,
		Testing:     testing,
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
