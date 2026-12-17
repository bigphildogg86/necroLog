package api

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Dmetrikx/necrolog/internal/learning"
)

const currentLifeEnd int64 = 1 << 62

type lifeSkill struct {
	Perk  string `json:"perk"`
	Level int64  `json:"level"`
}

type characterLife struct {
	DeathID    *int64            `json:"death_id,omitempty"`
	Skills     []lifeSkill       `json:"skills"`
	Learning   *learning.Profile `json:"learning,omitempty"`
	HoursAlive *float64          `json:"hours_alive,omitempty"`
	Kills      *int64            `json:"zombie_kills,omitempty"`
}

// Scope evidence to the same account and world, using merged deaths and any
// later character creation to prevent borrowing activity from a previous life.
func (h *DashboardHandler) characterLife(ctx context.Context, world, player string, end int64, current bool) (characterLife, error) {
	var life characterLife
	var start int64
	if err := h.db.QueryRowContext(ctx, `
		WITH prior_death AS (
			SELECT COALESCE(MAX(died_at)+1, 0) AS boundary FROM deaths
			WHERE world_id=?1 AND player_id=?2 AND died_at<?3
		)
		SELECT MAX(boundary, COALESCE((
			SELECT MAX(ts) FROM events WHERE world_id=?1 AND actor=?2
				AND kind='character.created' AND source='logs' AND ts<?3 AND ts>=boundary
		), 0)) FROM prior_death`, world, player, end).Scan(&start); err != nil {
		return life, err
	}
	if !current {
		// The end timestamp comes from the selected canonical death.
		end++
	}
	profile, err := learning.ForPeriod(ctx, h.db, world, player, start, end)
	if err != nil {
		return life, err
	}
	life.Learning = profile
	life.Skills = []lifeSkill{}
	var eventID int64
	err = h.db.QueryRowContext(ctx, `
		SELECT id FROM events WHERE world_id=? AND actor=? AND source='logs'
			AND kind='skill.snapshot' AND ts>=? AND ts<?
		ORDER BY ts DESC, id DESC LIMIT 1`, world, player, start, end).Scan(&eventID)
	if errors.Is(err, sql.ErrNoRows) {
		return life, nil
	}
	if err != nil {
		return life, err
	}
	rows, err := h.db.QueryContext(ctx, `
		SELECT skills.key, skills.value FROM events, json_each(events.payload, '$.skills') AS skills
		WHERE events.id=? AND skills.type='integer' AND skills.value BETWEEN 0 AND 10
		ORDER BY skills.key COLLATE NOCASE, skills.key`, eventID)
	if err != nil {
		return life, err
	}
	defer rows.Close()
	for rows.Next() {
		var skill lifeSkill
		if err := rows.Scan(&skill.Perk, &skill.Level); err != nil {
			return life, err
		}
		life.Skills = append(life.Skills, skill)
	}
	return life, rows.Err()
}
