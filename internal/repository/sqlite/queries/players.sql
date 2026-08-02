-- Player roster, sessions, deaths, and skills.
-- NB: keep these comments ASCII (see events.sql).

-- name: UpsertPlayer :exec
-- first_seen_at is set once and never touched again. The ON CONFLICT clause
-- deliberately omits it: overwriting it would make every player look new on
-- every sync.
INSERT INTO players (id, display_name, steam_id, first_seen_at, last_seen_at)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET
    display_name = excluded.display_name,
    steam_id     = CASE WHEN excluded.steam_id != '' THEN excluded.steam_id ELSE players.steam_id END,
    last_seen_at = MAX(players.last_seen_at, excluded.last_seen_at);

-- name: GetPlayer :one
SELECT id, display_name, steam_id, first_seen_at, last_seen_at,
       total_playtime_ms, session_count, death_count, online
FROM players WHERE id = ?;

-- name: FindPlayerByName :one
SELECT id, display_name, steam_id, first_seen_at, last_seen_at,
       total_playtime_ms, session_count, death_count, online
FROM players WHERE display_name = ? ORDER BY last_seen_at DESC LIMIT 1;

-- name: ListPlayers :many
SELECT id, display_name, steam_id, first_seen_at, last_seen_at,
       total_playtime_ms, session_count, death_count, online
FROM players
ORDER BY online DESC, last_seen_at DESC
LIMIT ? OFFSET ?;

-- name: CountPlayers :one
SELECT COUNT(*) FROM players;

-- name: SetPlayerOnline :exec
UPDATE players
SET online = sqlc.arg(online), last_seen_at = MAX(last_seen_at, sqlc.arg(seen_at))
WHERE id = sqlc.arg(id);

-- name: ClearAllOnline :exec
UPDATE players SET online = 0;

-- name: RecomputeAllPlayerTotals :exec
-- Bulk form, used after closing stale sessions in one sweep rather than
-- recomputing per player.
UPDATE players SET
    session_count     = (SELECT COUNT(*) FROM sessions s WHERE s.player_id = players.id),
    total_playtime_ms = (SELECT COALESCE(SUM(s.duration_ms), 0) FROM sessions s WHERE s.player_id = players.id),
    death_count       = (SELECT COUNT(*) FROM deaths d WHERE d.player_id = players.id);

-- name: RecomputePlayerTotals :exec
-- Totals are derived from the session and death tables rather than
-- incremented in place, so a re-ingest or a corrected parse converges on the
-- right number instead of double-counting.
UPDATE players SET
    session_count     = (SELECT COUNT(*) FROM sessions s WHERE s.player_id = players.id),
    total_playtime_ms = (SELECT COALESCE(SUM(s.duration_ms), 0) FROM sessions s WHERE s.player_id = players.id),
    death_count       = (SELECT COUNT(*) FROM deaths d WHERE d.player_id = players.id)
WHERE players.id = ?;

-- name: OpenSession :execrows
INSERT OR IGNORE INTO sessions (player_id, started_at) VALUES (?, ?);

-- name: GetOpenSession :one
SELECT id, player_id, started_at, ended_at, duration_ms, end_reason
FROM sessions
WHERE player_id = ? AND ended_at IS NULL
ORDER BY started_at DESC LIMIT 1;

-- name: GetOpenSessionBefore :one
-- Only sessions that had already started by the given instant are closable by
-- it. Without the started_at guard, a disconnect line from yesterday closes
-- the session RCON opened this minute and the duration comes out negative.
SELECT id, player_id, started_at, ended_at, duration_ms, end_reason
FROM sessions
WHERE player_id = sqlc.arg(player_id)
  AND ended_at IS NULL
  AND started_at <= sqlc.arg(at)
ORDER BY started_at DESC LIMIT 1;

-- name: CloseSession :exec
UPDATE sessions
SET ended_at    = sqlc.arg(ended_at),
    duration_ms = sqlc.arg(ended_at) - started_at,
    end_reason  = sqlc.arg(end_reason)
WHERE id = sqlc.arg(id);

-- name: CloseStaleSessions :exec
-- A session left open by a server crash or a missed disconnect line would
-- otherwise accumulate playtime forever.
UPDATE sessions
SET ended_at    = sqlc.arg(ended_at),
    duration_ms = sqlc.arg(ended_at) - started_at,
    end_reason  = 'stale'
WHERE ended_at IS NULL AND started_at < sqlc.arg(older_than);

-- name: ListSessionsForPlayer :many
SELECT id, player_id, started_at, ended_at, duration_ms, end_reason
FROM sessions WHERE player_id = ?
ORDER BY started_at DESC LIMIT ?;

-- name: InsertDeath :execrows
INSERT OR IGNORE INTO deaths
    (player_id, died_at, cause, killer, is_pvp, x, y, z, survived_ms, hours_alive)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: FindDeathNear :one
-- The same death is logged twice: user.txt has the pvp flag but no Steam ID,
-- PerkLog.txt has hours survived, and the two lines can be seconds apart. A
-- proximity lookup collapses them into one obituary instead of two.
SELECT id, player_id, died_at, cause, killer, is_pvp, x, y, z, survived_ms, hours_alive
FROM deaths
-- NB: explicit >= / <= rather than BETWEEN. sqlc v1.30 emits three
-- placeholders for "BETWEEN sqlc.arg(a) AND sqlc.arg(b)" but binds only the
-- first, producing a query that fails at runtime with no build error.
WHERE player_id = sqlc.arg(player_id)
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
    hours_alive = COALESCE(hours_alive, sqlc.narg(hours_alive))
WHERE id = sqlc.arg(id);

-- name: ListDeaths :many
-- The obituary comes along for the ride so the dashboard can show the prose
-- without a second round trip per row. It is NULL until the obituary-generate
-- job writes one, and stays NULL for a death that fell back to the plain
-- embed. obituary_title is the headline it was announced under, and is '' for
-- rows written before the model was asked for one.
SELECT d.id, d.player_id, d.died_at, d.cause, d.killer, d.is_pvp,
       d.x, d.y, d.z, d.survived_ms, d.hours_alive, p.display_name,
       o.title AS obituary_title, o.body AS obituary
FROM deaths d
JOIN players p ON p.id = d.player_id
LEFT JOIN obituaries o ON o.death_id = d.id AND o.status = 'generated'
ORDER BY d.died_at DESC
LIMIT ? OFFSET ?;

-- name: ListDeathsForPlayer :many
SELECT d.id, d.player_id, d.died_at, d.cause, d.killer, d.is_pvp,
       d.x, d.y, d.z, d.survived_ms, d.hours_alive,
       o.title AS obituary_title, o.body AS obituary
FROM deaths d
LEFT JOIN obituaries o ON o.death_id = d.id AND o.status = 'generated'
WHERE d.player_id = ?
ORDER BY d.died_at DESC LIMIT ?;

-- name: CountDeaths :one
SELECT COUNT(*) FROM deaths;

-- name: UpsertSkillLevel :exec
INSERT INTO skill_levels (player_id, perk, level, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT (player_id, perk) DO UPDATE SET
    level      = excluded.level,
    updated_at = excluded.updated_at;

-- name: GetSkillLevel :one
SELECT player_id, perk, level, updated_at
FROM skill_levels WHERE player_id = ? AND perk = ?;

-- name: ListSkillsForPlayer :many
SELECT player_id, perk, level, updated_at
FROM skill_levels WHERE player_id = ? AND level > 0
ORDER BY level DESC, perk ASC;

-- name: InsertSkillEvent :execrows
INSERT OR IGNORE INTO skill_events (player_id, perk, level, ts) VALUES (?, ?, ?, ?);

-- name: ListSkillEventsForPlayer :many
SELECT id, player_id, perk, level, ts
FROM skill_events WHERE player_id = ?
ORDER BY ts DESC LIMIT ?;

-- name: InsertServerPing :exec
INSERT OR REPLACE INTO server_pings (ts, online, player_count, latency_ms, error)
VALUES (?, ?, ?, ?, ?);

-- name: LatestServerPing :one
SELECT ts, online, player_count, latency_ms, error
FROM server_pings ORDER BY ts DESC LIMIT 1;

-- name: ListServerPingsSince :many
SELECT ts, online, player_count, latency_ms, error
FROM server_pings WHERE ts >= ? ORDER BY ts ASC;

-- name: LastOnlinePingTs :one
-- CAST keeps sqlc from typing the COALESCE as interface{}: aggregates lose
-- column affinity, and an untyped result forces a type assertion at every
-- call site.
SELECT CAST(COALESCE(MAX(ts), 0) AS INTEGER) AS last_up FROM server_pings WHERE online = 1;

-- name: CountFailedPingsSince :one
SELECT COUNT(*) FROM server_pings WHERE online = 0 AND ts > ?;
