package api

import "net/http"

type activityRow struct {
	ID     int64  `json:"id"`
	Time   int64  `json:"ts"`
	Kind   string `json:"kind"`
	Actor  string `json:"actor"`
	Source string `json:"source"`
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
			SELECT id, ts, kind, actor, source FROM tracked_events
			WHERE world_id=?1 AND kind NOT IN ('player.died','survivor.injuries') AND (?2='' OR kind=?2)
			UNION ALL
			SELECT -d.id, d.died_at, 'player.died', COALESCE(NULLIF(p.display_name,''),d.player_id), 'logs'
			FROM tracked_deaths d LEFT JOIN tracked_players p ON p.world_id=d.world_id AND p.id=d.player_id
			WHERE d.world_id=?1 AND ?2 IN ('','player.died')
		), page AS (
			SELECT * FROM activity ORDER BY ts DESC, id DESC LIMIT ?3 OFFSET ?4
		), counts AS (
			SELECT COUNT(*) AS total FROM activity
		)
		SELECT COALESCE(id,0), COALESCE(ts,0), COALESCE(kind,''), COALESCE(actor,''), COALESCE(source,''), total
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
		if err := rows.Scan(&row.ID, &row.Time, &row.Kind, &row.Actor, &row.Source, &total); err != nil {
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
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}
