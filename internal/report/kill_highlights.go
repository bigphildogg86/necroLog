package report

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Dmetrikx/necrolog/internal/ingest"
)

const killHighlights = 12

type KillHighlight struct {
	Player          string `json:"player"`
	Character       string `json:"character_name,omitempty"`
	Kills           int64  `json:"kills_observed_in_window"`
	LikelyRoadkills int64  `json:"likely_roadkills,omitempty"`
}

func (h KillHighlight) survivor() string {
	if h.Character == "" || h.Character == h.Player {
		return h.Player
	}
	return fmt.Sprintf("%s (%s)", h.Character, h.Player)
}

type killLife struct {
	player, name string
	baseline     sql.NullInt64
	latest       int64
	roadkills    int64
	driverTally  sql.NullInt64
	driverKills  int64
	driverHit    bool
}

// Use the final mod timestamp when available and consume the merged death
// once. Native deaths still end a life when no final kill count was recorded.
const killObservations = `
	WITH deaths_in_range AS (
		SELECT d.id, d.player_id, d.died_at, d.zombie_kills, (
			SELECT e.id FROM tracked_events e
			WHERE e.world_id=d.world_id AND e.actor=d.player_id AND e.kind='player.died'
			  AND e.source='logs' AND e.ts BETWEEN d.died_at-?4 AND d.died_at+?4
			  AND CAST(json_extract(CASE WHEN json_valid(e.payload) THEN e.payload ELSE '{}' END, '$.zombie_kills') AS INTEGER)=d.zombie_kills
			  AND NOT EXISTS (
				SELECT 1 FROM tracked_deaths other WHERE other.world_id=d.world_id AND other.player_id=d.player_id
				  AND other.died_at BETWEEN e.ts-?4 AND e.ts+?4
				  AND (ABS(other.died_at-e.ts)<ABS(d.died_at-e.ts)
					OR (ABS(other.died_at-e.ts)=ABS(d.died_at-e.ts) AND other.id<d.id))
			  )
			ORDER BY e.ts, e.id LIMIT 1
		) AS final_event_id
		FROM tracked_deaths d WHERE d.world_id=?1 AND d.died_at BETWEEN ?2-?4 AND ?3+?4
		  AND (?5 = '' OR d.player_id=?5)
	), observations AS (
		SELECT e.actor, e.ts, e.id, 0 AS stage, 0 AS kills, '' AS name, '' AS sample
		FROM tracked_events e WHERE e.world_id=?1 AND e.source='logs' AND e.kind='character.created'
		  AND e.ts>=?2 AND e.ts<?3 AND (?5 = '' OR e.actor=?5)
		UNION ALL
		SELECT e.actor, e.ts, e.id, 1 AS stage, CAST(json_extract(CASE WHEN json_valid(e.payload) THEN e.payload ELSE '{}' END, '$.zombie_kills') AS INTEGER),
			COALESCE(json_extract(CASE WHEN json_valid(e.payload) THEN e.payload ELSE '{}' END, '$.character_name'), ''),
			COALESCE(json_extract(CASE WHEN json_valid(e.payload) THEN e.payload ELSE '{}' END, '$.driver_sample'), '')
		FROM tracked_events e WHERE e.world_id=?1 AND e.source='logs' AND e.kind='player.zombie_kill_snapshot'
		  AND e.ts>=?2 AND e.ts<?3 AND (?5 = '' OR e.actor=?5)
		UNION ALL
		SELECT d.player_id, COALESCE(e.ts, d.died_at), d.id, 2, d.zombie_kills,
			COALESCE(json_extract(CASE WHEN json_valid(e.payload) THEN e.payload ELSE '{}' END, '$.character_name'), ''), ''
		FROM deaths_in_range d LEFT JOIN tracked_events e ON e.id=d.final_event_id
		WHERE COALESCE(e.ts,d.died_at)>=?2 AND COALESCE(e.ts,d.died_at)<?3
		UNION ALL
		SELECT e.actor, e.ts, e.id, 3, NULL, '', e.kind
		FROM tracked_events e WHERE e.world_id=?1 AND e.source='logs'
		  AND e.kind IN ('player.vehicle_zombie_hit','player.disconnected','player.connected')
		  AND e.ts>=?2 AND e.ts<?3 AND (?5 = '' OR e.actor=?5)
	)
	SELECT o.actor, substr(COALESCE(NULLIF(p.display_name,''),o.actor),1,80), o.stage, o.kills, substr(o.name,1,128), o.sample
	FROM observations o LEFT JOIN tracked_players p ON p.world_id=?1 AND p.id=o.actor
	ORDER BY o.actor, o.ts, o.stage, o.id`

type killQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// PlayerRoadkills counts completed drives for one account within a world and
// the supplied half-open interval. It uses the same evidence as the recap.
func PlayerRoadkills(ctx context.Context, db *sql.DB, world, player string, start, end int64) (int64, error) {
	facts := Facts{World: world, Start: time.UnixMilli(start), End: time.UnixMilli(end)}
	err := facts.collectKills(ctx, db, player)
	return facts.likelyRoadkillTotal, err
}

func (f *Facts) collectKills(ctx context.Context, q killQueryer, actor string) error {
	rows, err := q.QueryContext(ctx, killObservations, f.World, f.Start.UnixMilli(),
		f.End.UnixMilli(), ingest.DeathMergeWindow.Milliseconds(), actor)
	if err != nil {
		return err
	}
	defer rows.Close()

	var highlights []KillHighlight
	var life killLife
	var priorActor string
	commit := func() {
		if kills := life.latest - life.baseline.Int64; life.baseline.Valid && kills > 0 {
			roadkills := min(kills, life.roadkills)
			highlights = append(highlights, KillHighlight{Player: life.player, Character: life.name, Kills: kills, LikelyRoadkills: roadkills})
			f.ZombieKills += kills
			f.likelyRoadkillTotal += roadkills
		}
	}
	for rows.Next() {
		var actor, player, name, sample string
		var stage int
		var observed sql.NullInt64
		if err := rows.Scan(&actor, &player, &stage, &observed, &name, &sample); err != nil {
			return err
		}
		if actor != priorActor || stage == 0 {
			commit()
			life, priorActor = killLife{player: player}, actor
		}
		if stage == 3 {
			if sample == "player.vehicle_zombie_hit" {
				life.driverHit = life.driverTally.Valid
			} else {
				life.driverTally.Valid = false
			}
			continue
		}
		if name != "" {
			if life.name != "" && life.name != name {
				life.driverTally.Valid = false
			}
			life.name = name
		}
		if stage == 1 && observed.Valid && life.driverTally.Valid {
			if observed.Int64 < life.driverTally.Int64 {
				life.driverTally.Valid = false
			} else {
				// Use hits as a presence signal for a tally interval.
				// Packet count never contributes to the kill count.
				if life.driverHit {
					life.driverKills += observed.Int64 - life.driverTally.Int64
				}
				life.driverTally = observed
				life.driverHit = false
			}
		}
		switch sample {
		case "driver_enter":
			life.driverTally = observed
			life.driverHit = false
			life.driverKills = 0
		case "driver_exit":
			if observed.Valid && life.driverTally.Valid {
				life.roadkills += life.driverKills
			}
			life.driverTally.Valid = false
		}
		if observed.Valid {
			if !life.baseline.Valid {
				// A running total first seen inside the window gives us a
				// baseline. Only a recorded creation supplies an initial zero.
				life.baseline = observed
			}
			if stage == 2 {
				life.latest = observed.Int64
			} else {
				life.latest = max(life.latest, observed.Int64)
			}
		}
		if stage == 2 {
			commit()
			life = killLife{player: player}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	commit()
	slices.SortStableFunc(highlights, func(a, b KillHighlight) int {
		if a.Kills != b.Kills {
			if a.Kills > b.Kills {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Player, b.Player)
	})
	f.KillHighlights = highlights[:min(len(highlights), killHighlights)]
	return nil
}
