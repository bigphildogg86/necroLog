package api

import (
	"context"

	"github.com/Dmetrikx/necrolog/internal/learning"
	"github.com/Dmetrikx/necrolog/internal/report"
	"github.com/Dmetrikx/necrolog/internal/survivor"
)

const currentLifeEnd int64 = 1 << 62

type lifeSkill struct {
	Perk  string `json:"perk"`
	Level int64  `json:"level"`
}

type characterLife struct {
	start, end      int64
	Telemetry       []survivor.Observation `json:"telemetry,omitempty"`
	Injuries        []survivor.Injury      `json:"injuries,omitempty"`
	DeathID         *int64                 `json:"death_id,omitempty"`
	Skills          []lifeSkill            `json:"skills"`
	Learning        *learning.Profile      `json:"learning,omitempty"`
	HoursAlive      *float64               `json:"hours_alive,omitempty"`
	Kills           *int64                 `json:"zombie_kills,omitempty"`
	LikelyRoadkills int64                  `json:"likely_roadkills"`
	Timeline        *lifeTimelinePage      `json:"timeline,omitempty"`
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
	life.start, life.end = start, end
	life.Learning = profile
	life.LikelyRoadkills, err = report.PlayerRoadkills(ctx, h.db, world, player, start, end)
	if err != nil {
		return life, err
	}
	life.Telemetry, err = survivor.Observations(ctx, h.db, world, player, start, end)
	if err != nil {
		return life, err
	}
	life.Skills = []lifeSkill{}
	// A full snapshot establishes a baseline. Apply subsequent individual
	// level changes within this life, even when a baseline is unavailable.
	rows, err := h.db.QueryContext(ctx, `
		WITH baseline AS (
			SELECT id, ts FROM events
			WHERE world_id=?1 AND actor=?2 AND source='logs'
				AND kind='skill.snapshot' AND ts>=?3 AND ts<?4
			ORDER BY ts DESC, id DESC LIMIT 1
		), observations AS (
			SELECT id, ts, payload FROM events WHERE id=(SELECT id FROM baseline)
			UNION ALL
			SELECT id, ts, payload FROM events
			WHERE world_id=?1 AND actor=?2 AND source='logs'
				AND kind='skill.level_changed' AND ts>=?3 AND ts<?4
				AND ts>COALESCE((SELECT ts FROM baseline), ?3-1)
		), latest AS (
			SELECT skills.key AS perk, skills.value AS level,
				ROW_NUMBER() OVER (PARTITION BY skills.key ORDER BY o.ts DESC, o.id DESC) AS rank
			FROM observations o, json_each(o.payload, '$.skills') AS skills
			WHERE skills.type='integer' AND skills.value BETWEEN 0 AND 10
		)
		SELECT perk, level FROM latest WHERE rank=1
		ORDER BY perk COLLATE NOCASE, perk`, world, player, start, end)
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
