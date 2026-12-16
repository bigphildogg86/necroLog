package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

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

	var legacyID string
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
			WHERE id = ?`, id, name, time.Now().UnixMilli(), legacyID); err != nil {
			return fmt.Errorf("configure world: assign legacy rows: %w", err)
		}
	case errors.Is(err, sql.ErrNoRows):
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO worlds (id, name, legacy_seed, created_at) VALUES (?, ?, 0, ?)
			ON CONFLICT(id) DO UPDATE SET name = excluded.name`,
			id, name, time.Now().UnixMilli()); err != nil {
			return fmt.Errorf("configure world: ensure identity: %w", err)
		}
	default:
		return fmt.Errorf("configure world: read legacy seed: %w", err)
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
