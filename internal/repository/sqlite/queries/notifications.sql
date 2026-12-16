-- Notification outbox queries.
-- NB: keep these comments ASCII. sqlc miscomputes edit offsets when a query
-- comment contains multi-byte runes and silently corrupts the generated SQL.

-- name: EnqueueNotification :execrows
-- OR IGNORE is the dedupe: a repeat dedupe_key affects zero rows, which is how
-- the caller knows the alert was already recorded.
INSERT OR IGNORE INTO notifications (world_id, kind, dedupe_key, level, payload, created_at, occurred_at)
VALUES ((SELECT world_id FROM active_world WHERE singleton = 1), ?, ?, ?, ?, ?, ?);

-- name: ClaimPendingNotifications :many
SELECT id, kind, dedupe_key, level, payload, created_at, occurred_at, attempts
FROM notifications
WHERE status = 'pending'
ORDER BY occurred_at ASC, id ASC
LIMIT ?;

-- name: MarkNotificationDelivered :exec
UPDATE notifications
SET status = 'delivered', delivered_at = ?, attempts = attempts + 1, last_error = ''
WHERE id = ?;

-- name: MarkNotificationFailed :exec
UPDATE notifications
SET status = ?, attempts = attempts + 1, last_error = ?
WHERE id = ?;

-- name: CountPendingNotifications :one
SELECT COUNT(*) FROM notifications
WHERE status = 'pending';

-- name: EnqueueNotificationForWorld :execrows
INSERT OR IGNORE INTO notifications (world_id, kind, dedupe_key, level, payload, created_at, occurred_at)
VALUES (sqlc.arg(world_id), sqlc.arg(kind), sqlc.arg(dedupe_key), sqlc.arg(level), sqlc.arg(payload), sqlc.arg(created_at), sqlc.arg(occurred_at));
