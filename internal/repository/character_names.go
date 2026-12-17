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
	err := q.QueryRowContext(ctx, `
		SELECT (
			SELECT NULLIF(TRIM(json_extract(
				CASE WHEN json_valid(e.payload) THEN e.payload ELSE '{}' END, '$.character_name')), '')
			FROM events e
			WHERE e.world_id=?1 AND e.actor=?2 AND e.kind='player.zombie_kill_snapshot' AND e.ts<=?4
			  AND NOT EXISTS (
				  SELECT 1 FROM deaths d WHERE d.world_id=e.world_id AND d.player_id=e.actor
				    AND d.died_at BETWEEN MIN(e.ts, ?3) AND ?4
			  )
			  AND NOT EXISTS (
				  SELECT 1 FROM events c WHERE c.world_id=e.world_id AND c.actor=e.actor
				    AND c.kind='character.created' AND c.ts > MIN(e.ts, ?3) AND c.ts <= ?4
			  )
			ORDER BY e.ts DESC, e.id DESC LIMIT 1
		)`, world, actor, start, end).Scan(&name)
	return name.String, err
}

// DeathCharacterName matches the final named sample to its canonical death.
func DeathCharacterName(ctx context.Context, q CharacterQueryer, world, actor string, diedAt, tolerance int64) (string, error) {
	var name sql.NullString
	err := q.QueryRowContext(ctx, `
		SELECT (
			SELECT TRIM(json_extract(CASE WHEN json_valid(payload) THEN payload ELSE '{}' END, '$.character_name'))
			FROM events e
			WHERE e.world_id=?1 AND e.actor=?2 AND e.kind='player.died' AND e.source='logs'
			  AND e.ts BETWEEN ?3-?4 AND ?3+?4
			  AND NULLIF(TRIM(json_extract(CASE WHEN json_valid(payload) THEN payload ELSE '{}' END, '$.character_name')), '') IS NOT NULL
			  AND NOT EXISTS (
				  SELECT 1 FROM deaths d WHERE d.world_id=e.world_id AND d.player_id=e.actor
				    AND d.died_at <> ?3 AND d.died_at BETWEEN e.ts-?4 AND e.ts+?4
				    AND ABS(d.died_at-e.ts) <= ABS(?3-e.ts)
			  )
			ORDER BY ABS(e.ts-?3), e.id DESC LIMIT 1
		)`, world, actor, diedAt, tolerance).Scan(&name)
	return name.String, err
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
