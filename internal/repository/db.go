package repository

import (
	"database/sql"
	_ "embed"
	"fmt"

	_ "modernc.org/sqlite"
)

//go:embed sqlite/schema.sql
var schema string

// Open opens the SQLite database at the given path and applies the schema.
func Open(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}

	// Enable WAL mode and foreign key support.
	if _, err = db.Exec(`PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON;`); err != nil {
		return nil, fmt.Errorf("db pragmas: %w", err)
	}

	return db, nil
}

// Migrate applies the embedded schema DDL and any incremental migrations.
func Migrate(db *sql.DB) error {
	if _, err := db.Exec(schema); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}

	// Example: additive migration pattern for existing databases. Schema.sql
	// alone only handles CREATE TABLE for fresh databases — a column added to
	// an already-provisioned table needs an idempotent ALTER TABLE here too.
	//
	// _, err := db.Exec(`ALTER TABLE items ADD COLUMN priority INTEGER NOT NULL DEFAULT 0`)
	// if err != nil && !strings.Contains(err.Error(), "duplicate column") {
	// 	return fmt.Errorf("migrate priority: %w", err)
	// }

	return nil
}
