// Package appsettings stores authenticated, non-secret runtime overrides.
package appsettings

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	keyModel     = "ollama.model"
	keyMaxTokens = "ollama.max_tokens"
	keyTimeout   = "ollama.timeout"
	keyThink     = "ollama.think"
	keyKeepAlive = "ollama.keep_alive"

	// MaxOllamaTimeout bounds dashboard overrides so interactive previews can
	// keep their handler and transport deadlines beyond provider work.
	MaxOllamaTimeout = 10 * time.Minute
)

var ollamaKeys = []string{keyModel, keyMaxTokens, keyTimeout, keyThink, keyKeepAlive}

// OllamaConfig contains only safe, non-secret provider behavior. The endpoint
// remains deployment configuration so the dashboard cannot turn the server
// into an authenticated SSRF proxy.
type OllamaConfig struct {
	Model     string        `json:"model"`
	MaxTokens int           `json:"max_tokens"`
	Timeout   time.Duration `json:"-"`
	Think     bool          `json:"think"`
	KeepAlive string        `json:"keep_alive"`
}

// OllamaStore holds the effective settings in memory and persists overrides.
type OllamaStore struct {
	db       *sql.DB
	defaults OllamaConfig

	writeMu    sync.Mutex
	mu         sync.RWMutex
	current    OllamaConfig
	overridden bool
}

func NewOllamaStore(ctx context.Context, db *sql.DB, defaults OllamaConfig) (*OllamaStore, error) {
	// Do not tighten the legacy environment rules here. Disabled cloud
	// deployments may carry generation values that are irrelevant until edited.
	s := &OllamaStore{db: db, defaults: defaults, current: defaults}
	rows, err := db.QueryContext(ctx,
		`SELECT key, value FROM app_settings WHERE key LIKE 'ollama.%'`)
	if err != nil {
		return nil, fmt.Errorf("load ollama settings: %w", err)
	}
	defer rows.Close()
	values := map[string]string{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, fmt.Errorf("scan ollama settings: %w", err)
		}
		values[key] = value
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read ollama settings: %w", err)
	}
	if len(values) == 0 {
		return s, nil
	}
	loaded, err := decodeOllama(defaults, values)
	if err != nil {
		return nil, fmt.Errorf("stored ollama settings: %w", err)
	}
	s.current, s.overridden = loaded, true
	return s, nil
}

func (s *OllamaStore) Get() (OllamaConfig, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current, s.overridden
}

func (s *OllamaStore) Defaults() OllamaConfig { return s.defaults }

func (s *OllamaStore) Update(ctx context.Context, cfg OllamaConfig) error {
	cfg.Model = strings.TrimSpace(cfg.Model)
	cfg.KeepAlive = strings.TrimSpace(cfg.KeepAlive)
	if err := validateOllama(cfg); err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	values := map[string]string{
		keyModel: cfg.Model, keyMaxTokens: strconv.Itoa(cfg.MaxTokens),
		keyTimeout: cfg.Timeout.String(), keyThink: strconv.FormatBool(cfg.Think),
		keyKeepAlive: cfg.KeepAlive,
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	now := time.Now().UnixMilli()
	for _, key := range ollamaKeys {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO app_settings (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			key, values[key], now); err != nil {
			return fmt.Errorf("save %s: %w", key, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.mu.Lock()
	s.current, s.overridden = cfg, true
	s.mu.Unlock()
	return nil
}

func (s *OllamaStore) Reset(ctx context.Context) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM app_settings WHERE key LIKE 'ollama.%'`); err != nil {
		return fmt.Errorf("reset ollama settings: %w", err)
	}
	s.mu.Lock()
	s.current, s.overridden = s.defaults, false
	s.mu.Unlock()
	return nil
}

func decodeOllama(defaults OllamaConfig, values map[string]string) (OllamaConfig, error) {
	cfg := defaults
	if v, ok := values[keyModel]; ok {
		cfg.Model = v
	}
	if v, ok := values[keyKeepAlive]; ok {
		cfg.KeepAlive = v
	}
	if v, ok := values[keyMaxTokens]; ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			return cfg, fmt.Errorf("max_tokens: %w", err)
		}
		cfg.MaxTokens = n
	}
	if v, ok := values[keyTimeout]; ok {
		d, err := time.ParseDuration(v)
		if err != nil {
			return cfg, fmt.Errorf("timeout: %w", err)
		}
		cfg.Timeout = d
	}
	if v, ok := values[keyThink]; ok {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return cfg, fmt.Errorf("think: %w", err)
		}
		cfg.Think = b
	}
	return cfg, validateOllama(cfg)
}

func validateOllama(cfg OllamaConfig) error {
	if cfg.Model == "" || len(cfg.Model) > 200 || strings.ContainsAny(cfg.Model, "\r\n\x00") {
		return fmt.Errorf("model must be 1-200 characters on one line")
	}
	if cfg.MaxTokens < 1 {
		return fmt.Errorf("max_tokens must be at least 1")
	}
	if cfg.Timeout < 10*time.Second || cfg.Timeout > MaxOllamaTimeout {
		return fmt.Errorf("timeout must be between 10s and %s", MaxOllamaTimeout)
	}
	if cfg.KeepAlive != "-1" && cfg.KeepAlive != "0" {
		d, err := time.ParseDuration(cfg.KeepAlive)
		if err != nil || d <= 0 {
			return fmt.Errorf("keep_alive must be a positive duration, 0, or -1")
		}
	}
	return nil
}
