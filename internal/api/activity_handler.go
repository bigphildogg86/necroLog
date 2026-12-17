package api

import (
	"database/sql"
	"net/http"

	"github.com/Dmetrikx/necrolog/internal/ingest"
	"github.com/Dmetrikx/necrolog/internal/repository"
)

type activityRow struct {
	ID        int64    `json:"id"`
	Time      int64    `json:"ts"`
	Kind      string   `json:"kind"`
	Actor     string   `json:"actor"`
	Source    string   `json:"source"`
	Character string   `json:"character_name,omitempty"`
	X         *float64 `json:"x,omitempty"`
	Y         *float64 `json:"y,omitempty"`
}

// Activity shows canonical death records alongside the other recorded events.
// Raw log entries remain available through Events.
func (h *DashboardHandler) Activity(w http.ResponseWriter, r *http.Request) {
	world, ok := h.requestedWorld(w, r)
	if !ok {
		return
	}
	query, ok := readTableQuery(w, r, map[string][]string{
		"when": {"ts"}, "kind": {"kind_label COLLATE NOCASE"},
		"survivor": {"actor COLLATE NOCASE", "character COLLATE NOCASE"}, "source": {"source COLLATE NOCASE"},
		"location": {"x", "y"},
	}, "ts DESC, id DESC", "id DESC")
	if !ok {
		return
	}
	kind := r.URL.Query().Get("kind")
	records := `
		WITH activity AS (
			SELECT e.id, e.ts, e.kind, COALESCE(NULLIF(p.display_name,''),e.actor) AS actor, e.source, e.actor AS player_id,
				CASE WHEN e.source='logs' AND e.kind IN (
					'player.connected','player.disconnected','player.login','character.created',
					'skill.snapshot','skill.level_changed','player.zombie_attack','player.vehicle_zombie_hit'
				) AND json_valid(e.payload) THEN e.payload END AS point
			FROM tracked_events e LEFT JOIN tracked_players p ON p.world_id=e.world_id AND p.id=e.actor
			WHERE e.world_id=:world AND e.kind NOT IN ('player.died','survivor.injuries') AND (:kind='' OR e.kind=:kind)
			UNION ALL
			SELECT -d.id, d.died_at, 'player.died', COALESCE(NULLIF(p.display_name,''),d.player_id), 'logs', d.player_id,
			       json_object('x',d.x,'y',d.y)
			FROM tracked_deaths d LEFT JOIN tracked_players p ON p.world_id=d.world_id AND p.id=d.player_id
			WHERE d.world_id=:world AND :kind IN ('','player.died')
		), coordinates AS (
			SELECT a.*,
				CASE WHEN json_type(point,'$.x') IN ('integer','real') THEN json_extract(point,'$.x') END AS raw_x,
				CASE WHEN json_type(point,'$.y') IN ('integer','real') THEN json_extract(point,'$.y') END AS raw_y
			FROM activity a
		), records AS (
			SELECT a.*,
				CASE WHEN abs(raw_x)<=1000000 AND abs(raw_y)<=1000000 THEN raw_x END AS x,
				CASE WHEN abs(raw_x)<=1000000 AND abs(raw_y)<=1000000 THEN raw_y END AS y,
				CASE a.kind
				WHEN 'player.connected' THEN 'Connected' WHEN 'player.disconnected' THEN 'Disconnected'
				WHEN 'player.died' THEN 'Death' WHEN 'skill.snapshot' THEN 'Skill snapshot'
				WHEN 'character.created' THEN 'Character created'
				ELSE replace(replace(a.kind,'.',' '),'_',' ') END AS kind_label,
			CASE WHEN a.player_id='' THEN NULL WHEN a.kind='player.died' THEN
				` + repository.DeathCharacterNameExpression(":world", "a.player_id", "a.ts", ":tolerance") + `
			ELSE ` + repository.CharacterNameExpression(":world", "a.player_id", "a.ts", "a.ts") + ` END AS character
			FROM coordinates a
		)`
	args := []any{sql.Named("world", world), sql.Named("kind", kind), sql.Named("tolerance", ingest.DeathMergeWindow.Milliseconds())}
	items := []activityRow{}
	total, err := query.read(r.Context(), h.db, records,
		searchableSurvivor("actor")+`||' '||kind_label||' '||kind||' '||source||' '||COALESCE(datetime(ts/1000,'unixepoch'),'')
		||CASE WHEN x IS NOT NULL THEN ' '||printf('%d, %d',floor(x+0.5),floor(y+0.5)) ELSE '' END`,
		`id,ts,kind,actor,source,COALESCE(character,''),x,y`, args, func(rows *sql.Rows) error {
			var row activityRow
			if err := rows.Scan(&row.ID, &row.Time, &row.Kind, &row.Actor, &row.Source, &row.Character, &row.X, &row.Y); err != nil {
				return err
			}
			items = append(items, row)
			return nil
		})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}
