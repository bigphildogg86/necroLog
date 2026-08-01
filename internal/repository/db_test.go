package repository

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func openTemp(t *testing.T) *sql.DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestMigrate_FreshDatabase(t *testing.T) {
	db := openTemp(t)

	if err := Migrate(db, nil); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	// Every table the app depends on must exist after a single migrate.
	for _, table := range []string{
		"events", "players", "sessions", "deaths", "skill_levels", "skill_events",
		"server_pings", "ingest_files", "ingest_runs", "notifications",
	} {
		var name string
		err := db.QueryRow(
			`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table,
		).Scan(&name)
		if err != nil {
			t.Errorf("table %q missing after migrate: %v", table, err)
		}
	}
}

func TestMigrate_IsIdempotent(t *testing.T) {
	db := openTemp(t)

	if err := Migrate(db, nil); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}

	var before int
	if err := db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&before); err != nil {
		t.Fatalf("count migrations: %v", err)
	}

	if err := Migrate(db, nil); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}

	var after int
	if err := db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&after); err != nil {
		t.Fatalf("count migrations: %v", err)
	}
	if before != after {
		t.Errorf("re-running Migrate changed applied count: %d -> %d", before, after)
	}
	if before == 0 {
		t.Error("no migrations were recorded")
	}
}

func TestMigrate_RejectsModifiedMigration(t *testing.T) {
	db := openTemp(t)

	if err := Migrate(db, nil); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	// Simulate someone editing an already-applied migration file.
	if _, err := db.Exec(
		`UPDATE schema_migrations SET checksum = 'deadbeefdeadbeef' WHERE version = 1`,
	); err != nil {
		t.Fatalf("tamper: %v", err)
	}

	if err := Migrate(db, nil); err == nil {
		t.Fatal("expected Migrate to reject a modified migration, got nil")
	}
}

func TestMigrate_ForeignKeysEnforced(t *testing.T) {
	db := openTemp(t)
	if err := Migrate(db, nil); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	// A session for a player that doesn't exist must be rejected — this is
	// what keeps ingest from silently orphaning rows.
	_, err := db.Exec(
		`INSERT INTO sessions (player_id, started_at) VALUES ('ghost', 1)`,
	)
	if err == nil {
		t.Fatal("expected foreign key violation, insert succeeded")
	}
}

func TestMigrate_EventsAreIdempotent(t *testing.T) {
	db := openTemp(t)
	if err := Migrate(db, nil); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	insert := func() (int64, error) {
		res, err := db.Exec(
			`INSERT OR IGNORE INTO events (ts, kind, actor, source, source_ref)
			 VALUES (1, 'player.death', 'bob', 'logs', 'x_user.txt:42')`)
		if err != nil {
			return 0, err
		}
		return res.RowsAffected()
	}

	if n, err := insert(); err != nil || n != 1 {
		t.Fatalf("first insert: rows=%d err=%v", n, err)
	}
	// Re-ingesting the same log line must be a no-op, not a duplicate.
	if n, err := insert(); err != nil || n != 0 {
		t.Fatalf("duplicate insert: rows=%d err=%v (want 0 rows)", n, err)
	}
}
