package config

import (
	"os"
)

type Config struct {
	Port         string
	DatabasePath string
	Env          string

	// DashboardPassword gates the API behind a single shared password
	// (see internal/api/auth.go). Empty disables auth entirely, which is
	// the default for local development. Set via `fly secrets set
	// DASHBOARD_PASSWORD=...` in production — never in fly.toml [env].
	DashboardPassword string
}

func Load() *Config {
	return &Config{
		Port:         getEnv("PORT", "8080"),
		DatabasePath: getEnv("DATABASE_PATH", "__PROJECT_NAME__.db"),
		Env:          getEnv("ENV", "development"),

		DashboardPassword: getEnv("DASHBOARD_PASSWORD", ""),
	}
}

func (c *Config) IsDevelopment() bool {
	return c.Env == "development"
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
