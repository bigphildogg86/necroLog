package repository

import (
	"context"
	"database/sql"
	"slices"
)

type LogPosition struct {
	At   int64    `json:"at"`
	X    float64  `json:"x"`
	Y    float64  `json:"y"`
	Z    *float64 `json:"z,omitempty"`
	Kind string   `json:"kind"`
}

// LogPositions returns the most recent coordinate-bearing events, ordered by time.
func LogPositions(ctx context.Context, db *sql.DB, world, player string, start, end int64) ([]LogPosition, bool, error) {
	const limit = 600
	rows, err := db.QueryContext(ctx, `
		WITH candidate AS (
			SELECT id, ts, kind, CASE WHEN json_valid(payload) THEN payload ELSE '{}' END AS point
			FROM tracked_events
			WHERE world_id = ? AND actor = ? AND source = 'logs' AND ts > ? AND ts <= ?
		)
		SELECT ts, kind, json_extract(point, '$.x'), json_extract(point, '$.y'),
		       CASE WHEN json_type(point, '$.z') IN ('integer', 'real') THEN json_extract(point, '$.z') END
		FROM candidate
		WHERE json_type(point, '$.x') IN ('integer', 'real')
		  AND json_type(point, '$.y') IN ('integer', 'real')
		  AND abs(json_extract(point, '$.x')) <= 1000000
		  AND abs(json_extract(point, '$.y')) <= 1000000
		ORDER BY ts DESC, id DESC
		LIMIT ?`, world, player, start, end, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	points := []LogPosition{}
	for rows.Next() {
		var point LogPosition
		if err := rows.Scan(&point.At, &point.Kind, &point.X, &point.Y, &point.Z); err != nil {
			return nil, false, err
		}
		points = append(points, point)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	truncated := len(points) > limit
	points = points[:min(len(points), limit)]
	slices.Reverse(points)
	return points, truncated, nil
}
