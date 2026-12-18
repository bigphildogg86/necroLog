package api

import (
	"database/sql"
	"encoding/json"
	"net/http"

	"github.com/Dmetrikx/necrolog/internal/ingest"
	"github.com/Dmetrikx/necrolog/internal/repository"
)

type activityRow struct {
	ID        int64            `json:"id"`
	Time      int64            `json:"ts"`
	Kind      string           `json:"kind"`
	Actor     string           `json:"actor"`
	Source    string           `json:"source"`
	Character string           `json:"character_name,omitempty"`
	X         *float64         `json:"x,omitempty"`
	Y         *float64         `json:"y,omitempty"`
	Reading   *activityReading `json:"reading,omitempty"`
}

type activityReading struct {
	Title string `json:"title"`
	First int    `json:"first"`
	Last  int    `json:"last"`
	End   int64  `json:"end"`
}

// Activity shows canonical death records alongside the other recorded events.
// Raw log entries remain available through Events.
func (h *DashboardHandler) Activity(w http.ResponseWriter, r *http.Request) {
	world, ok := h.requestedWorld(w, r)
	if !ok {
		return
	}
	query, ok := readTableQuery(w, r, map[string][]string{
		"when": {"started"}, "kind": {"kind_label COLLATE NOCASE"},
		"survivor": {"actor COLLATE NOCASE", "character COLLATE NOCASE"}, "source": {"source COLLATE NOCASE"},
		"location": {"x", "y"},
	}, "started DESC, id DESC", "id DESC")
	if !ok {
		return
	}
	kind := r.URL.Query().Get("kind")
	records := `
		WITH activity AS (
			SELECT e.id, e.ts, e.kind, COALESCE(NULLIF(p.display_name,''),e.actor) AS actor, e.source, e.actor AS player_id,
				CASE WHEN e.source='logs' AND e.kind='player.book_pages' AND json_valid(e.payload) THEN e.payload END AS book,
				CASE WHEN e.source='logs' AND e.kind IN (
					'player.connected','player.disconnected','player.login','character.created',
					'skill.snapshot','skill.level_changed','player.zombie_attack','player.vehicle_zombie_hit'
				) AND json_valid(e.payload) THEN e.payload END AS point
			FROM tracked_events e LEFT JOIN tracked_players p ON p.world_id=e.world_id AND p.id=e.actor
			WHERE e.world_id=:world AND e.kind NOT IN ('player.died','survivor.injuries') AND (:kind IN ('','player.book_pages') OR e.kind=:kind)
			UNION ALL
			SELECT -d.id, d.died_at, 'player.died', COALESCE(NULLIF(p.display_name,''),d.player_id), 'logs', d.player_id, NULL,
			       json_object('x',d.x,'y',d.y)
			FROM tracked_deaths d LEFT JOIN tracked_players p ON p.world_id=d.world_id AND p.id=d.player_id
			WHERE d.world_id=:world AND :kind IN ('','player.died','player.book_pages')
		), book_progress AS (
			SELECT *, NULLIF(json_extract(book,'$.book_type'),'') AS book_type,
				substr(json_extract(book,'$.title'),1,128) AS book_title,
				CAST(json_extract(book,'$.before') AS INTEGER) AS before_page,
				CAST(json_extract(book,'$.page') AS INTEGER) AS page,
				CAST(json_extract(book,'$.length') AS INTEGER) AS book_length
			FROM activity
		), boundaries AS (
			SELECT *, CASE WHEN book_type=LAG(book_type) OVER chronological
				AND book_length=LAG(book_length) OVER chronological
				AND before_page>=0 AND page>before_page AND page<=book_length
				AND LAG(before_page) OVER chronological>=0
				AND before_page BETWEEN LAG(before_page) OVER chronological AND LAG(page) OVER chronological
				AND page>=LAG(page) OVER chronological
				AND ts-LAG(ts) OVER chronological<=:run_gap THEN 0 ELSE 1 END AS boundary
			FROM book_progress
			WINDOW chronological AS (PARTITION BY player_id ORDER BY ts,id)
		), runs AS (
			SELECT *, SUM(boundary) OVER (PARTITION BY player_id ORDER BY ts,id ROWS UNBOUNDED PRECEDING) AS run_id
			FROM boundaries
		), summaries AS (
			SELECT *, FIRST_VALUE(ts) OVER run AS started, FIRST_VALUE(before_page) OVER run AS initial_page,
				ROW_NUMBER() OVER (PARTITION BY player_id,run_id ORDER BY ts DESC,id DESC) AS newest
			FROM runs WINDOW run AS (PARTITION BY player_id,run_id ORDER BY ts,id)
		), coordinates AS (
			SELECT a.*,
				CASE WHEN json_type(point,'$.x') IN ('integer','real') THEN json_extract(point,'$.x') END AS raw_x,
				CASE WHEN json_type(point,'$.y') IN ('integer','real') THEN json_extract(point,'$.y') END AS raw_y
			FROM summaries a WHERE newest=1 AND (:kind='' OR kind=:kind)
		), records AS (
			SELECT a.*,
				CASE WHEN abs(raw_x)<=1000000 AND abs(raw_y)<=1000000 THEN raw_x END AS x,
				CASE WHEN abs(raw_x)<=1000000 AND abs(raw_y)<=1000000 THEN raw_y END AS y,
				CASE a.kind
				WHEN 'player.connected' THEN 'Connected' WHEN 'player.disconnected' THEN 'Disconnected'
				WHEN 'player.died' THEN 'Death' WHEN 'skill.snapshot' THEN 'Skill snapshot'
				WHEN 'character.created' THEN 'Character created' WHEN 'player.book_pages' THEN 'Reading'
				ELSE replace(replace(a.kind,'.',' '),'_',' ') END AS kind_label,
			CASE WHEN a.player_id='' THEN NULL WHEN a.kind='player.died' THEN
				` + repository.DeathCharacterNameExpression(":world", "a.player_id", "a.ts", ":tolerance") + `
			ELSE ` + repository.CharacterNameExpression(":world", "a.player_id", "a.ts", "a.ts") + ` END AS character
			FROM coordinates a
		)`
	args := []any{sql.Named("world", world), sql.Named("kind", kind), sql.Named("tolerance", ingest.DeathMergeWindow.Milliseconds()), sql.Named("run_gap", activityRunGapMillis)}
	items := []activityRow{}
	total, err := query.read(r.Context(), h.db, records,
		searchableSurvivor("actor")+`||' '||kind_label||' '||kind||' '||source||' '||COALESCE(datetime(ts/1000,'unixepoch'),'')
		||' '||COALESCE(book_title,book_type,'')||CASE WHEN x IS NOT NULL THEN ' '||printf('%d, %d',floor(x+0.5),floor(y+0.5)) ELSE '' END`,
		`id,started,kind,actor,source,COALESCE(character,''),x,y,
		CASE WHEN book_type IS NOT NULL AND initial_page>=0 AND page>initial_page AND page<=book_length THEN
			json_object('title',COALESCE(NULLIF(book_title,''),book_type),'first',initial_page+1,'last',page,'end',ts) END`, args, func(rows *sql.Rows) error {
			var row activityRow
			var reading []byte
			if err := rows.Scan(&row.ID, &row.Time, &row.Kind, &row.Actor, &row.Source, &row.Character, &row.X, &row.Y, &reading); err != nil {
				return err
			}
			if reading != nil {
				if err := json.Unmarshal(reading, &row.Reading); err != nil {
					return err
				}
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
