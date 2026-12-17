-- Personas and the obituary projection over deaths.
-- NB: keep these comments ASCII. sqlc miscomputes edit offsets when a query
-- comment contains multi-byte runes and silently corrupts the generated SQL.

-- name: GetActivePersona :one
-- There is at most one active persona, but ordering rather than asserting
-- means a hand-edited database with two of them still returns a usable answer
-- instead of failing the job.
SELECT id, name, username, avatar_url, system_prompt, active, created_at, updated_at
FROM personas
WHERE active = 1
ORDER BY id DESC LIMIT 1;

-- name: GetPersona :one
SELECT id, name, username, avatar_url, system_prompt, active, created_at, updated_at
FROM personas WHERE id = ?;

-- name: ListPersonas :many
SELECT id, name, username, avatar_url, system_prompt, active, created_at, updated_at
FROM personas
ORDER BY active DESC, name ASC;

-- name: CountPersonas :one
SELECT COUNT(*) FROM personas;

-- name: InsertPersona :one
INSERT INTO personas (name, username, avatar_url, system_prompt, active, created_at, updated_at)
VALUES (?, ?, ?, ?, 0, sqlc.arg(now), sqlc.arg(now))
RETURNING id, name, username, avatar_url, system_prompt, active, created_at, updated_at;

-- name: UpdatePersona :exec
UPDATE personas SET
    name          = sqlc.arg(name),
    username      = sqlc.arg(username),
    avatar_url    = sqlc.arg(avatar_url),
    system_prompt = sqlc.arg(system_prompt),
    updated_at    = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: DeletePersona :exec
DELETE FROM personas WHERE id = ?;

-- name: ClearActivePersonas :exec
-- Run as a pair with ActivatePersona inside one transaction. Two statements
-- rather than a single CASE so the intent survives a later edit.
UPDATE personas SET active = 0 WHERE active = 1;

-- name: ActivatePersona :exec
UPDATE personas SET active = 1, updated_at = sqlc.arg(updated_at) WHERE id = sqlc.arg(id);

-- name: ListDeathsAwaitingObituary :many
-- The work queue for the obituary-generate job.
--
-- settled_before is now minus the death merge window: the same death is logged
-- twice, seconds apart, and only the merged row carries both the pvp flag and
-- hours survived. Generating before the window closes writes an obituary from
-- half a record.
--
-- announce_after is the other end: a death older than OBITUARY_MAX_DEATH_AGE is
-- history, not news, and must never be announced. Migration 0002 made that
-- guarantee once, at deploy time, by seeding every existing death as skipped --
-- but a database that starts empty has nothing to seed, so the first log sync
-- re-ingests the whole death history and it all looks unannounced. SkipStaleDeaths
-- marks those rows; this bound is what keeps them out of the batch meanwhile.
--
-- NB: explicit >= / <= rather than BETWEEN, and sqlc.arg for every value, per
-- the caveats in players.sql.
SELECT d.id, d.world_id, d.player_id, d.died_at, d.cause, d.killer, d.is_pvp,
       d.x, d.y, d.z, d.survived_ms, d.hours_alive, d.zombie_kills, p.display_name, p.steam_id
FROM tracked_deaths d
JOIN tracked_players p ON p.world_id = d.world_id AND p.id = d.player_id
LEFT JOIN obituaries o ON o.world_id = d.world_id AND o.death_id = d.id
WHERE d.historical = 0 AND d.died_at <= sqlc.arg(settled_before)
  AND d.died_at >= sqlc.arg(announce_after)
  AND (
      o.death_id IS NULL
      OR (o.status = 'pending' AND o.attempts < sqlc.arg(max_attempts))
  )
ORDER BY d.died_at ASC
LIMIT sqlc.arg(max_rows);

-- name: SkipStaleDeaths :execrows
-- Retires deaths too old to announce, so they leave the queue with a recorded
-- reason instead of sitting in it forever as invisible pending work.
--
-- This is the general form of migration 0002's one-shot backfill guard: it holds
-- for a fresh database, a first-ever deploy, and an outage longer than the
-- window, all identically. Deleting a row here still writes that death up later,
-- exactly as the migration comment describes.
--
-- Rows already generated or failed are left alone: they were announced, and
-- rewriting their status would lose that fact.
INSERT INTO obituaries (world_id, death_id, status, last_error, created_at)
SELECT d.world_id, d.id, 'skipped', sqlc.arg(reason), sqlc.arg(now)
FROM tracked_deaths d
LEFT JOIN obituaries o ON o.world_id = d.world_id AND o.death_id = d.id
WHERE d.historical = 0 AND d.died_at < sqlc.arg(announce_after)
  AND (o.death_id IS NULL OR o.status = 'pending')
ON CONFLICT (world_id, death_id) DO UPDATE SET
    status     = 'skipped',
    last_error = excluded.last_error;

-- name: GetObituary :one
SELECT death_id, persona_id, status, title, body, provider, model, attempts,
       last_error, created_at, generated_at
FROM obituaries WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1) AND death_id = ?;

-- name: GetObituaryForWorld :one
SELECT death_id, persona_id, status, title, body, provider, model, attempts,
       last_error, created_at, generated_at
FROM obituaries WHERE world_id = sqlc.arg(world_id) AND death_id = sqlc.arg(death_id);

-- name: GetObituaryText :one
-- The headline and the prose, for rendering next to a death in the dashboard.
-- title is '' for anything written before the model was asked for one.
SELECT title, body FROM obituaries
WHERE world_id = (SELECT world_id FROM active_world WHERE singleton = 1)
  AND death_id = ? AND status = 'generated';

-- name: UpsertObituary :exec
-- Written in the same transaction as the outbox row it announces.
INSERT INTO obituaries
    (world_id, death_id, persona_id, status, title, body, provider, model, attempts,
     last_error, created_at, generated_at)
VALUES (
    (SELECT world_id FROM active_world WHERE singleton = 1),
    sqlc.arg(death_id), sqlc.narg(persona_id), sqlc.arg(status), sqlc.arg(title),
    sqlc.arg(body), sqlc.arg(provider), sqlc.arg(model), 0, '', sqlc.arg(now),
    sqlc.arg(generated_at)
)
ON CONFLICT (world_id, death_id) DO UPDATE SET
    persona_id   = excluded.persona_id,
    status       = excluded.status,
    title        = excluded.title,
    body         = excluded.body,
    provider     = excluded.provider,
    model        = excluded.model,
    last_error   = '',
    generated_at = excluded.generated_at;

-- name: RecordObituaryFailure :exec
-- Bumps attempts and records why. The caller decides the resulting status:
-- 'pending' to retry on the next tick, 'failed' once the cap is reached or the
-- error is permanent (a model refusal is never worth retrying).
INSERT INTO obituaries (world_id, death_id, status, attempts, last_error, created_at)
VALUES ((SELECT world_id FROM active_world WHERE singleton = 1), sqlc.arg(death_id), sqlc.arg(status), 1, sqlc.arg(last_error), sqlc.arg(now))
ON CONFLICT (world_id, death_id) DO UPDATE SET
    status     = excluded.status,
    attempts   = obituaries.attempts + 1,
    last_error = excluded.last_error;

-- name: UpsertObituaryForWorld :exec
INSERT INTO obituaries
    (world_id, death_id, persona_id, status, title, body, provider, model, attempts,
     last_error, created_at, generated_at)
VALUES (
    sqlc.arg(world_id), sqlc.arg(death_id), sqlc.narg(persona_id), sqlc.arg(status),
    sqlc.arg(title), sqlc.arg(body), sqlc.arg(provider), sqlc.arg(model), 0, '',
    sqlc.arg(now), sqlc.arg(generated_at)
)
ON CONFLICT (world_id, death_id) DO UPDATE SET
    persona_id   = excluded.persona_id,
    status       = excluded.status,
    title        = excluded.title,
    body         = excluded.body,
    provider     = excluded.provider,
    model        = excluded.model,
    last_error   = '',
    generated_at = excluded.generated_at;

-- name: RecordObituaryFailureForWorld :exec
INSERT INTO obituaries (world_id, death_id, status, attempts, last_error, created_at)
VALUES (sqlc.arg(world_id), sqlc.arg(death_id), sqlc.arg(status), 1, sqlc.arg(last_error), sqlc.arg(now))
ON CONFLICT (world_id, death_id) DO UPDATE SET
    status     = excluded.status,
    attempts   = obituaries.attempts + 1,
    last_error = excluded.last_error;

-- name: ResetObituary :exec
-- Puts a death back on the queue so the next run rewrites it. Used by the
-- regenerate action and by anyone applying a prompt change retroactively.
DELETE FROM obituaries
WHERE death_id = ?;

-- name: IsHistoricalDeath :one
SELECT historical FROM deaths WHERE id = ?;
