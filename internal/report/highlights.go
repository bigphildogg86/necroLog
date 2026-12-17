package report

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

type Skill struct {
	Name  string `json:"skill"`
	Level int    `json:"recorded_level"`
}

type Death struct {
	Hours *float64 `json:"recorded_hours_survived,omitempty"`
	X     *float64 `json:"x,omitempty"`
	Y     *float64 `json:"y,omitempty"`
	Z     *float64 `json:"z,omitempty"`
	PvP   bool     `json:"confirmed_pvp,omitempty"`
}

type AttackCount struct {
	Player string `json:"survivor"`
	Count  int    `json:"recorded_hits"`
}

func (f *Facts) collectCounts(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT e.kind, substr(COALESCE(NULLIF(p.display_name, ''), e.actor, ''), 1, 80), COUNT(*) AS n
		FROM tracked_events e LEFT JOIN tracked_players p ON p.world_id=e.world_id AND p.id=e.actor
		WHERE e.world_id=? AND e.ts>=? AND e.ts<? AND e.source='logs'
		  AND e.kind IN ('player.connected','player.disconnected','player.zombie_attack','character.created')
		GROUP BY e.kind, CASE WHEN e.kind='player.zombie_attack' THEN e.actor ELSE '' END
		ORDER BY n DESC, e.actor`, f.World, f.Start.UnixMilli(), f.End.UnixMilli())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var row AttackCount
		if err := rows.Scan(&kind, &row.Player, &row.Count); err != nil {
			return err
		}
		switch kind {
		case "player.connected":
			f.Connections += row.Count
		case "player.disconnected":
			f.Disconnections += row.Count
		case "character.created":
			f.Creations += row.Count
		case "player.zombie_attack":
			f.ZombieAttacks += row.Count
			if len(f.AttackDetails) < 12 && row.Player != "" {
				f.AttackDetails = append(f.AttackDetails, row)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tracked_deaths WHERE world_id=? AND died_at>=? AND died_at<?`,
		f.World, f.Start.UnixMilli(), f.End.UnixMilli()).Scan(&f.Deaths)
}

const deathHighlights, skillHighlights, creationHighlights = 3, 3, 2

func (f *Facts) collectHighlights(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `
		WITH activity AS (
			SELECT id, ts, kind, actor, payload,
			       ROW_NUMBER() OVER (PARTITION BY kind, actor ORDER BY ts DESC, id DESC) AS recent
			FROM tracked_events WHERE world_id=?1 AND ts>=?2 AND ts<?3 AND source='logs'
			  AND kind IN ('skill.snapshot','character.created')
		), highlights AS (
			SELECT id, ts, kind, actor, payload, NULL AS hours, NULL AS x, NULL AS y, NULL AS z, 0 AS pvp
			FROM activity WHERE kind='character.created' OR recent=1
			UNION ALL
			SELECT id, died_at, 'player.died', player_id, '', hours_alive, x, y, z, is_pvp
			FROM tracked_deaths WHERE world_id=?1 AND died_at>=?2 AND died_at<?3
		), per_survivor AS (
			SELECT *, ROW_NUMBER() OVER (
				PARTITION BY kind, actor
				ORDER BY pvp DESC, hours DESC, (x IS NOT NULL AND y IS NOT NULL) DESC, ts DESC, id DESC
			) AS survivor_rank
			FROM highlights
		), ranked AS (
			SELECT *, ROW_NUMBER() OVER (
				PARTITION BY kind
				ORDER BY survivor_rank, pvp DESC, hours DESC, (x IS NOT NULL AND y IS NOT NULL) DESC, ts DESC, id DESC
			) AS kind_rank, COUNT(*) OVER () AS candidate_count
			FROM per_survivor
		)
		SELECT h.ts, h.kind, substr(COALESCE(NULLIF(p.display_name,''),h.actor,''),1,80), h.actor,
		       h.payload,h.hours,h.x,h.y,h.z,h.pvp,h.candidate_count
		FROM ranked h LEFT JOIN tracked_players p ON p.world_id=?1 AND p.id=h.actor
		WHERE h.kind_rank <= CASE h.kind WHEN 'player.died' THEN ?4 WHEN 'skill.snapshot' THEN ?5 ELSE ?6 END
		ORDER BY h.ts, h.kind, h.id`,
		f.World, f.Start.UnixMilli(), f.End.UnixMilli(), deathHighlights, skillHighlights, creationHighlights)
	if err != nil {
		return err
	}
	defer rows.Close()
	var candidates int
	for rows.Next() {
		var event Event
		var ts int64
		var payload string
		var hours, x, y, z sql.NullFloat64
		var pvp bool
		if err := rows.Scan(&ts, &event.Kind, &event.Player, &event.actor, &payload, &hours, &x, &y, &z, &pvp, &candidates); err != nil {
			return err
		}
		event.At = time.UnixMilli(ts).UTC()
		switch event.Kind {
		case "player.died":
			detail := Death{Hours: bounded(hours, 0, 100_000), PvP: pvp}
			if a, b := bounded(x, -1e6, 1e6), bounded(y, -1e6, 1e6); a != nil && b != nil {
				detail.X, detail.Y, detail.Z = a, b, bounded(z, -100, 100)
			}
			if detail.Hours != nil || detail.X != nil || detail.PvP {
				event.Death = &detail
			}
		case "skill.snapshot":
			event.Skills = topSkills(payload)
			if len(event.Skills) == 0 {
				continue
			}
		}
		f.Events = append(f.Events, event)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	f.MoreEvents = candidates > len(f.Events)
	return nil
}

func bounded(v sql.NullFloat64, lower, upper float64) *float64 {
	if !v.Valid || math.IsNaN(v.Float64) || v.Float64 < lower || v.Float64 > upper {
		return nil
	}
	return &v.Float64
}

var skillName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,39}$`)

func topSkills(payload string) []Skill {
	var snapshot struct {
		Skills map[string]int `json:"skills"`
	}
	if json.Unmarshal([]byte(payload), &snapshot) != nil {
		return nil
	}
	var skills []Skill
	for name, level := range snapshot.Skills {
		if level > 0 && level <= 10 && skillName.MatchString(name) {
			skills = append(skills, Skill{Name: name, Level: level})
		}
	}
	slices.SortFunc(skills, func(a, b Skill) int {
		if diff := b.Level - a.Level; diff != 0 {
			return diff
		}
		return strings.Compare(a.Name, b.Name)
	})
	return skills[:min(len(skills), 4)]
}
