// Package learning summarizes observed reading and television exposure.
package learning

import (
	"context"
	"database/sql"
)

const KindReading = "player.book_pages"
const KindTV = "player.tv_exposure"

type Activity struct {
	Player    string `json:"player"`
	Pages     int64  `json:"pages_read,omitempty"`
	Finished  int64  `json:"books_finished,omitempty"`
	TVSeconds int64  `json:"tv_exposure_game_seconds,omitempty"`
}

type Book struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Page   int64  `json:"page"`
	Length int64  `json:"length"`
}

type Profile struct {
	Activity Activity `json:"activity"`
	Books    []Book   `json:"books,omitempty"`
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// reading includes older observations to avoid crediting the same pages twice
// after a counter reset. A death starts a new history for that player's books.
const reading = `
	WITH reads AS (
		SELECT e.id, e.ts, e.actor,
			json_extract(e.payload, '$.book_type') AS book_type,
			CAST(json_extract(e.payload, '$.before') AS INTEGER) AS before_page,
			CAST(json_extract(e.payload, '$.page') AS INTEGER) AS page,
			CAST(json_extract(e.payload, '$.length') AS INTEGER) AS length,
			(SELECT MAX(d.died_at) FROM tracked_deaths d
			 WHERE d.world_id=e.world_id AND d.player_id=e.actor AND d.died_at<e.ts) AS life
		FROM tracked_events e
		WHERE e.world_id=?1 AND e.kind='player.book_pages' AND e.source='logs'
			AND (?2='' OR e.actor=?2) AND e.ts<?4
	), progress AS (
		SELECT *, MAX(page) OVER (PARTITION BY actor, life, book_type
			ORDER BY ts, id ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING) AS prior_page
		FROM reads
	), exposure AS (
		SELECT actor, ts, CAST(json_extract(payload, '$.game_seconds') AS INTEGER) AS seconds,
			CAST(json_extract(payload, '$.elapsed_ms') AS INTEGER) AS elapsed
		FROM tracked_events WHERE world_id=?1 AND kind='player.tv_exposure' AND source='logs'
			AND (?2='' OR actor=?2) AND ts>?3 AND ts<=?4+10000
	), totals AS (
		SELECT actor, MAX(page-MAX(before_page, COALESCE(prior_page,0)),0) AS pages,
			CASE WHEN page=length AND MAX(before_page, COALESCE(prior_page,0))<length THEN 1 ELSE 0 END AS finished,
			0.0 AS seconds
		FROM progress WHERE ts>=?3 AND ts<?4
		UNION ALL
		SELECT actor, 0, 0, 1.0*seconds*MAX(0,MIN(ts,?4)-MAX(ts-elapsed,?3))/elapsed
		FROM exposure WHERE elapsed BETWEEN 1 AND 10000
	)
	SELECT substr(COALESCE(NULLIF(p.display_name,''),t.actor),1,80),
		SUM(t.pages), SUM(t.finished), CAST(SUM(t.seconds) AS INTEGER)
	FROM totals t LEFT JOIN tracked_players p ON p.world_id=?1 AND p.id=t.actor
	GROUP BY t.actor, p.display_name
	HAVING SUM(t.pages)>0 OR SUM(t.finished)>0 OR SUM(t.seconds)>=1
	ORDER BY SUM(t.pages) DESC, SUM(t.seconds) DESC, t.actor LIMIT 12`

func InWindow(ctx context.Context, q queryer, world string, start, end int64) ([]Activity, error) {
	return collect(ctx, q, world, "", start, end)
}

func collect(ctx context.Context, q queryer, world, player string, start, end int64) ([]Activity, error) {
	rows, err := q.QueryContext(ctx, reading, world, player, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []Activity
	for rows.Next() {
		var item Activity
		if err := rows.Scan(&item.Player, &item.Pages, &item.Finished, &item.TVSeconds); err != nil {
			return nil, err
		}
		entries = append(entries, item)
	}
	return entries, rows.Err()
}

func ForPlayer(ctx context.Context, db *sql.DB, world, id string) (*Profile, error) {
	// A large finite end avoids overflow when the query adds the TV interval.
	return ForPeriod(ctx, db, world, id, 0, 1<<62)
}

// ForPeriod reports observations and book progress recorded during one life.
func ForPeriod(ctx context.Context, db *sql.DB, world, id string, start, end int64) (*Profile, error) {
	entries, err := collect(ctx, db, world, id, start, end)
	if err != nil || len(entries) == 0 {
		return nil, err
	}
	result := Profile{Activity: entries[0]}
	rows, err := db.QueryContext(ctx, `
		WITH latest AS (
			SELECT payload, ts, ROW_NUMBER() OVER (PARTITION BY json_extract(payload,'$.book_type')
				ORDER BY ts DESC, id DESC) AS recent
			FROM tracked_events WHERE world_id=? AND actor=? AND kind='player.book_pages' AND source='logs' AND ts>=? AND ts<?
		)
		SELECT json_extract(payload,'$.book_type'), json_extract(payload,'$.title'),
			CAST(json_extract(payload,'$.page') AS INTEGER), CAST(json_extract(payload,'$.length') AS INTEGER)
		FROM latest WHERE recent=1 ORDER BY ts DESC LIMIT 8`, world, id, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var book Book
		if err := rows.Scan(&book.Type, &book.Title, &book.Page, &book.Length); err != nil {
			return nil, err
		}
		result.Books = append(result.Books, book)
	}
	return &result, rows.Err()
}
