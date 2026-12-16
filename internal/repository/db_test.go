package repository

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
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

func TestMigrate_WorldIdentityFromEveryPriorSchemaVersion(t *testing.T) {
	available, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	for priorVersion := 1; priorVersion < 5; priorVersion++ {
		t.Run(fmt.Sprintf("v%d", priorVersion), func(t *testing.T) {
			db := openTemp(t)
			if _, err := db.Exec(`
				CREATE TABLE schema_migrations (
					version INTEGER PRIMARY KEY,
					name TEXT NOT NULL,
					checksum TEXT NOT NULL,
					applied_at INTEGER NOT NULL
				)`); err != nil {
				t.Fatal(err)
			}
			for _, migration := range available {
				if migration.version > priorVersion {
					break
				}
				if err := applyMigration(db, migration); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := db.Exec(`
				INSERT INTO players (id, display_name, first_seen_at, last_seen_at)
				VALUES ('legacy-player', 'Legacy Player', 1, 2)`); err != nil {
				t.Fatal(err)
			}
			fixtures := []string{
				`INSERT INTO events (ts, kind, actor, payload, source, source_ref) VALUES (1, 'player.join', 'legacy-player', '{"ok":true}', 'logs', 'user.txt:1')`,
				`INSERT INTO sessions (player_id, started_at, ended_at, duration_ms) VALUES ('legacy-player', 1, 2, 1)`,
				`INSERT INTO deaths (id, player_id, died_at, cause) VALUES (7, 'legacy-player', 2, 'zombie')`,
				`INSERT INTO skill_levels (player_id, perk, level, updated_at) VALUES ('legacy-player', 'Axe', 2, 2)`,
				`INSERT INTO skill_events (player_id, perk, level, ts) VALUES ('legacy-player', 'Axe', 2, 2)`,
				`INSERT INTO server_pings (ts, online, player_count) VALUES (2, 1, 1)`,
				`INSERT INTO ingest_files (name, family, size, byte_offset, first_seen_at, last_read_at) VALUES ('user.txt', 'user', 20, 10, 1, 2)`,
				`INSERT INTO ingest_runs (source, trigger_source, started_at, status) VALUES ('logs', 'test', 1, 'done')`,
				`INSERT INTO notifications (kind, dedupe_key, payload, created_at, occurred_at, status) VALUES ('player.death', 'death:7', '{}', 2, 2, 'delivered')`,
			}
			for _, statement := range fixtures {
				if _, err := db.Exec(statement); err != nil {
					t.Fatal(err)
				}
			}
			if priorVersion >= 2 {
				if _, err := db.Exec(`
					INSERT INTO obituaries (death_id, status, body, created_at)
					VALUES (7, 'generated', 'Legacy obituary', 2)`); err != nil {
					t.Fatal(err)
				}
			}

			if err := Migrate(db, nil); err != nil {
				t.Fatal(err)
			}
			var worldID string
			if err := db.QueryRow(`SELECT world_id FROM players WHERE id = 'legacy-player'`).Scan(&worldID); err != nil {
				t.Fatal(err)
			}
			if worldID != "default" {
				t.Fatalf("legacy player world = %q", worldID)
			}
			for _, table := range []string{
				"events", "sessions", "deaths", "skill_levels", "skill_events",
				"server_pings", "ingest_files", "ingest_runs", "notifications", "obituaries",
			} {
				var count int
				if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table + ` WHERE world_id = 'default'`).Scan(&count); err != nil {
					t.Fatalf("count %s: %v", table, err)
				}
				if count != 1 {
					t.Fatalf("%s rows in default world = %d, want 1", table, count)
				}
			}
			var actor, payload, sourceRef string
			if err := db.QueryRow(`SELECT actor, payload, source_ref FROM events`).Scan(&actor, &payload, &sourceRef); err != nil {
				t.Fatal(err)
			}
			if actor != "legacy-player" || payload != `{"ok":true}` || sourceRef != "user.txt:1" {
				t.Fatalf("event values = %q %q %q", actor, payload, sourceRef)
			}
			var playerID, cause string
			var diedAt, duration, byteOffset int64
			if err := db.QueryRow(`SELECT player_id, died_at, cause FROM deaths`).Scan(&playerID, &diedAt, &cause); err != nil {
				t.Fatal(err)
			}
			if playerID != "legacy-player" || diedAt != 2 || cause != "zombie" {
				t.Fatalf("death values = %q %d %q", playerID, diedAt, cause)
			}
			if err := db.QueryRow(`SELECT duration_ms FROM sessions`).Scan(&duration); err != nil || duration != 1 {
				t.Fatalf("session duration = %d, err = %v", duration, err)
			}
			if err := db.QueryRow(`SELECT byte_offset FROM ingest_files`).Scan(&byteOffset); err != nil || byteOffset != 10 {
				t.Fatalf("ingest offset = %d, err = %v", byteOffset, err)
			}
			var dedupeKey, notificationStatus, obituaryBody, obituaryStatus string
			if err := db.QueryRow(`SELECT dedupe_key, status FROM notifications`).Scan(&dedupeKey, &notificationStatus); err != nil {
				t.Fatal(err)
			}
			if dedupeKey != "death:7" || notificationStatus != "delivered" {
				t.Fatalf("notification values = %q %q", dedupeKey, notificationStatus)
			}
			if err := db.QueryRow(`SELECT body, status FROM obituaries`).Scan(&obituaryBody, &obituaryStatus); err != nil {
				t.Fatal(err)
			}
			if priorVersion >= 2 && (obituaryBody != "Legacy obituary" || obituaryStatus != "generated") {
				t.Fatalf("obituary values = %q %q", obituaryBody, obituaryStatus)
			}

			if err := ConfigureWorld(context.Background(), db, "rosewood", "Rosewood"); err != nil {
				t.Fatal(err)
			}
			for _, table := range []string{
				"events", "players", "sessions", "deaths", "skill_levels", "skill_events",
				"server_pings", "ingest_files", "ingest_runs", "notifications", "obituaries",
			} {
				var count int
				if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table + ` WHERE world_id = 'rosewood'`).Scan(&count); err != nil {
					t.Fatalf("count reassigned %s: %v", table, err)
				}
				if count != 1 {
					t.Fatalf("%s rows in configured world = %d, want 1", table, count)
				}
			}
			rows, err := db.Query(`PRAGMA foreign_key_check`)
			if err != nil {
				t.Fatal(err)
			}
			if rows.Next() {
				rows.Close()
				t.Fatal("foreign key violation after configured-world cascade")
			}
			if err := rows.Close(); err != nil {
				t.Fatal(err)
			}
		})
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

func TestConfigureWorld_SettlesPriorWorldSessions(t *testing.T) {
	db := openTemp(t)
	if err := Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	if err := ConfigureWorld(context.Background(), db, "rosewood", "Rosewood"); err != nil {
		t.Fatal(err)
	}
	startedAt := time.Now().Add(-time.Hour).UnixMilli()
	if _, err := db.Exec(`
		INSERT INTO players (world_id, id, display_name, first_seen_at, last_seen_at, online)
		VALUES ('rosewood', 'bob', 'Bob', ?, ?, 1)`, startedAt, startedAt); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		INSERT INTO sessions (world_id, player_id, started_at)
		VALUES ('rosewood', 'bob', ?)`, startedAt); err != nil {
		t.Fatal(err)
	}

	if err := ConfigureWorld(context.Background(), db, "muldraugh", "Muldraugh"); err != nil {
		t.Fatal(err)
	}
	var endedAt, duration int64
	var reason string
	if err := db.QueryRow(`
		SELECT ended_at, duration_ms, end_reason FROM sessions
		WHERE world_id = 'rosewood' AND player_id = 'bob'`).Scan(&endedAt, &duration, &reason); err != nil {
		t.Fatal(err)
	}
	if endedAt <= startedAt || duration <= 0 || reason != "world-switch" {
		t.Fatalf("settled session = ended %d duration %d reason %q", endedAt, duration, reason)
	}
	var online, playtime int64
	if err := db.QueryRow(`SELECT online, total_playtime_ms FROM players WHERE world_id = 'rosewood' AND id = 'bob'`).Scan(&online, &playtime); err != nil {
		t.Fatal(err)
	}
	if online != 0 || playtime != duration {
		t.Fatalf("prior player = online %d playtime %d, want 0/%d", online, playtime, duration)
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
