-- Player roster, sessions, deaths, and skills.
-- NB: keep these comments ASCII (see events.sql).

-- name: UpsertPlayer :exec
-- An archive can contain an earlier first sighting or a stale display name.
INSERT INTO players (world_id, id, display_name, steam_id, first_seen_at, last_seen_at)
VALUES (COALESCE(CAST(sqlc.narg(target_world) AS TEXT), (SELECT world_id FROM active_world WHERE singleton = 1)),
        sqlc.arg(id), sqlc.arg(display_name), sqlc.arg(steam_id), sqlc.arg(first_seen_at), sqlc.arg(last_seen_at))
ON CONFLICT (world_id, id) DO UPDATE SET
    first_seen_at = MIN(players.first_seen_at, excluded.first_seen_at),
    display_name = CASE WHEN excluded.last_seen_at >= players.last_seen_at THEN excluded.display_name ELSE players.display_name END,
    steam_id     = CASE WHEN excluded.steam_id != '' AND (players.steam_id = '' OR excluded.last_seen_at >= players.last_seen_at)
                       THEN excluded.steam_id ELSE players.steam_id END,
    last_seen_at = MAX(players.last_seen_at, excluded.last_seen_at);

-- name: GetPlayer :one
SELECT world_id, id, display_name, steam_id, first_seen_at, last_seen_at,
       total_playtime_ms, session_count, death_count, online
FROM players WHERE id NOT IN (SELECT player_id FROM excluded_players) AND world_id = (SELECT world_id FROM active_world WHERE singleton = 1) AND id = ?;

-- name: FindPlayerByName :one
SELECT world_id, id, display_name, steam_id, first_seen_at, last_seen_at,
       total_playtime_ms, session_count, death_count, online
FROM players WHERE id NOT IN (SELECT player_id FROM excluded_players) AND world_id = (SELECT world_id FROM active_world WHERE singleton = 1) AND display_name = ? ORDER BY last_seen_at DESC LIMIT 1;

-- name: ListPlayers :many
SELECT world_id, id, display_name, steam_id, first_seen_at, last_seen_at,
       total_playtime_ms, session_count, death_count, online
FROM players
WHERE id NOT IN (SELECT player_id FROM excluded_players) AND world_id = (SELECT world_id FROM active_world WHERE singleton = 1)
ORDER BY online DESC, last_seen_at DESC
LIMIT ? OFFSET ?;

-- name: CountPlayers :one
SELECT COUNT(*) FROM players WHERE id NOT IN (SELECT player_id FROM excluded_players) AND world_id = (SELECT world_id FROM active_world WHERE singleton = 1);

-- name: ListPlayersForWorld :many
SELECT world_id, id, display_name, steam_id, first_seen_at, last_seen_at,
       total_playtime_ms, session_count, death_count, online
FROM players
WHERE id NOT IN (SELECT player_id FROM excluded_players) AND world_id = sqlc.arg(requested_world_id)
ORDER BY online DESC, last_seen_at DESC
LIMIT sqlc.arg(limit) OFFSET sqlc.arg(offset);

-- name: CountPlayersForWorld :one
SELECT COUNT(*) FROM players WHERE id NOT IN (SELECT player_id FROM excluded_players) AND world_id = ?;

-- name: GetPlayerForWorld :one
SELECT world_id, id, display_name, steam_id, first_seen_at, last_seen_at,
       total_playtime_ms, session_count, death_count, online
FROM players WHERE id NOT IN (SELECT player_id FROM excluded_players) AND world_id = sqlc.arg(requested_world_id) AND id = sqlc.arg(id);

-- name: SetPlayerOnline :exec
UPDATE players
SET online = sqlc.arg(online), last_seen_at = MAX(last_seen_at, sqlc.arg(seen_at))
WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1) AND id = sqlc.arg(id);

-- name: ClearAllOnline :exec
UPDATE players SET online = 0 WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1);

-- name: RecomputeAllPlayerTotals :exec
-- Bulk form, used after closing stale sessions in one sweep rather than
-- recomputing per player.
UPDATE players SET
    session_count     = (SELECT COUNT(*) FROM sessions s WHERE s.world_id = players.world_id AND s.player_id = players.id),
    total_playtime_ms = (SELECT COALESCE(SUM(s.duration_ms), 0) FROM sessions s WHERE s.world_id = players.world_id AND s.player_id = players.id),
    death_count       = (SELECT COUNT(*) FROM deaths d WHERE d.world_id = players.world_id AND d.player_id = players.id)
WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1);

-- name: RecomputePlayerTotals :exec
-- Totals are derived from the session and death tables rather than
-- incremented in place, so a re-ingest or a corrected parse converges on the
-- right number instead of double-counting.
UPDATE players SET
    session_count     = (SELECT COUNT(*) FROM sessions s WHERE s.world_id = players.world_id AND s.player_id = players.id),
    total_playtime_ms = (SELECT COALESCE(SUM(s.duration_ms), 0) FROM sessions s WHERE s.world_id = players.world_id AND s.player_id = players.id),
    death_count       = (SELECT COUNT(*) FROM deaths d WHERE d.world_id = players.world_id AND d.player_id = players.id)
WHERE players.world_id = COALESCE(CAST(sqlc.narg(target_world) AS TEXT), (SELECT world_id FROM active_world WHERE singleton = 1)) AND players.id = sqlc.arg(id);

-- name: OpenSession :execrows
INSERT OR IGNORE INTO sessions (world_id, player_id, started_at, archive_log, end_reason)
VALUES (COALESCE(CAST(sqlc.narg(target_world) AS TEXT), (SELECT world_id FROM active_world WHERE singleton = 1)), sqlc.arg(player_id), sqlc.arg(started_at),
        sqlc.arg(archive_log), CASE WHEN sqlc.arg(archive_log) != '' THEN 'archive-unclosed' ELSE '' END);

-- name: GetOpenSession :one
SELECT id, player_id, started_at, ended_at, duration_ms, end_reason
FROM sessions
WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1) AND player_id = ?
  AND ended_at IS NULL AND archive_log = ''
ORDER BY started_at DESC LIMIT 1;

-- name: GetOpenSessionBefore :one
-- Only sessions that had already started by the given instant are closable by
-- it. Without the started_at guard, a disconnect line from yesterday closes
-- the session RCON opened this minute and the duration comes out negative.
SELECT id, player_id, started_at, ended_at, duration_ms, end_reason
FROM sessions
WHERE sessions.world_id = COALESCE(CAST(sqlc.narg(target_world) AS TEXT), (SELECT world_id FROM active_world WHERE singleton = 1))
  AND player_id = sqlc.arg(player_id)
  AND ended_at IS NULL
  AND ((sqlc.narg(target_world) IS NULL AND archive_log = '') OR archive_log = sqlc.arg(log_name))
  AND started_at <= sqlc.arg(at)
ORDER BY started_at DESC LIMIT 1;

-- name: CloseSession :exec
UPDATE sessions
SET ended_at    = sqlc.arg(ended_at),
    duration_ms = sqlc.arg(ended_at) - started_at,
    end_reason  = sqlc.arg(end_reason)
WHERE sessions.world_id = COALESCE(CAST(sqlc.narg(target_world) AS TEXT), (SELECT world_id FROM active_world WHERE singleton = 1)) AND id = sqlc.arg(id);

-- name: CloseStaleSessions :exec
-- A session left open by a server crash or a missed disconnect line would
-- otherwise accumulate playtime forever.
UPDATE sessions
SET ended_at    = sqlc.arg(ended_at),
    duration_ms = sqlc.arg(ended_at) - started_at,
    end_reason  = 'stale'
WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1)
  AND ended_at IS NULL AND archive_log = '' AND started_at < sqlc.arg(older_than);

-- name: ListSessionsForPlayer :many
SELECT id, player_id, started_at, ended_at, duration_ms, end_reason
FROM sessions WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1) AND player_id = ?
ORDER BY started_at DESC LIMIT ?;

-- name: ListSessionsForPlayerInWorld :many
SELECT id, player_id, started_at, ended_at, duration_ms, end_reason
FROM sessions
WHERE world_id = sqlc.arg(requested_world_id) AND player_id = sqlc.arg(player_id)
ORDER BY started_at DESC LIMIT sqlc.arg(limit);

-- name: InsertDeath :execrows
INSERT OR IGNORE INTO deaths
    (world_id, player_id, died_at, cause, killer, is_pvp, x, y, z, survived_ms, hours_alive, zombie_kills, historical)
VALUES (COALESCE(CAST(sqlc.narg(target_world) AS TEXT), (SELECT world_id FROM active_world WHERE singleton = 1)),
        sqlc.arg(player_id), sqlc.arg(died_at), sqlc.arg(cause), sqlc.arg(killer), sqlc.arg(is_pvp),
        sqlc.narg(x), sqlc.narg(y), sqlc.narg(z), sqlc.narg(survived_ms), sqlc.narg(hours_alive),
        sqlc.narg(zombie_kills), sqlc.arg(historical));

-- name: FindDeathNear :one
-- The same death is logged twice: user.txt has the pvp flag but no Steam ID,
-- PerkLog.txt has hours survived, and the two lines can be seconds apart. A
-- proximity lookup collapses them into one obituary instead of two.
SELECT id, player_id, died_at, cause, killer, is_pvp, x, y, z, survived_ms, hours_alive
FROM deaths
-- NB: explicit >= / <= rather than BETWEEN. sqlc v1.30 emits three
-- placeholders for "BETWEEN sqlc.arg(a) AND sqlc.arg(b)" but binds only the
-- first, producing a query that fails at runtime with no build error.
WHERE deaths.world_id = COALESCE(CAST(sqlc.narg(target_world) AS TEXT), (SELECT world_id FROM active_world WHERE singleton = 1))
  AND player_id = sqlc.arg(player_id)
  AND died_at >= sqlc.arg(from_ts)
  AND died_at <= sqlc.arg(to_ts)
ORDER BY died_at ASC LIMIT 1;

-- name: EnrichDeath :exec
-- Fills in whatever the first-seen record was missing, without overwriting
-- anything already known. Order of arrival between the two log files is not
-- guaranteed, so neither source may clobber the other.
UPDATE deaths SET
    cause       = CASE WHEN cause  = '' THEN sqlc.arg(cause)  ELSE cause  END,
    killer      = CASE WHEN killer = '' THEN sqlc.arg(killer) ELSE killer END,
    is_pvp      = MAX(is_pvp, sqlc.arg(is_pvp)),
    x           = COALESCE(x, sqlc.narg(x)),
    y           = COALESCE(y, sqlc.narg(y)),
    z           = COALESCE(z, sqlc.narg(z)),
    survived_ms = COALESCE(survived_ms, sqlc.narg(survived_ms)),
    hours_alive = COALESCE(hours_alive, sqlc.narg(hours_alive)),
    zombie_kills = COALESCE(zombie_kills, sqlc.narg(zombie_kills))
WHERE deaths.world_id = COALESCE(CAST(sqlc.narg(target_world) AS TEXT), (SELECT world_id FROM active_world WHERE singleton = 1)) AND id = sqlc.arg(id);

-- name: ListDeaths :many
-- The obituary comes along for the ride so the dashboard can show the prose
-- without a second round trip per row. It is NULL until the obituary-generate
-- job writes one, and stays NULL for a death that fell back to the plain
-- embed. obituary_title is the headline it was announced under, and is '' for
-- rows written before the model was asked for one.
SELECT d.id, d.player_id, d.died_at, d.cause, d.killer, d.is_pvp,
       d.x, d.y, d.z, d.survived_ms, d.hours_alive, p.display_name,
       o.title AS obituary_title, o.body AS obituary
FROM tracked_deaths d
JOIN tracked_players p ON p.world_id = d.world_id AND p.id = d.player_id
LEFT JOIN obituaries o ON o.world_id = d.world_id AND o.death_id = d.id AND o.status = 'generated'
WHERE d.world_id = (SELECT world_id FROM active_world WHERE singleton = 1)
ORDER BY d.died_at DESC
LIMIT ? OFFSET ?;

-- name: ListDeathsForPlayer :many
SELECT d.id, d.player_id, d.died_at, d.cause, d.killer, d.is_pvp,
       d.x, d.y, d.z, d.survived_ms, d.hours_alive, d.zombie_kills,
       o.title AS obituary_title, o.body AS obituary
FROM tracked_deaths d
LEFT JOIN obituaries o ON o.world_id = d.world_id AND o.death_id = d.id AND o.status = 'generated'
WHERE d.world_id = (SELECT world_id FROM active_world WHERE singleton = 1) AND d.player_id = ?
ORDER BY d.died_at DESC LIMIT ?;

-- name: CountDeaths :one
SELECT COUNT(*) FROM tracked_deaths WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1);

-- name: ListDeathsForPlayerInWorld :many
SELECT d.id, d.player_id, d.died_at, d.cause, d.killer, d.is_pvp,
       d.x, d.y, d.z, d.survived_ms, d.hours_alive, d.zombie_kills,
       o.title AS obituary_title, o.body AS obituary
FROM tracked_deaths d
LEFT JOIN obituaries o ON o.world_id = d.world_id AND o.death_id = d.id AND o.status = 'generated'
WHERE d.world_id = sqlc.arg(requested_world_id) AND d.player_id = sqlc.arg(player_id)
ORDER BY d.died_at DESC LIMIT sqlc.arg(limit);

-- name: ListDeathsForWorld :many
SELECT d.id, d.player_id, d.died_at, d.cause, d.killer, d.is_pvp,
       d.x, d.y, d.z, d.survived_ms, d.hours_alive, d.zombie_kills, p.display_name,
       o.title AS obituary_title, o.body AS obituary
FROM tracked_deaths d
JOIN tracked_players p ON p.world_id = d.world_id AND p.id = d.player_id
LEFT JOIN obituaries o ON o.world_id = d.world_id AND o.death_id = d.id AND o.status = 'generated'
WHERE d.world_id = sqlc.arg(requested_world_id)
ORDER BY d.died_at DESC
LIMIT sqlc.arg(limit) OFFSET sqlc.arg(offset);

-- name: CountDeathsForWorld :one
SELECT COUNT(*) FROM tracked_deaths WHERE world_id = ?;

-- name: UpsertSkillLevel :exec
INSERT INTO skill_levels (world_id, player_id, perk, level, updated_at)
VALUES (COALESCE(CAST(sqlc.narg(target_world) AS TEXT), (SELECT world_id FROM active_world WHERE singleton = 1)),
        sqlc.arg(player_id), sqlc.arg(perk), sqlc.arg(level), sqlc.arg(updated_at))
ON CONFLICT (world_id, player_id, perk) DO UPDATE SET
    level      = excluded.level,
    updated_at = excluded.updated_at
WHERE excluded.updated_at >= skill_levels.updated_at;

-- name: GetSkillLevel :one
SELECT player_id, perk, level, updated_at
FROM skill_levels WHERE skill_levels.world_id = COALESCE(CAST(sqlc.narg(target_world) AS TEXT), (SELECT world_id FROM active_world WHERE singleton = 1))
  AND player_id = sqlc.arg(player_id) AND perk = sqlc.arg(perk);

-- name: ListSkillsForPlayer :many
SELECT player_id, perk, level, updated_at
FROM skill_levels WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1) AND player_id = ? AND level > 0
ORDER BY level DESC, perk ASC;

-- name: ListSkillsForPlayerInWorld :many
SELECT player_id, perk, level, updated_at
FROM skill_levels
WHERE world_id = sqlc.arg(requested_world_id) AND player_id = sqlc.arg(player_id) AND level > 0
ORDER BY level DESC, perk ASC;

-- name: InsertSkillEvent :execrows
INSERT OR IGNORE INTO skill_events (world_id, player_id, perk, level, ts)
VALUES (COALESCE(CAST(sqlc.narg(target_world) AS TEXT), (SELECT world_id FROM active_world WHERE singleton = 1)),
        sqlc.arg(player_id), sqlc.arg(perk), sqlc.arg(level), sqlc.arg(ts));

-- name: ListSkillEventsForPlayer :many
SELECT id, player_id, perk, level, ts
FROM skill_events WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1) AND player_id = ?
ORDER BY ts DESC LIMIT ?;

-- name: InsertServerPing :exec
INSERT OR REPLACE INTO server_pings (world_id, ts, online, player_count, latency_ms, error)
VALUES ((SELECT world_id FROM active_world WHERE singleton = 1), ?, ?, ?, ?, ?);

-- name: LatestServerPing :one
SELECT ts, online, player_count, latency_ms, error
FROM server_pings WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1) ORDER BY ts DESC LIMIT 1;

-- name: ListServerPingsSince :many
SELECT ts, online, player_count, latency_ms, error
FROM server_pings WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1) AND ts >= ? ORDER BY ts ASC;

-- name: LastOnlinePingTs :one
-- CAST keeps sqlc from typing the COALESCE as interface{}: aggregates lose
-- column affinity, and an untyped result forces a type assertion at every
-- call site.
SELECT CAST(COALESCE(MAX(ts), 0) AS INTEGER) AS last_up FROM server_pings
WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1) AND online = 1;

-- name: CountFailedPingsSince :one
SELECT COUNT(*) FROM server_pings
WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1) AND online = 0 AND ts > ?;
