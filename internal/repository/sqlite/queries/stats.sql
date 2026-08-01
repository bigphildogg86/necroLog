-- Dashboard aggregates.
-- NB: keep these comments ASCII (see events.sql).

-- name: DashboardStats :one
SELECT
    (SELECT COUNT(*) FROM players)                  AS total_players,
    (SELECT COUNT(*) FROM players WHERE online = 1) AS online_players,
    (SELECT COUNT(*) FROM deaths)                   AS total_deaths,
    (SELECT COUNT(*) FROM sessions)                 AS total_sessions,
    CAST(COALESCE((SELECT SUM(total_playtime_ms) FROM players), 0) AS INTEGER) AS total_playtime_ms;

-- name: ListOnlinePlayers :many
SELECT id, display_name, last_seen_at, death_count, total_playtime_ms
FROM players WHERE online = 1
ORDER BY display_name;
