package survivor

import (
	"context"
	"database/sql"
	"time"
)

const (
	KindInjury     = "survivor.injuries"
	KindTravel     = "survivor.travel_mode"
	KindXP         = "survivor.xp_gain"
	KindRecipe     = "survivor.recipe_learned"
	KindOccupation = "survivor.occupation"
	KindMedia      = "survivor.media_training"
)

type Observation struct {
	Player  string    `json:"player"`
	At      time.Time `json:"observed_at"`
	Kind    string    `json:"kind"`
	Mode    string    `json:"mode,omitempty"`
	Perk    string    `json:"perk,omitempty"`
	XP      float64   `json:"xp,omitempty"`
	Label   string    `json:"label,omitempty"`
	MediaID string    `json:"media_id,omitempty"`
}

type Injury struct {
	Player    string    `json:"player"`
	At        time.Time `json:"observed_at"`
	Bites     int       `json:"bites"`
	Scratches int       `json:"scratches"`
	Bleeding  int       `json:"bleeding"`
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func Observations(ctx context.Context, q queryer, world, actor string, start, end int64) ([]Observation, error) {
	rows, err := q.QueryContext(ctx, `
		WITH observations AS (
			SELECT e.id,e.actor,e.ts,e.kind,e.payload,
				ROW_NUMBER() OVER(PARTITION BY e.actor,e.kind ORDER BY e.ts DESC,e.id DESC) AS recent
			FROM tracked_events e
			WHERE e.world_id=?1 AND (?2='' OR e.actor=?2) AND e.ts>=?3 AND e.ts<?4 AND e.source='logs'
			  AND e.kind IN ('survivor.travel_mode','survivor.xp_gain','survivor.recipe_learned','survivor.occupation','survivor.media_training')
			  AND json_valid(e.payload)
		)
		SELECT substr(COALESCE(NULLIF(p.display_name,''),o.actor),1,80),o.ts,o.kind,
			COALESCE(json_extract(o.payload,'$.mode'),''),
			COALESCE(json_extract(o.payload,'$.perk'),''),
			CAST(COALESCE(json_extract(o.payload,'$.xp_milli'),0) AS REAL)/1000.0,
			COALESCE(json_extract(o.payload,'$.label'),''),
			COALESCE(json_extract(o.payload,'$.media_id'),'')
		FROM observations o LEFT JOIN tracked_players p ON p.world_id=?1 AND p.id=o.actor
		WHERE o.recent <= CASE WHEN o.kind='survivor.occupation' THEN 1 ELSE 4 END
		ORDER BY o.recent, o.ts DESC,o.id DESC LIMIT 24`, world, actor, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Observation
	for rows.Next() {
		var o Observation
		var ts int64
		if err := rows.Scan(&o.Player, &ts, &o.Kind, &o.Mode, &o.Perk, &o.XP, &o.Label, &o.MediaID); err != nil {
			return nil, err
		}
		o.At = time.UnixMilli(ts).UTC()
		result = append(result, o)
	}
	return result, rows.Err()
}

// Injuries is only consumed by authenticated administrative views. It is
// deliberately separate from public observations and serialized report facts.
func Injuries(ctx context.Context, q queryer, world, actor string, start, end int64) ([]Injury, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT substr(COALESCE(NULLIF(p.display_name,''),e.actor),1,80),e.ts,
			CAST(json_extract(e.payload,'$.bites') AS INTEGER),
			CAST(json_extract(e.payload,'$.scratches') AS INTEGER),
			CAST(json_extract(e.payload,'$.bleeding') AS INTEGER)
		FROM tracked_events e LEFT JOIN tracked_players p ON p.world_id=e.world_id AND p.id=e.actor
		WHERE e.world_id=?1 AND (?2='' OR e.actor=?2) AND e.ts>=?3 AND e.ts<?4
		  AND e.source='logs' AND e.kind='survivor.injuries' AND json_valid(e.payload)
		ORDER BY e.ts DESC,e.id DESC LIMIT 20`, world, actor, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Injury
	for rows.Next() {
		var item Injury
		var ts int64
		if err := rows.Scan(&item.Player, &ts, &item.Bites, &item.Scratches, &item.Bleeding); err != nil {
			return nil, err
		}
		item.At = time.UnixMilli(ts).UTC()
		result = append(result, item)
	}
	return result, rows.Err()
}
