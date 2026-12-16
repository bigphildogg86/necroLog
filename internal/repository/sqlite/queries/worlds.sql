-- name: ListWorlds :many
SELECT w.id, w.name, CAST(w.id = a.world_id AS INTEGER) AS active
FROM worlds w
CROSS JOIN active_world a
WHERE w.legacy_seed = 0
ORDER BY active DESC, w.name, w.id;

-- name: GetWorld :one
SELECT id, name FROM worlds WHERE id = ? AND legacy_seed = 0;
