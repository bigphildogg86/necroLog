-- Event store and ingest bookkeeping.
-- NB: keep these comments ASCII. sqlc miscomputes edit offsets when a query
-- comment contains multi-byte runes and silently corrupts the generated SQL.

-- name: InsertEvent :execrows
-- OR IGNORE against the (source, source_ref) unique index is what makes
-- re-reading a log file a no-op. The row count tells the caller whether this
-- was genuinely new.
INSERT OR IGNORE INTO events (ts, kind, actor, payload, source, source_ref)
VALUES (?, ?, ?, ?, ?, ?);

-- name: ListEvents :many
SELECT id, ts, kind, actor, payload, source, source_ref
FROM events
ORDER BY ts DESC, id DESC
LIMIT ? OFFSET ?;

-- name: ListEventsByKind :many
SELECT id, ts, kind, actor, payload, source, source_ref
FROM events
WHERE kind = ?
ORDER BY ts DESC, id DESC
LIMIT ? OFFSET ?;

-- name: CountEvents :one
SELECT COUNT(*) FROM events;

-- name: GetIngestFile :one
SELECT name, family, size, byte_offset, first_seen_at, last_read_at
FROM ingest_files WHERE name = ?;

-- name: UpsertIngestFile :exec
INSERT INTO ingest_files (name, family, size, byte_offset, first_seen_at, last_read_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (name) DO UPDATE SET
    size         = excluded.size,
    byte_offset  = excluded.byte_offset,
    last_read_at = excluded.last_read_at;

-- name: ListIngestFiles :many
SELECT name, family, size, byte_offset, first_seen_at, last_read_at
FROM ingest_files ORDER BY name;

-- name: StartIngestRun :one
INSERT INTO ingest_runs (source, trigger_source, started_at, status)
VALUES (?, ?, ?, 'running')
RETURNING id;

-- name: FinishIngestRun :exec
UPDATE ingest_runs
SET finished_at = ?, status = ?, error = ?, events_ingested = ?
WHERE id = ?;

-- name: ListIngestRuns :many
SELECT id, source, trigger_source, started_at, finished_at, status, error, events_ingested
FROM ingest_runs
ORDER BY started_at DESC
LIMIT ?;

-- name: ListIngestRunsBySource :many
-- The "have the last N runs all failed" check has to be per-source. Taking the
-- last N rows across every source and skipping the ones that do not match
-- silently shrinks the window: with three jobs writing here, a single failed
-- log-sync can be the only log-sync row in the last 3 and read as a sustained
-- outage.
SELECT id, source, trigger_source, started_at, finished_at, status, error, events_ingested
FROM ingest_runs
WHERE source = ?
ORDER BY started_at DESC
LIMIT ?;
