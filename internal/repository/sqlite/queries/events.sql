-- Event store and ingest bookkeeping.
-- NB: keep these comments ASCII. sqlc miscomputes edit offsets when a query
-- comment contains multi-byte runes and silently corrupts the generated SQL.

-- name: InsertEvent :execrows
-- OR IGNORE against the (source, source_ref) unique index is what makes
-- re-reading a log file a no-op. The row count tells the caller whether this
-- was genuinely new.
INSERT OR IGNORE INTO events (world_id, ts, kind, actor, payload, source, source_ref)
VALUES (COALESCE(CAST(sqlc.narg(target_world) AS TEXT), (SELECT world_id FROM active_world WHERE singleton = 1)),
        sqlc.arg(ts), sqlc.arg(kind), sqlc.arg(actor), sqlc.arg(payload), sqlc.arg(source), sqlc.arg(source_ref));

-- name: ListEvents :many
SELECT id, world_id, ts, kind, actor, payload, source, source_ref
FROM events
WHERE kind != 'survivor.injuries' AND actor NOT IN (SELECT player_id FROM excluded_players) AND world_id = (SELECT world_id FROM active_world WHERE singleton = 1)
ORDER BY ts DESC, id DESC
LIMIT ? OFFSET ?;

-- name: ListEventsByKind :many
SELECT id, world_id, ts, kind, actor, payload, source, source_ref
FROM events
WHERE kind != 'survivor.injuries' AND actor NOT IN (SELECT player_id FROM excluded_players) AND world_id = (SELECT world_id FROM active_world WHERE singleton = 1) AND kind = ?
ORDER BY ts DESC, id DESC
LIMIT ? OFFSET ?;

-- name: CountEvents :one
SELECT COUNT(*) FROM events
WHERE kind != 'survivor.injuries' AND actor NOT IN (SELECT player_id FROM excluded_players) AND world_id = (SELECT world_id FROM active_world WHERE singleton = 1);

-- name: ListEventsForWorld :many
SELECT id, world_id, ts, kind, actor, payload, source, source_ref
FROM events WHERE kind != 'survivor.injuries' AND actor NOT IN (SELECT player_id FROM excluded_players) AND world_id = sqlc.arg(requested_world_id)
ORDER BY ts DESC, id DESC
LIMIT sqlc.arg(limit) OFFSET sqlc.arg(offset);

-- name: ListEventsByKindForWorld :many
SELECT id, world_id, ts, kind, actor, payload, source, source_ref
FROM events
WHERE kind != 'survivor.injuries' AND actor NOT IN (SELECT player_id FROM excluded_players) AND world_id = sqlc.arg(requested_world_id) AND kind = sqlc.arg(kind)
ORDER BY ts DESC, id DESC
LIMIT sqlc.arg(limit) OFFSET sqlc.arg(offset);

-- name: CountEventsForWorld :one
SELECT COUNT(*) FROM events WHERE kind != 'survivor.injuries' AND actor NOT IN (SELECT player_id FROM excluded_players) AND world_id = ?;

-- name: GetIngestFile :one
SELECT world_id, name, family, size, byte_offset, first_seen_at, last_read_at
FROM ingest_files
WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1) AND name = ?;

-- name: UpsertIngestFile :exec
INSERT INTO ingest_files (world_id, name, family, size, byte_offset, first_seen_at, last_read_at)
VALUES ((SELECT world_id FROM active_world WHERE singleton = 1), ?, ?, ?, ?, ?, ?)
ON CONFLICT (world_id, name) DO UPDATE SET
    size         = excluded.size,
    byte_offset  = excluded.byte_offset,
    last_read_at = excluded.last_read_at;

-- name: ListIngestFiles :many
SELECT world_id, name, family, size, byte_offset, first_seen_at, last_read_at
FROM ingest_files
WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1)
ORDER BY name;

-- name: StartIngestRun :one
INSERT INTO ingest_runs (world_id, source, trigger_source, started_at, status)
VALUES ((SELECT world_id FROM active_world WHERE singleton = 1), ?, ?, ?, 'running')
RETURNING id;

-- name: FinishIngestRun :exec
UPDATE ingest_runs
SET finished_at = ?, status = ?, error = ?, events_ingested = ?
WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1) AND id = ?;

-- name: ListIngestRuns :many
SELECT id, world_id, source, trigger_source, started_at, finished_at, status, error, events_ingested
FROM ingest_runs
WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1)
ORDER BY started_at DESC
LIMIT ?;

-- name: ListIngestRunsForWorld :many
SELECT id, world_id, source, trigger_source, started_at, finished_at, status, error, events_ingested
FROM ingest_runs WHERE world_id = sqlc.arg(requested_world_id)
ORDER BY started_at DESC LIMIT sqlc.arg(limit);

-- name: ListIngestRunsBySource :many
-- The "have the last N runs all failed" check has to be per-source. Taking the
-- last N rows across every source and skipping the ones that do not match
-- silently shrinks the window: with three jobs writing here, a single failed
-- log-sync can be the only log-sync row in the last 3 and read as a sustained
-- outage.
SELECT id, world_id, source, trigger_source, started_at, finished_at, status, error, events_ingested
FROM ingest_runs
WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1) AND source = ?
ORDER BY started_at DESC
LIMIT ?;
