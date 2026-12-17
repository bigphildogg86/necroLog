package repository

import (
	"context"
	"database/sql"
	"fmt"
)

// ConfigureExcludedPlayers replaces the display and ingestion policy without
// modifying previously recorded gameplay.
func ConfigureExcludedPlayers(ctx context.Context, db *sql.DB, ids []string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM excluded_players"); err != nil {
		return err
	}
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO excluded_players (player_id) VALUES (?)", id); err != nil {
			return fmt.Errorf("exclude player %q: %w", id, err)
		}
	}
	return tx.Commit()
}
