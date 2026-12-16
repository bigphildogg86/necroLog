-- Stable world identity and world-scoped keys. Existing rows are assigned to
-- the legacy seed; startup replaces that seed with the configured world.
CREATE TABLE worlds (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    legacy_seed INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL DEFAULT 0
);
INSERT INTO worlds (id, name, legacy_seed) VALUES ('default', 'Default World', 1);
CREATE TABLE active_world (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    world_id TEXT NOT NULL REFERENCES worlds(id) ON UPDATE CASCADE
);
INSERT INTO active_world (singleton, world_id) VALUES (1, 'default');

CREATE TABLE events_world (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    world_id TEXT NOT NULL DEFAULT 'default' REFERENCES worlds(id) ON UPDATE CASCADE,
    ts INTEGER NOT NULL, kind TEXT NOT NULL, actor TEXT NOT NULL DEFAULT '',
    payload TEXT NOT NULL DEFAULT '{}', source TEXT NOT NULL, source_ref TEXT NOT NULL,
    UNIQUE (world_id, source, source_ref)
);
INSERT INTO events_world (id, world_id, ts, kind, actor, payload, source, source_ref)
SELECT id, 'default', ts, kind, actor, payload, source, source_ref FROM events;

CREATE TABLE players_world (
    world_id TEXT NOT NULL DEFAULT 'default' REFERENCES worlds(id) ON UPDATE CASCADE,
    id TEXT NOT NULL, display_name TEXT NOT NULL, steam_id TEXT NOT NULL DEFAULT '',
    first_seen_at INTEGER NOT NULL, last_seen_at INTEGER NOT NULL,
    total_playtime_ms INTEGER NOT NULL DEFAULT 0, session_count INTEGER NOT NULL DEFAULT 0,
    death_count INTEGER NOT NULL DEFAULT 0, online INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (world_id, id)
);
INSERT INTO players_world
SELECT 'default', id, display_name, steam_id, first_seen_at, last_seen_at,
       total_playtime_ms, session_count, death_count, online FROM players;

CREATE TABLE sessions_world (
    id INTEGER PRIMARY KEY AUTOINCREMENT, world_id TEXT NOT NULL DEFAULT 'default',
    player_id TEXT NOT NULL, started_at INTEGER NOT NULL, ended_at INTEGER,
    duration_ms INTEGER, end_reason TEXT NOT NULL DEFAULT '',
    FOREIGN KEY (world_id, player_id) REFERENCES players_world(world_id, id) ON DELETE CASCADE ON UPDATE CASCADE,
    UNIQUE (world_id, player_id, started_at)
);
INSERT INTO sessions_world
SELECT id, 'default', player_id, started_at, ended_at, duration_ms, end_reason FROM sessions;

CREATE TABLE deaths_world (
    id INTEGER PRIMARY KEY AUTOINCREMENT, world_id TEXT NOT NULL DEFAULT 'default',
    player_id TEXT NOT NULL, died_at INTEGER NOT NULL, cause TEXT NOT NULL DEFAULT '',
    killer TEXT NOT NULL DEFAULT '', is_pvp INTEGER NOT NULL DEFAULT 0,
    x REAL, y REAL, z REAL, survived_ms INTEGER, hours_alive REAL,
    FOREIGN KEY (world_id, player_id) REFERENCES players_world(world_id, id) ON DELETE CASCADE ON UPDATE CASCADE,
    UNIQUE (world_id, player_id, died_at), UNIQUE (world_id, id)
);
INSERT INTO deaths_world
SELECT id, 'default', player_id, died_at, cause, killer, is_pvp, x, y, z, survived_ms, hours_alive FROM deaths;

CREATE TABLE skill_levels_world (
    world_id TEXT NOT NULL DEFAULT 'default', player_id TEXT NOT NULL,
    perk TEXT NOT NULL, level INTEGER NOT NULL, updated_at INTEGER NOT NULL,
    FOREIGN KEY (world_id, player_id) REFERENCES players_world(world_id, id) ON DELETE CASCADE ON UPDATE CASCADE,
    PRIMARY KEY (world_id, player_id, perk)
);
INSERT INTO skill_levels_world
SELECT 'default', player_id, perk, level, updated_at FROM skill_levels;

CREATE TABLE skill_events_world (
    id INTEGER PRIMARY KEY AUTOINCREMENT, world_id TEXT NOT NULL DEFAULT 'default',
    player_id TEXT NOT NULL, perk TEXT NOT NULL, level INTEGER NOT NULL, ts INTEGER NOT NULL,
    FOREIGN KEY (world_id, player_id) REFERENCES players_world(world_id, id) ON DELETE CASCADE ON UPDATE CASCADE,
    UNIQUE (world_id, player_id, perk, level, ts)
);
INSERT INTO skill_events_world
SELECT id, 'default', player_id, perk, level, ts FROM skill_events;

CREATE TABLE server_pings_world (
    world_id TEXT NOT NULL DEFAULT 'default' REFERENCES worlds(id) ON UPDATE CASCADE,
    ts INTEGER NOT NULL, online INTEGER NOT NULL, player_count INTEGER NOT NULL DEFAULT 0,
    latency_ms INTEGER, error TEXT NOT NULL DEFAULT '', PRIMARY KEY (world_id, ts)
);
INSERT INTO server_pings_world
SELECT 'default', ts, online, player_count, latency_ms, error FROM server_pings;

CREATE TABLE ingest_files_world (
    world_id TEXT NOT NULL DEFAULT 'default' REFERENCES worlds(id) ON UPDATE CASCADE,
    name TEXT NOT NULL, family TEXT NOT NULL, size INTEGER NOT NULL DEFAULT 0,
    byte_offset INTEGER NOT NULL DEFAULT 0, first_seen_at INTEGER NOT NULL,
    last_read_at INTEGER NOT NULL, PRIMARY KEY (world_id, name)
);
INSERT INTO ingest_files_world
SELECT 'default', name, family, size, byte_offset, first_seen_at, last_read_at FROM ingest_files;

CREATE TABLE ingest_runs_world (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    world_id TEXT NOT NULL DEFAULT 'default' REFERENCES worlds(id) ON UPDATE CASCADE,
    source TEXT NOT NULL, trigger_source TEXT NOT NULL, started_at INTEGER NOT NULL,
    finished_at INTEGER, status TEXT NOT NULL, error TEXT NOT NULL DEFAULT '',
    events_ingested INTEGER NOT NULL DEFAULT 0
);
INSERT INTO ingest_runs_world
SELECT id, 'default', source, trigger_source, started_at, finished_at, status, error, events_ingested FROM ingest_runs;

CREATE TABLE notifications_world (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    world_id TEXT NOT NULL DEFAULT 'default' REFERENCES worlds(id) ON UPDATE CASCADE,
    kind TEXT NOT NULL, dedupe_key TEXT NOT NULL, level TEXT NOT NULL DEFAULT 'info',
    payload TEXT NOT NULL, created_at INTEGER NOT NULL, occurred_at INTEGER NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending', attempts INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '', delivered_at INTEGER,
    UNIQUE (world_id, dedupe_key)
);
INSERT INTO notifications_world
SELECT id, 'default', kind, dedupe_key, level, payload, created_at, occurred_at,
       status, attempts, last_error, delivered_at FROM notifications;

CREATE TABLE obituaries_world (
    world_id TEXT NOT NULL DEFAULT 'default' REFERENCES worlds(id) ON UPDATE CASCADE,
    death_id INTEGER NOT NULL, persona_id INTEGER REFERENCES personas(id) ON DELETE SET NULL,
    status TEXT NOT NULL DEFAULT 'pending', body TEXT NOT NULL DEFAULT '',
    provider TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '',
    attempts INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, generated_at INTEGER,
    title TEXT NOT NULL DEFAULT '',
    FOREIGN KEY (world_id, death_id) REFERENCES deaths_world(world_id, id) ON DELETE CASCADE ON UPDATE CASCADE,
    PRIMARY KEY (world_id, death_id)
);
INSERT INTO obituaries_world
SELECT 'default', death_id, persona_id, status, body, provider, model,
       attempts, last_error, created_at, generated_at, title FROM obituaries;

DROP TABLE obituaries;
DROP TABLE skill_events;
DROP TABLE skill_levels;
DROP TABLE sessions;
DROP TABLE deaths;
DROP TABLE players;
DROP TABLE events;
DROP TABLE server_pings;
DROP TABLE ingest_files;
DROP TABLE ingest_runs;
DROP TABLE notifications;

ALTER TABLE events_world RENAME TO events;
ALTER TABLE players_world RENAME TO players;
ALTER TABLE sessions_world RENAME TO sessions;
ALTER TABLE deaths_world RENAME TO deaths;
ALTER TABLE skill_levels_world RENAME TO skill_levels;
ALTER TABLE skill_events_world RENAME TO skill_events;
ALTER TABLE server_pings_world RENAME TO server_pings;
ALTER TABLE ingest_files_world RENAME TO ingest_files;
ALTER TABLE ingest_runs_world RENAME TO ingest_runs;
ALTER TABLE notifications_world RENAME TO notifications;
ALTER TABLE obituaries_world RENAME TO obituaries;

CREATE INDEX idx_events_world_ts ON events (world_id, ts DESC);
CREATE INDEX idx_events_world_kind_ts ON events (world_id, kind, ts DESC);
CREATE INDEX idx_events_world_actor_ts ON events (world_id, actor, ts DESC);
CREATE INDEX idx_players_world_last_seen ON players (world_id, last_seen_at DESC);
CREATE INDEX idx_sessions_world_player ON sessions (world_id, player_id, started_at DESC);
CREATE INDEX idx_sessions_world_open ON sessions (world_id, ended_at) WHERE ended_at IS NULL;
CREATE INDEX idx_deaths_world_died_at ON deaths (world_id, died_at DESC);
CREATE INDEX idx_deaths_world_player ON deaths (world_id, player_id, died_at DESC);
CREATE INDEX idx_skill_events_world_player ON skill_events (world_id, player_id, ts DESC);
CREATE INDEX idx_ingest_runs_world_started ON ingest_runs (world_id, started_at DESC);
CREATE INDEX idx_notifications_world_pending ON notifications (world_id, created_at) WHERE status = 'pending';
CREATE INDEX idx_obituaries_world_status ON obituaries (world_id, status, created_at);
