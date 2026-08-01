-- name: ListItems :many
SELECT id, name, description, created_at, updated_at
FROM items
ORDER BY updated_at DESC;

-- name: GetItem :one
SELECT id, name, description, created_at, updated_at
FROM items
WHERE id = ?;

-- name: CreateItem :exec
INSERT INTO items (id, name, description, created_at, updated_at)
VALUES (?, ?, ?, ?, ?);

-- name: UpdateItem :exec
UPDATE items
SET name = ?, description = ?, updated_at = ?
WHERE id = ?;

-- name: DeleteItem :exec
DELETE FROM items WHERE id = ?;
