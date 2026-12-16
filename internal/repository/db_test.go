package repository

import (
	"context"
	"database/sql"
	"path/filepath"
	"sync"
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
		"worlds", "events", "players", "sessions", "deaths", "skill_levels", "skill_events",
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

func TestMigrate_WorldScopedIdentityAndDedupe(t *testing.T) {
	db := openTemp(t)
	if err := Migrate(db, nil); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO worlds (id, name) VALUES ('other', 'Other World')`); err != nil {
		t.Fatal(err)
	}
	for _, world := range []string{"default", "other"} {
		if _, err := db.Exec(`
			INSERT INTO players (world_id, id, display_name, first_seen_at, last_seen_at)
			VALUES (?, 'same-player', 'Same Player', 1, 1)`, world); err != nil {
			t.Fatalf("insert player in %s: %v", world, err)
		}
		if _, err := db.Exec(`
			INSERT INTO events (world_id, ts, kind, source, source_ref)
			VALUES (?, 1, 'player.join', 'logs', 'same.txt:1')`, world); err != nil {
			t.Fatalf("insert event in %s: %v", world, err)
		}
	}
	if _, err := db.Exec(`
		INSERT INTO sessions (world_id, player_id, started_at)
		VALUES ('other', 'same-player', 1)`); err != nil {
		t.Fatalf("world-local player foreign key rejected: %v", err)
	}
}

func TestMigrate_RejectsCrossWorldPlayerReference(t *testing.T) {
	db := openTemp(t)
	if err := Migrate(db, nil); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO worlds (id, name) VALUES ('other', 'Other World')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		INSERT INTO players (world_id, id, display_name, first_seen_at, last_seen_at)
		VALUES ('default', 'only-default', 'Only Default', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		INSERT INTO sessions (world_id, player_id, started_at)
		VALUES ('other', 'only-default', 1)`); err == nil {
		t.Fatal("cross-world session insert succeeded")
	}
}

func TestConfigureWorld_ReassignsLegacyRowsOnce(t *testing.T) {
	db := openTemp(t)
	if err := Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		INSERT INTO players (id, display_name, first_seen_at, last_seen_at)
		VALUES ('legacy-player', 'Legacy Player', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := ConfigureWorld(context.Background(), db, "rosewood-42", "Rosewood Build 42"); err != nil {
		t.Fatal(err)
	}
	var worldID string
	if err := db.QueryRow(`SELECT world_id FROM players WHERE id = 'legacy-player'`).Scan(&worldID); err != nil {
		t.Fatal(err)
	}
	if worldID != "rosewood-42" {
		t.Fatalf("legacy player world = %q", worldID)
	}
	if err := ConfigureWorld(context.Background(), db, "muldraugh-42", "Muldraugh Build 42"); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT world_id FROM players WHERE id = 'legacy-player'`).Scan(&worldID); err != nil {
		t.Fatal(err)
	}
	if worldID != "rosewood-42" {
		t.Fatalf("existing player moved when active world changed: %q", worldID)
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

// TestOpen_PragmasApplyToEveryPooledConnection is the regression test for a
// bug that made foreign keys silently unenforced in production.
//
// The pragmas used to be set with db.Exec, which runs on one pooled
// connection. foreign_keys and busy_timeout are per-connection, so every
// other connection database/sql opened under load ran with SQLite's defaults.
// A single-connection test could never see it — the pool has to be forced
// open concurrently.
func TestOpen_PragmasApplyToEveryPooledConnection(t *testing.T) {
	db := openTemp(t)

	const conns = 8
	db.SetMaxOpenConns(conns)

	var wg sync.WaitGroup
	results := make([]string, conns)
	start := make(chan struct{})

	for i := range conns {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c, err := db.Conn(context.Background())
			if err != nil {
				results[i] = "conn error: " + err.Error()
				return
			}
			defer c.Close()

			<-start // hold every connection at once so the pool must grow

			var fk, journal, busy string
			if err := c.QueryRowContext(context.Background(), `PRAGMA foreign_keys`).Scan(&fk); err != nil {
				results[i] = "scan error: " + err.Error()
				return
			}
			c.QueryRowContext(context.Background(), `PRAGMA journal_mode`).Scan(&journal) //nolint:errcheck
			c.QueryRowContext(context.Background(), `PRAGMA busy_timeout`).Scan(&busy)    //nolint:errcheck
			results[i] = fk + "/" + journal + "/" + busy
		}(i)
	}
	close(start)
	wg.Wait()

	for i, got := range results {
		if got != "1/wal/5000" {
			t.Errorf("connection %d has pragmas %q, want \"1/wal/5000\"", i, got)
		}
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
