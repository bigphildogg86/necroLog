package report

import (
	"context"
	"database/sql"
	"math"
	"slices"
	"time"
)

type SkillGain struct {
	Player   string    `json:"player"`
	Skill    string    `json:"skill"`
	At       time.Time `json:"at"`
	Level    int       `json:"level"`
	Previous *int      `json:"previous_level,omitempty"`
}

func (f *Facts) collectSkillGains(ctx context.Context, tx *sql.Tx) error {
	// Use explicit level-change records as evidence. An earlier observation
	// supplies the starting level only if there was no intervening life boundary.
	rows, err := tx.QueryContext(ctx, `
		WITH changes AS (
			SELECT e.id, e.ts, e.actor, j.key AS perk, j.value AS level,
				MAX(COALESCE((SELECT MAX(d.died_at)+1 FROM tracked_deaths d
					WHERE d.world_id=e.world_id AND d.player_id=e.actor AND d.died_at<e.ts),0),
				    COALESCE((SELECT MAX(c.ts) FROM tracked_events c
					WHERE c.world_id=e.world_id AND c.actor=e.actor AND c.kind='character.created'
					  AND c.source='logs' AND c.ts<=e.ts),0)) AS life_start
			FROM tracked_events e, json_each(CASE WHEN json_valid(e.payload) THEN e.payload ELSE '{}' END,'$.skills') j
			WHERE e.world_id=?1 AND e.ts>=?2 AND e.ts<?3 AND e.kind='skill.level_changed'
			  AND e.source='logs' AND j.type='integer' AND j.value BETWEEN 1 AND 10
			  AND length(j.key) BETWEEN 1 AND 40 AND j.key GLOB '[A-Za-z]*' AND j.key NOT GLOB '*[^A-Za-z0-9_]*'
		), compared AS (
			SELECT c.*, (
				SELECT j.value FROM tracked_events e,
					json_each(CASE WHEN json_valid(e.payload) THEN e.payload ELSE '{}' END,'$.skills') j
				WHERE e.world_id=?1 AND e.actor=c.actor AND e.source='logs'
				  AND e.kind IN ('skill.level_changed','skill.snapshot') AND e.ts>=c.life_start
				  AND (e.ts<c.ts OR (e.ts=c.ts AND e.id<c.id))
				  AND j.key=c.perk AND j.type='integer' AND j.value BETWEEN 0 AND 10
				ORDER BY e.ts DESC, e.id DESC LIMIT 1) AS previous
			FROM changes c
		)
		SELECT substr(COALESCE(NULLIF(p.display_name,''),c.actor),1,80), c.perk, c.ts, c.level, c.previous
		FROM compared c LEFT JOIN tracked_players p ON p.world_id=?1 AND p.id=c.actor
		WHERE c.previous IS NULL OR c.level>c.previous
		ORDER BY COALESCE(c.level-c.previous,0) DESC, c.ts DESC, c.actor, c.perk, c.id LIMIT 12`,
		f.World, f.Start.UnixMilli(), f.End.UnixMilli())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var gain SkillGain
		var ts int64
		if err := rows.Scan(&gain.Player, &gain.Skill, &ts, &gain.Level, &gain.Previous); err != nil {
			return err
		}
		gain.At = time.UnixMilli(ts).UTC()
		f.SkillGains = append(f.SkillGains, gain)
	}
	return rows.Err()
}

type Encounter struct {
	Player string    `json:"player"`
	Start  time.Time `json:"first_recorded_hit"`
	End    time.Time `json:"last_recorded_hit"`
	Hits   int       `json:"recorded_hits"`
	X      float64   `json:"x"`
	Y      float64   `json:"y"`
	Z      *float64  `json:"z,omitempty"`
}

func (f *Facts) collectEncounters(ctx context.Context, tx *sql.Tx) error {
	clusters, partial, err := PlayerEncounters(ctx, tx, f.World, "", f.Start.UnixMilli(), f.End.UnixMilli())
	if err != nil {
		return err
	}
	slices.SortStableFunc(clusters, func(a, b Encounter) int {
		if a.Hits != b.Hits {
			return b.Hits - a.Hits
		}
		return b.Start.Compare(a.Start)
	})
	f.Encounters = clusters[:min(6, len(clusters))]
	f.EncounterCoveragePartial = partial
	return nil
}

// PlayerEncounters groups logged zombie hits within a half-open interval.
// An empty player selects all accounts in the world for a recap.
func PlayerEncounters(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, world, playerID string, start, end int64) ([]Encounter, bool, error) {
	const maxHits = 15000
	rows, err := q.QueryContext(ctx, `
		WITH hits AS (
			SELECT actor, ts, json_extract(point,'$.x') AS x, json_extract(point,'$.y') AS y,
			       json_extract(point,'$.z') AS z, id
			FROM (
				SELECT actor,ts,id,CASE WHEN json_valid(payload) THEN payload ELSE '{}' END AS point
				FROM tracked_events
				WHERE world_id=?1 AND ts>=?2 AND ts<?3 AND kind='player.zombie_attack' AND source='logs'
				  AND (?5='' OR actor=?5)
			)
			WHERE json_type(point,'$.x') IN ('integer','real') AND json_type(point,'$.y') IN ('integer','real')
		)
		SELECT h.actor,substr(COALESCE(NULLIF(p.display_name,''),h.actor),1,80),h.ts,h.x,h.y,
		       CASE WHEN typeof(h.z) IN ('integer','real') AND abs(h.z)<=100 THEN h.z END,
		       MAX(COALESCE((SELECT MAX(d.died_at) FROM tracked_deaths d WHERE d.world_id=?1 AND d.player_id=h.actor
			       AND d.died_at BETWEEN h.ts-300000 AND h.ts),-1),
		        COALESCE((SELECT MAX(c.ts) FROM tracked_events c WHERE c.world_id=?1 AND c.actor=h.actor
			       AND c.kind IN ('character.created','player.disconnected','player.connected')
			       AND c.source='logs' AND c.ts BETWEEN h.ts-300000 AND h.ts),-1))
		FROM hits h LEFT JOIN tracked_players p ON p.world_id=?1 AND p.id=h.actor
		WHERE abs(h.x)<=1000000 AND abs(h.y)<=1000000 ORDER BY h.actor,h.ts,h.id LIMIT ?4`,
		world, start, end, maxHits+1, playerID)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	clusters := []Encounter{}
	var partial bool
	var current Encounter
	var currentActor string
	count := 0
	for rows.Next() {
		count++
		if count > maxHits {
			partial = true
			break
		}
		var actor, player string
		var ts int64
		var x, y float64
		var z *float64
		var boundary int64
		if err := rows.Scan(&actor, &player, &ts, &x, &y, &z, &boundary); err != nil {
			return nil, false, err
		}
		at := time.UnixMilli(ts).UTC()
		if current.Hits == 0 || currentActor != actor || (boundary >= 0 && boundary >= current.End.UnixMilli()) ||
			at.Sub(current.End) > 90*time.Second || at.Sub(current.Start) > 5*time.Minute ||
			math.Hypot(x-current.X, y-current.Y) > 24 || !sameEncounterFloor(current.Z, z) {
			if current.Hits > 0 {
				clusters = append(clusters, current)
			}
			current = Encounter{Player: player, Start: at, X: x, Y: y, Z: z}
			currentActor = actor
		}
		current.End = at
		current.Hits++
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if current.Hits > 0 {
		clusters = append(clusters, current)
	}
	return clusters, partial, nil
}

func sameEncounterFloor(a, b *float64) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}
