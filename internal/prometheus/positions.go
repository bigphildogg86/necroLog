package prometheus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"time"
)

const (
	MaxPositionRange  = 7 * 24 * time.Hour
	maxPositionTracks = 256
	maxPositionPoints = 1200
	positionGapMillis = 60_000
)

type Position struct {
	At int64   `json:"at"`
	X  float64 `json:"x"`
	Y  float64 `json:"y"`
}

type PositionHistory struct {
	Tracks  [][]Position `json:"tracks"`
	Samples int          `json:"samples"`
}

type axisSeries map[string]map[int64]float64

func (c *Client) Positions(ctx context.Context, world, player string, start, end time.Time) (PositionHistory, error) {
	history, err := c.RecordedPositions(ctx, world, player, start, end)
	return samplePositionHistory(history), err
}

// RecordedPositions uses the same scrape pairs and gap boundaries as the map
// before reducing the number of points for display.
func (c *Client) RecordedPositions(ctx context.Context, world, player string, start, end time.Time) (PositionHistory, error) {
	history := PositionHistory{Tracks: [][]Position{}}
	if c == nil {
		return history, nil
	}
	duration := end.Sub(start)
	if duration <= 0 || duration > MaxPositionRange || world == "" || player == "" {
		return history, errors.New("invalid player position window")
	}
	type result struct {
		axis string
		data axisSeries
		err  error
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan result, 2)
	for _, axis := range []string{"player_x", "player_y"} {
		go func() {
			data, err := c.positionAxis(ctx, axis, world, player, start, end)
			results <- result{axis, data, err}
		}()
	}
	axes := make(map[string]axisSeries, 2)
	for range 2 {
		r := <-results
		if r.err != nil {
			return history, r.err
		}
		axes[r.axis] = r.data
	}
	return positionTracks(axes["player_x"], axes["player_y"]), nil
}

func (c *Client) positionAxis(ctx context.Context, axis, world, player string, start, end time.Time) (axisSeries, error) {
	// A raw range vector preserves real scrape times, including missing samples.
	query := fmt.Sprintf(`%s{world=%q,job=%q,name=%q}[%dms]`, axis, world, c.job, player, end.Sub(start).Milliseconds())
	params := url.Values{"query": {query}, "time": {strconv.FormatFloat(float64(end.UnixMilli())/1000, 'f', 3, 64)}}
	body, err := c.readQuery(ctx, "/api/v1/query", "matrix", params, 4<<20)
	if err != nil {
		return nil, err
	}
	data := make(axisSeries)
	for _, series := range body.Data.Result {
		labels := series.Metric
		if labels["world"] != world || labels["name"] != player || labels["job"] != c.job ||
			labels["__name__"] != axis || labels["id"] == "" || labels["instance"] == "" {
			continue
		}
		delete(labels, "__name__")
		identity, _ := json.Marshal(labels)
		points := make(map[int64]float64, len(series.Values))
		for _, pair := range series.Values {
			seconds, value, ok := sampleValues(pair)
			at := int64(math.Round(seconds * 1000))
			if ok && at > start.UnixMilli() && at <= end.UnixMilli() && math.Abs(value) <= 1e6 {
				points[at] = value
			}
		}
		data[string(identity)] = points
	}
	return data, nil
}

func positionTracks(x, y axisSeries) PositionHistory {
	history := PositionHistory{Tracks: [][]Position{}}
	for id, xs := range x {
		ys := y[id]
		points := make([]Position, 0, min(len(xs), len(ys)))
		for at, x := range xs {
			if y, ok := ys[at]; ok {
				points = append(points, Position{At: at, X: x, Y: y})
			}
		}
		slices.SortFunc(points, byPositionTime)
		history.Samples += len(points)
		first := 0
		for i := 1; i < len(points); i++ {
			if points[i].At-points[i-1].At > positionGapMillis {
				history.Tracks = append(history.Tracks, points[first:i])
				first = i
			}
		}
		if first < len(points) {
			history.Tracks = append(history.Tracks, points[first:])
		}
	}
	slices.SortFunc(history.Tracks, func(a, b []Position) int { return byPositionTime(a[0], b[0]) })
	return history
}

func samplePositionHistory(history PositionHistory) PositionHistory {
	if n := len(history.Tracks); n > maxPositionTracks {
		history.Tracks = history.Tracks[n-maxPositionTracks:]
	}
	edges, interior := 0, 0
	for _, track := range history.Tracks {
		edges += min(2, len(track))
		interior += max(0, len(track)-2)
	}
	if edges+interior <= maxPositionPoints {
		return history
	}
	for i, track := range history.Tracks {
		if len(track) > 2 {
			keep := 2 + (len(track)-2)*(maxPositionPoints-edges)/interior
			reduced := make([]Position, keep)
			for j := range reduced {
				reduced[j] = track[j*(len(track)-1)/(keep-1)]
			}
			history.Tracks[i] = reduced
		}
	}
	return history
}

func byPositionTime(a, b Position) int {
	switch {
	case a.At < b.At:
		return -1
	case a.At > b.At:
		return 1
	default:
		return 0
	}
}
