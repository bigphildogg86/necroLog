-- Dashboard aggregates.
-- NB: keep these comments ASCII (see events.sql).

-- name: DashboardStats :one
SELECT
    (SELECT COUNT(*) FROM tracked_players WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1)) AS total_players,
    (SELECT COUNT(*) FROM tracked_players WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1) AND online = 1) AS online_players,
    (SELECT COUNT(*) FROM tracked_deaths WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1)) AS total_deaths,
    (SELECT COUNT(*) FROM tracked_sessions WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1)) AS total_sessions,
    CAST(COALESCE((SELECT SUM(total_playtime_ms) FROM tracked_players WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1)), 0) AS INTEGER) AS total_playtime_ms;

-- name: ListOnlinePlayers :many
SELECT id, display_name, last_seen_at, death_count, total_playtime_ms
FROM tracked_players WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1) AND online = 1
ORDER BY display_name;

-- name: DashboardStatsForWorld :one
WITH requested AS (SELECT sqlc.arg(requested_world_id) AS id)
SELECT
    (SELECT COUNT(*) FROM tracked_players WHERE world_id = requested.id) AS total_players,
    (SELECT COUNT(*) FROM tracked_players
     WHERE world_id = requested.id AND online = 1
       AND requested.id = (SELECT world_id FROM active_world WHERE singleton = 1)) AS online_players,
    (SELECT COUNT(*) FROM tracked_deaths WHERE world_id = requested.id) AS total_deaths,
    (SELECT COUNT(*) FROM tracked_sessions WHERE world_id = requested.id) AS total_sessions,
    CAST(COALESCE((SELECT SUM(total_playtime_ms) FROM tracked_players WHERE world_id = requested.id), 0) AS INTEGER) AS total_playtime_ms
FROM requested;

-- name: LatestServerPingForWorld :one
SELECT ts, online, player_count, latency_ms, error
FROM server_pings p
WHERE p.world_id = sqlc.arg(requested_world_id)
  AND p.world_id = (SELECT world_id FROM active_world WHERE singleton = 1)
ORDER BY ts DESC LIMIT 1;

-- name: ListOnlinePlayersForWorld :many
SELECT id, display_name, last_seen_at, death_count, total_playtime_ms
FROM tracked_players p
WHERE p.world_id = sqlc.arg(requested_world_id) AND online = 1
  AND p.world_id = (SELECT world_id FROM active_world WHERE singleton = 1)
ORDER BY display_name;

-- name: ListServerPingsSinceForWorld :many
SELECT ts, online, player_count, latency_ms, error
FROM server_pings
WHERE world_id = sqlc.arg(requested_world_id) AND ts >= sqlc.arg(since)
ORDER BY ts ASC;
