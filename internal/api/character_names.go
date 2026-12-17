package api

import (
	"context"

	"github.com/Dmetrikx/necrolog/internal/ingest"
)

// Use the same time tolerance as death ingestion to attach a mod observation
// to the merged death. The final observation belongs to the character that died.
func (h *DashboardHandler) deathCharacterNames(ctx context.Context, world, player string) (map[int64]string, error) {
	rows, err := h.db.QueryContext(ctx, `
		WITH recent_deaths AS (
			SELECT id, died_at FROM deaths WHERE world_id=?1 AND player_id=?2 ORDER BY died_at DESC, id DESC LIMIT 50
		), named AS (
			SELECT d.id, json_extract(e.payload, '$.character_name') AS name,
				ROW_NUMBER() OVER (PARTITION BY d.id ORDER BY ABS(e.ts-d.died_at), e.id DESC) AS match_rank
			FROM recent_deaths d JOIN events e ON e.world_id=?1 AND e.actor=?2
				AND e.kind='player.died' AND e.source='logs'
				AND e.ts BETWEEN d.died_at-?3 AND d.died_at+?3
			WHERE NULLIF(json_extract(e.payload, '$.character_name'), '') IS NOT NULL
		)
		SELECT id, name FROM named WHERE match_rank=1`, world, player, ingest.DeathMergeWindow.Milliseconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := make(map[int64]string)
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		names[id] = name
	}
	return names, rows.Err()
}
