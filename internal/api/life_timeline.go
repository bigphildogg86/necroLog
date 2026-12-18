package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/Dmetrikx/necrolog/internal/report"
)

const lifeTimelineLimit = 60

// A pause longer than five minutes starts a new group of timeline actions.
const activityRunGapMillis = 5 * 60 * 1000

type lifeTimelinePage struct {
	Items             []json.RawMessage `json:"items"`
	Offset            int64             `json:"offset"`
	Limit             int               `json:"limit"`
	HasOlder          bool              `json:"has_older"`
	PartialEncounters bool              `json:"partial_encounters,omitempty"`
}

// Use the same boundaries as the selected life. Provide a bounded page, ordered
// chronologically, without exposing raw log payloads or private injury entries.
func (h *DashboardHandler) lifeTimeline(ctx context.Context, world, player string, start, end, offset int64) (*lifeTimelinePage, error) {
	tx, err := h.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	encounters, partial, err := report.PlayerEncounters(ctx, tx, world, player, start, end)
	if err != nil {
		return nil, err
	}
	type pin struct {
		Start, End int64
		Hits       int
		X, Y       float64
	}
	pins := make([]pin, 0, len(encounters))
	for _, entry := range encounters {
		pins = append(pins, pin{Start: entry.Start.UnixMilli(), End: entry.End.UnixMilli(), Hits: entry.Hits, X: entry.X, Y: entry.Y})
	}
	encoded, err := json.Marshal(pins)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, lifeTimelineQuery, world, player, start, end, string(encoded), lifeTimelineLimit+1, offset, activityRunGapMillis)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := &lifeTimelinePage{Items: []json.RawMessage{}, Limit: lifeTimelineLimit, Offset: offset, PartialEncounters: partial}
	for rows.Next() {
		var item []byte
		if err := rows.Scan(&item); err != nil {
			return nil, err
		}
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	page.HasOlder = len(page.Items) > lifeTimelineLimit
	page.Items = page.Items[:min(len(page.Items), lifeTimelineLimit)]
	slices.Reverse(page.Items)
	return page, tx.Commit()
}

const lifeTimelineQuery = `
	WITH observations AS (
		SELECT id, ts, kind, CASE WHEN json_valid(payload) THEN payload ELSE '{}' END AS data
		FROM tracked_events
		WHERE world_id=?1 AND actor=?2 AND source='logs' AND ts>=?3 AND ts<?4
		  AND kind IN ('skill.snapshot','skill.level_changed','player.zombie_kill_snapshot','player.book_pages')
	), points AS (
		SELECT *, CASE WHEN json_type(data,'$.x') IN ('integer','real') AND json_type(data,'$.y') IN ('integer','real')
			AND abs(json_extract(data,'$.x'))<=1000000 AND abs(json_extract(data,'$.y'))<=1000000
			THEN json_object('x',json_extract(data,'$.x'),'y',json_extract(data,'$.y')) ELSE '{}' END AS point
		FROM observations
	), skill_levels AS (
		SELECT p.id,p.ts,p.kind,p.point,s.key AS perk,s.value AS level,
			LAG(s.value) OVER (PARTITION BY s.key ORDER BY p.ts,p.id) AS previous
		FROM points p, json_each(p.data,'$.skills') s
		WHERE p.kind IN ('skill.snapshot','skill.level_changed') AND s.type='integer' AND s.value BETWEEN 0 AND 10
		  AND length(s.key) BETWEEN 1 AND 40 AND s.key GLOB '[A-Za-z]*' AND s.key NOT GLOB '*[^A-Za-z0-9_]*'
	), tallies AS (
		SELECT id,ts,point,CAST(json_extract(data,'$.zombie_kills') AS INTEGER) AS kills
		FROM points WHERE kind='player.zombie_kill_snapshot'
		  AND json_extract(data,'$.zombie_kills') IS NOT NULL
	), kill_progress AS (
		SELECT *, MAX(kills) OVER (ORDER BY ts,id ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING) AS previous
		FROM tallies WHERE kills>=0
	), reading AS (
		SELECT id,ts,point,json_extract(data,'$.book_type') AS book_type,substr(json_extract(data,'$.title'),1,128) AS title,
			CAST(json_extract(data,'$.before') AS INTEGER) AS before_page,
			CAST(json_extract(data,'$.page') AS INTEGER) AS page,
			CAST(json_extract(data,'$.length') AS INTEGER) AS length
		FROM points WHERE kind='player.book_pages'
	), reading_progress AS (
		SELECT *, MAX(page) OVER (PARTITION BY book_type ORDER BY ts,id
			ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING) AS previous
		FROM reading WHERE book_type<>'' AND before_page>=0 AND page>before_page AND page<=length
	), timeline AS (
		SELECT ts,id,perk AS tie,0 AS rank,perk AS series,previous AS start_value,level AS end_value,
			json_patch(json_object('kind','skill','at',ts,'perk',perk,'level',level,'previous_level',previous),point) AS item
		FROM skill_levels WHERE kind='skill.level_changed' AND level>0 AND (previous IS NULL OR level>previous)
		UNION ALL
		SELECT ts,id,'',1,'kills',previous,kills,
			json_patch(json_object('kind','kills','at',ts,'total',kills,'previous_total',previous),point)
		FROM kill_progress WHERE kills>0 AND (previous IS NULL OR kills>previous)
		UNION ALL
		SELECT ts,id,'',2,book_type,MAX(before_page,COALESCE(previous,0)),page,
			json_patch(json_object('kind','reading','at',ts,'title',COALESCE(NULLIF(title,''),book_type),
				'pages',page,'previous_pages',MAX(before_page,COALESCE(previous,0)),'length',length),point)
		FROM reading_progress WHERE page>MAX(before_page,COALESCE(previous,0))
		UNION ALL
		SELECT json_extract(value,'$.Start'),key,'',3,NULL,NULL,NULL,
			json_object('kind','encounter','at',json_extract(value,'$.Start'),'end',json_extract(value,'$.End'),
				'hits',json_extract(value,'$.Hits'),'x',json_extract(value,'$.X'),'y',json_extract(value,'$.Y'))
		FROM json_each(?5)
	), boundaries AS (
		SELECT *, CASE WHEN series IS NOT NULL
			AND rank=LAG(rank) OVER chronological AND series=LAG(series) OVER chronological
			AND start_value=LAG(end_value) OVER chronological
			AND (rank<>2 OR json_extract(item,'$.length')=LAG(json_extract(item,'$.length')) OVER chronological)
			AND ts-LAG(ts) OVER chronological<=?8 THEN 0 ELSE 1 END AS boundary
		FROM timeline WINDOW chronological AS (ORDER BY ts,rank,id,tie)
	), runs AS (
		SELECT *, SUM(boundary) OVER (ORDER BY ts,rank,id,tie ROWS UNBOUNDED PRECEDING) AS run_id
		FROM boundaries
	), summaries AS (
		SELECT *, FIRST_VALUE(ts) OVER run AS started, FIRST_VALUE(start_value) OVER run AS initial,
			ROW_NUMBER() OVER (PARTITION BY run_id ORDER BY ts DESC,rank DESC,id DESC,tie DESC) AS newest
		FROM runs WINDOW run AS (PARTITION BY run_id ORDER BY ts,rank,id,tie)
	)
	SELECT CASE WHEN boundary=1 THEN item ELSE json_set(item,'$.at',started,'$.end',ts,
		CASE rank WHEN 0 THEN '$.previous_level' WHEN 1 THEN '$.previous_total' ELSE '$.previous_pages' END,initial) END
	FROM summaries WHERE newest=1 ORDER BY started DESC,rank DESC,id DESC,tie DESC LIMIT ?6 OFFSET ?7`
