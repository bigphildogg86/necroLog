package api

import (
	"net/http"

	"github.com/Dmetrikx/necrolog/internal/ingest"
	"github.com/Dmetrikx/necrolog/internal/repository"
)

type activityRow struct {
	ID        int64  `json:"id"`
	Time      int64  `json:"ts"`
	Kind      string `json:"kind"`
	Actor     string `json:"actor"`
	Source    string `json:"source"`
	Character string `json:"character_name,omitempty"`
	playerID  string
}

// Activity shows canonical death records alongside the other recorded events.
// Raw log entries remain available through Events.
func (h *DashboardHandler) Activity(w http.ResponseWriter, r *http.Request) {
	world, ok := h.requestedWorld(w, r)
	if !ok {
		return
	}
	limit, offset := page(r)
	kind := r.URL.Query().Get("kind")
	rows, err := h.db.QueryContext(r.Context(), `
		WITH activity AS (
			SELECT e.id, e.ts, e.kind, COALESCE(NULLIF(p.display_name,''),e.actor) AS actor, e.source, e.actor AS player_id
			FROM tracked_events e LEFT JOIN tracked_players p ON p.world_id=e.world_id AND p.id=e.actor
			WHERE e.world_id=?1 AND e.kind NOT IN ('player.died','survivor.injuries') AND (?2='' OR e.kind=?2)
			UNION ALL
			SELECT -d.id, d.died_at, 'player.died', COALESCE(NULLIF(p.display_name,''),d.player_id), 'logs', d.player_id
			FROM tracked_deaths d LEFT JOIN tracked_players p ON p.world_id=d.world_id AND p.id=d.player_id
			WHERE d.world_id=?1 AND ?2 IN ('','player.died')
		), page AS (
			SELECT * FROM activity ORDER BY ts DESC, id DESC LIMIT ?3 OFFSET ?4
		), counts AS (
			SELECT COUNT(*) AS total FROM activity
		)
		SELECT COALESCE(id,0), COALESCE(ts,0), COALESCE(kind,''), COALESCE(actor,''), COALESCE(source,''), COALESCE(player_id,''), total
		FROM counts LEFT JOIN page ON 1=1 ORDER BY ts DESC, id DESC`, world, kind, limit, offset)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	items := []activityRow{}
	var total int64
	for rows.Next() {
		var row activityRow
		if err := rows.Scan(&row.ID, &row.Time, &row.Kind, &row.Actor, &row.Source, &row.playerID, &total); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if row.ID != 0 {
			items = append(items, row)
		}
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	rows.Close()
	for i := range items {
		row := &items[i]
		if row.playerID == "" {
			continue
		}
		if row.Kind == "player.died" {
			row.Character, err = repository.DeathCharacterName(r.Context(), h.db, world, row.playerID, row.Time, ingest.DeathMergeWindow.Milliseconds())
		} else {
			row.Character, err = repository.CharacterName(r.Context(), h.db, world, row.playerID, row.Time, row.Time)
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not load character names")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}
