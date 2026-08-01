-- necroLog initial schema.
--
-- Every timestamp column is INTEGER epoch milliseconds, never DATETIME/TEXT.
-- SQLite drops column type affinity through aggregates like MAX(), which
-- forces the caller to type-switch on `any` and guess at a layout. Integers
-- survive that intact.

-- events is the append-only spine. Every ingested fact lands here first;
-- everything else in this schema is a projection that can be rebuilt from it.
--
-- (source, source_ref) is the idempotency key: re-reading a log file or
-- re-polling RCON inserts nothing new. source_ref is the log file name plus
-- byte offset for file events, or a synthetic key for RCON-derived ones.
CREATE TABLE IF NOT EXISTS events (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    ts         INTEGER NOT NULL,
    kind       TEXT    NOT NULL,
    actor      TEXT    NOT NULL DEFAULT '',
    payload    TEXT    NOT NULL DEFAULT '{}',
    source     TEXT    NOT NULL,
    source_ref TEXT    NOT NULL,
    UNIQUE (source, source_ref)
);
CREATE INDEX IF NOT EXISTS idx_events_ts ON events (ts DESC);
CREATE INDEX IF NOT EXISTS idx_events_kind_ts ON events (kind, ts DESC);
CREATE INDEX IF NOT EXISTS idx_events_actor_ts ON events (actor, ts DESC);

-- players is keyed by the stable identity the server logs use (Steam ID when
-- available, otherwise username). display_name is the last name observed.
CREATE TABLE IF NOT EXISTS players (
    id               TEXT    PRIMARY KEY,
    display_name     TEXT    NOT NULL,
    steam_id         TEXT    NOT NULL DEFAULT '',
    first_seen_at    INTEGER NOT NULL,
    last_seen_at     INTEGER NOT NULL,
    total_playtime_ms INTEGER NOT NULL DEFAULT 0,
    session_count    INTEGER NOT NULL DEFAULT 0,
    death_count      INTEGER NOT NULL DEFAULT 0,
    online           INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_players_last_seen ON players (last_seen_at DESC);

-- sessions: one row per connect. ended_at NULL means still connected (or the
-- disconnect line has not been ingested yet).
CREATE TABLE IF NOT EXISTS sessions (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    player_id   TEXT    NOT NULL REFERENCES players (id) ON DELETE CASCADE,
    started_at  INTEGER NOT NULL,
    ended_at    INTEGER,
    duration_ms INTEGER,
    end_reason  TEXT    NOT NULL DEFAULT '',
    UNIQUE (player_id, started_at)
);
CREATE INDEX IF NOT EXISTS idx_sessions_player ON sessions (player_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_open ON sessions (ended_at) WHERE ended_at IS NULL;

-- deaths is the necroLog proper.
CREATE TABLE IF NOT EXISTS deaths (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    player_id   TEXT    NOT NULL REFERENCES players (id) ON DELETE CASCADE,
    died_at     INTEGER NOT NULL,
    cause       TEXT    NOT NULL DEFAULT '',
    killer      TEXT    NOT NULL DEFAULT '',
    is_pvp      INTEGER NOT NULL DEFAULT 0,
    x           REAL,
    y           REAL,
    z           REAL,
    survived_ms INTEGER,
    hours_alive REAL,
    UNIQUE (player_id, died_at)
);
CREATE INDEX IF NOT EXISTS idx_deaths_died_at ON deaths (died_at DESC);
CREATE INDEX IF NOT EXISTS idx_deaths_player ON deaths (player_id, died_at DESC);

-- skill_levels is the current-level projection; skill_events is the timeline
-- it was built from. Keeping both means a progression chart never has to be
-- reconstructed from the raw event log.
CREATE TABLE IF NOT EXISTS skill_levels (
    player_id  TEXT    NOT NULL REFERENCES players (id) ON DELETE CASCADE,
    perk       TEXT    NOT NULL,
    level      INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (player_id, perk)
);

CREATE TABLE IF NOT EXISTS skill_events (
    id        INTEGER PRIMARY KEY AUTOINCREMENT,
    player_id TEXT    NOT NULL REFERENCES players (id) ON DELETE CASCADE,
    perk      TEXT    NOT NULL,
    level     INTEGER NOT NULL,
    ts        INTEGER NOT NULL,
    UNIQUE (player_id, perk, level, ts)
);
CREATE INDEX IF NOT EXISTS idx_skill_events_player ON skill_events (player_id, ts DESC);

-- server_pings is the uptime timeseries behind the dashboard's status strip.
-- A failed RCON dial is a real data point (online = 0), not just a log line.
CREATE TABLE IF NOT EXISTS server_pings (
    ts           INTEGER PRIMARY KEY,
    online       INTEGER NOT NULL,
    player_count INTEGER NOT NULL DEFAULT 0,
    latency_ms   INTEGER,
    error        TEXT    NOT NULL DEFAULT ''
);

-- ingest_files is the resume checkpoint for log tailing. Project Zomboid
-- rotates logs by prefixing a restart timestamp onto the filename, so a new
-- name is simply a new file starting at offset 0 — no inode tracking needed.
CREATE TABLE IF NOT EXISTS ingest_files (
    name          TEXT    PRIMARY KEY,
    family        TEXT    NOT NULL,
    size          INTEGER NOT NULL DEFAULT 0,
    -- Named byte_offset, not offset: OFFSET is a SQLite keyword and every
    -- reference to it would need quoting.
    byte_offset   INTEGER NOT NULL DEFAULT 0,
    first_seen_at INTEGER NOT NULL,
    last_read_at  INTEGER NOT NULL
);

-- ingest_runs is the operational history shown on the admin page.
CREATE TABLE IF NOT EXISTS ingest_runs (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    source           TEXT    NOT NULL,
    trigger_source   TEXT    NOT NULL,
    started_at       INTEGER NOT NULL,
    finished_at      INTEGER,
    status           TEXT    NOT NULL,
    error            TEXT    NOT NULL DEFAULT '',
    events_ingested  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_ingest_runs_started ON ingest_runs (started_at DESC);

-- notifications is a delivery outbox, not a log. Rows are written inside the
-- same transaction as the ingest that produced them and drained by a separate
-- job, so a crash or deploy between "fact recorded" and "alert sent" loses
-- nothing and never double-posts.
--
-- dedupe_key is the whole safety mechanism: it must identify the real-world
-- occurrence, not the moment we noticed it. "server.down:<outage-start-ms>"
-- is correct; "server.down:<now>" would re-alert on every poll.
CREATE TABLE IF NOT EXISTS notifications (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    kind        TEXT    NOT NULL,
    dedupe_key  TEXT    NOT NULL UNIQUE,
    level       TEXT    NOT NULL DEFAULT 'info',
    payload     TEXT    NOT NULL,
    created_at  INTEGER NOT NULL,
    occurred_at INTEGER NOT NULL,
    status      TEXT    NOT NULL DEFAULT 'pending',
    attempts    INTEGER NOT NULL DEFAULT 0,
    last_error  TEXT    NOT NULL DEFAULT '',
    delivered_at INTEGER
);
CREATE INDEX IF NOT EXISTS idx_notifications_pending
    ON notifications (created_at) WHERE status = 'pending';
