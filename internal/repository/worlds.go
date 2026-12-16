package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ValidWorldID validates an operator or archive world identifier.
func ValidWorldID(id string) bool {
	if len(id) < 1 || len(id) > 64 || id == "." || id == ".." {
		return false
	}
	for _, r := range id {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') &&
			(r < '0' || r > '9') && r != '.' && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

// ConfigureWorld ensures the configured world exists. The first call after
// the world migration renames its legacy seed, which cascades existing rows to
// the operator's configured identity. Later world changes add identities and
// never relabel historical facts.
func ConfigureWorld(ctx context.Context, db *sql.DB, id, name string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("configure world: begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	now := time.Now().UnixMilli()
	var legacyID, previousWorld string
	var switching bool
	err = tx.QueryRowContext(ctx,
		`SELECT id FROM worlds WHERE legacy_seed = 1 LIMIT 1`).Scan(&legacyID)
	switch {
	case err == nil:
		var exists int
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM worlds WHERE id = ? AND id != ?`, id, legacyID).Scan(&exists); err != nil {
			return fmt.Errorf("configure world: check identity: %w", err)
		}
		if exists != 0 {
			return fmt.Errorf("configure world: %q already exists while legacy rows remain", id)
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE worlds SET id = ?, name = ?, legacy_seed = 0, created_at = ?
			WHERE id = ?`, id, name, now, legacyID); err != nil {
			return fmt.Errorf("configure world: assign legacy rows: %w", err)
		}
	case errors.Is(err, sql.ErrNoRows):
		if err := tx.QueryRowContext(ctx,
			`SELECT world_id FROM active_world WHERE singleton = 1`).Scan(&previousWorld); err != nil {
			return fmt.Errorf("configure world: read active identity: %w", err)
		}
		switching = previousWorld != id
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO worlds (id, name, legacy_seed, created_at) VALUES (?, ?, 0, ?)
			ON CONFLICT(id) DO UPDATE SET name = excluded.name`,
			id, name, now); err != nil {
			return fmt.Errorf("configure world: ensure identity: %w", err)
		}
	default:
		return fmt.Errorf("configure world: read legacy seed: %w", err)
	}
	if switching {
		if _, err := tx.ExecContext(ctx, `
			UPDATE sessions
			SET ended_at = ?, duration_ms = ? - started_at, end_reason = 'world-switch'
			WHERE world_id = ? AND ended_at IS NULL AND archive_log = ''`, now, now, previousWorld); err != nil {
			return fmt.Errorf("configure world: close prior sessions: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE players SET
				session_count = (SELECT COUNT(*) FROM sessions s WHERE s.world_id = players.world_id AND s.player_id = players.id),
				total_playtime_ms = (SELECT COALESCE(SUM(s.duration_ms), 0) FROM sessions s WHERE s.world_id = players.world_id AND s.player_id = players.id),
				death_count = (SELECT COUNT(*) FROM deaths d WHERE d.world_id = players.world_id AND d.player_id = players.id),
				online = 0
			WHERE world_id = ?`, previousWorld); err != nil {
			return fmt.Errorf("configure world: settle prior players: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO active_world (singleton, world_id) VALUES (1, ?)
		ON CONFLICT(singleton) DO UPDATE SET world_id = excluded.world_id`, id); err != nil {
		return fmt.Errorf("configure world: activate identity: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("configure world: commit: %w", err)
	}
	return nil
}
