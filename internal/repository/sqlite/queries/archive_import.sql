-- name: EnsureArchiveWorld :exec
INSERT INTO worlds (id, name, legacy_seed, created_at)
VALUES (sqlc.arg(world_id), sqlc.arg(world_id), 0, sqlc.arg(created_at))
ON CONFLICT (id) DO NOTHING;

-- name: GetArchiveImportFile :one
SELECT world_id, relative_path, byte_offset, prefix_sha256, observed_size, observed_mtime, imported_at
FROM archive_import_files WHERE world_id = ? AND relative_path = ?;

-- name: UpsertArchiveImportFile :exec
INSERT INTO archive_import_files
    (world_id, relative_path, byte_offset, prefix_sha256, observed_size, observed_mtime, imported_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (world_id, relative_path) DO UPDATE SET
    byte_offset    = excluded.byte_offset,
    prefix_sha256  = excluded.prefix_sha256,
    observed_size  = excluded.observed_size,
    observed_mtime = excluded.observed_mtime,
    imported_at    = excluded.imported_at;

-- name: GetLogEventByRef :one
SELECT ts, kind, actor, payload FROM events
WHERE world_id = ? AND source = 'logs' AND source_ref = ?;
