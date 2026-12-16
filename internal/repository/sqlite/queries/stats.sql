-- Dashboard aggregates.
-- NB: keep these comments ASCII (see events.sql).

-- name: DashboardStats :one
SELECT
    (SELECT COUNT(*) FROM players WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1)) AS total_players,
    (SELECT COUNT(*) FROM players WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1) AND online = 1) AS online_players,
    (SELECT COUNT(*) FROM deaths WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1)) AS total_deaths,
    (SELECT COUNT(*) FROM sessions WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1)) AS total_sessions,
    CAST(COALESCE((SELECT SUM(total_playtime_ms) FROM players WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1)), 0) AS INTEGER) AS total_playtime_ms;

-- name: ListOnlinePlayers :many
SELECT id, display_name, last_seen_at, death_count, total_playtime_ms
FROM players WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1) AND online = 1
ORDER BY display_name;
