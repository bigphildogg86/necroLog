package repository

import (
	"context"
	"database/sql"
	"strings"
)

type CharacterQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// CharacterNameForDisplay resolves reports that carry the account label
// rather than the player ID. An ambiguous label stays unqualified.
func CharacterNameForDisplay(ctx context.Context, q CharacterQueryer, world, player string, start, end int64) (string, error) {
	var actor sql.NullString
	err := q.QueryRowContext(ctx, `
		SELECT (SELECT MIN(id) FROM tracked_players
			WHERE world_id=? AND display_name=? HAVING COUNT(*)=1)`, world, player).Scan(&actor)
	if err != nil || !actor.Valid {
		return "", err
	}
	return CharacterName(ctx, q, world, actor.String, start, end)
}

// CharacterName resolves a named kill sample in the life recorded at end.
// A range crossing a recorded life boundary is displayed at account level.
func CharacterName(ctx context.Context, q CharacterQueryer, world, actor string, start, end int64) (string, error) {
	var name sql.NullString
	err := q.QueryRowContext(ctx, "SELECT "+CharacterNameExpression("?1", "?2", "?3", "?4"), world, actor, start, end).Scan(&name)
	return name.String, err
}

// CharacterNameExpression resolves a name for a row of a larger SQL query.
// Its arguments must be fixed SQL expressions or parameter placeholders.
func CharacterNameExpression(world, actor, start, end string) string {
	return strings.NewReplacer("$world", world, "$actor", actor, "$start", start, "$end", end).Replace(`(
			SELECT NULLIF(TRIM(json_extract(
				CASE WHEN json_valid(sample.payload) THEN sample.payload ELSE '{}' END, '$.character_name')), '')
			FROM events sample
			WHERE sample.world_id=$world AND sample.actor=$actor AND sample.kind='player.zombie_kill_snapshot' AND sample.ts<=$end
			  AND NOT EXISTS (
				  SELECT 1 FROM deaths prior WHERE prior.world_id=sample.world_id AND prior.player_id=sample.actor
				    AND prior.died_at BETWEEN MIN(sample.ts, $start) AND $end
			  )
			  AND NOT EXISTS (
				  SELECT 1 FROM events creation WHERE creation.world_id=sample.world_id AND creation.actor=sample.actor
				    AND creation.kind='character.created' AND creation.ts > MIN(sample.ts, $start) AND creation.ts <= $end
			  )
			ORDER BY sample.ts DESC, sample.id DESC LIMIT 1
		)`)
}

// DeathCharacterName matches the final named sample to its canonical death.
func DeathCharacterName(ctx context.Context, q CharacterQueryer, world, actor string, diedAt, tolerance int64) (string, error) {
	var name sql.NullString
	err := q.QueryRowContext(ctx, "SELECT "+DeathCharacterNameExpression("?1", "?2", "?3", "?4"), world, actor, diedAt, tolerance).Scan(&name)
	return name.String, err
}

// DeathCharacterNameExpression is the canonical-death lookup for a SQL row.
// Its arguments must be fixed SQL expressions or parameter placeholders.
func DeathCharacterNameExpression(world, actor, at, tolerance string) string {
	return strings.NewReplacer("$world", world, "$actor", actor, "$at", at, "$tolerance", tolerance).Replace(`(
		SELECT name FROM (
			SELECT NULLIF(TRIM(json_extract(CASE WHEN json_valid(sample.payload) THEN sample.payload ELSE '{}' END, '$.character_name')), '') AS name,
				ABS(sample.ts-$at) AS distance, sample.id AS sample_id
			FROM events sample
			WHERE sample.world_id=$world AND sample.actor=$actor AND sample.kind='player.died' AND sample.source='logs'
			  AND sample.ts BETWEEN $at-$tolerance AND $at+$tolerance
			  AND NOT EXISTS (
				  SELECT 1 FROM deaths other WHERE other.world_id=sample.world_id AND other.player_id=sample.actor
				    AND other.died_at <> $at AND other.died_at BETWEEN sample.ts-$tolerance AND sample.ts+$tolerance
				    AND ABS(other.died_at-sample.ts) <= ABS($at-sample.ts)
			  )
		) WHERE name IS NOT NULL ORDER BY distance, sample_id DESC LIMIT 1
	)`)
}
func SurvivorName(player, character string) string {
	player, character = strings.TrimSpace(player), strings.TrimSpace(character)
	if player == "" {
		return character
	}
	if character == "" || character == player {
		return player
	}
	return player + " (" + character + ")"
}
