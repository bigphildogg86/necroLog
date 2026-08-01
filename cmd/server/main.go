package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"__MODULE_PATH__/internal/api"
	"__MODULE_PATH__/internal/config"
	"__MODULE_PATH__/internal/item"
	"__MODULE_PATH__/internal/repository"
	sqlitedb "__MODULE_PATH__/internal/repository/sqlite"
	"__MODULE_PATH__/internal/server"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelDebug,
	}))
	slog.SetDefault(logger)

	cfg := config.Load()

	// ── Database ─────────────────────────────────────────────────────────────
	db, err := repository.Open(cfg.DatabasePath)
	if err != nil {
		slog.Error("failed to open database", "err", err)
		os.Exit(1)
	}
	defer db.Close()

	if err := repository.Migrate(db); err != nil {
		slog.Error("failed to run migrations", "err", err)
		os.Exit(1)
	}

	// ── Repositories & Services ───────────────────────────────────────────────
	itemRepo := sqlitedb.NewItemRepository(db)
	itemSvc := item.NewService(itemRepo)
	itemHandler := api.NewItemHandler(itemSvc)

	// ── Auth ──────────────────────────────────────────────────────────────────
	authCfg := api.AuthConfig{Password: cfg.DashboardPassword, Production: !cfg.IsDevelopment()}
	sessions := api.NewSessionStore()
	authHandler := api.NewAuthHandler(authCfg, sessions)

	// ── HTTP Server ───────────────────────────────────────────────────────────
	router := server.NewRouter(server.Deps{
		Auth:        authCfg,
		Sessions:    sessions,
		AuthHandler: authHandler,
		ItemHandler: itemHandler,
	})
	srv := server.New(":"+cfg.Port, router)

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
	if err := srv.Shutdown(context.Background()); err != nil {
		slog.Error("shutdown error", "err", err)
	}
}
