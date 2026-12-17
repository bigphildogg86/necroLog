package report

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/Dmetrikx/necrolog/internal/prometheus"
)

const (
	movementSurvivorLimit = 12
	movementRouteLimit    = 3
	movementBudget        = 12 * time.Second
	maxTravelTilesPerSec  = 45
)

type MovementSource interface {
	RecordedPositions(ctx context.Context, world, player string, start, end time.Time) (prometheus.PositionHistory, error)
}

type MovementEvidence struct {
	SurvivorsWithRoutes int             `json:"survivors_with_observed_travel"`
	Routes              []MovementRoute `json:"longest_observed_routes,omitempty"`
	Partial             bool            `json:"partial_coverage,omitempty"`
}

type MovementRoute struct {
	Player        string     `json:"survivor"`
	DistanceTiles int        `json:"estimated_observed_distance_tiles"`
	First         RoutePoint `json:"first_travel_observation"`
	Last          RoutePoint `json:"last_travel_observation"`
}

type RoutePoint struct {
	At time.Time `json:"at"`
	X  int       `json:"x"`
	Y  int       `json:"y"`
}

func (s *Service) collectMovement(ctx context.Context, facts Facts) *MovementEvidence {
	ctx, cancel := context.WithTimeout(ctx, movementBudget)
	defer cancel()

	players, err := s.movementPlayers(ctx, facts)
	if err != nil {
		return &MovementEvidence{Partial: true}
	}
	result := MovementEvidence{Partial: len(players) > movementSurvivorLimit}
	for _, player := range players[:min(len(players), movementSurvivorLimit)] {
		if ctx.Err() != nil {
			result.Partial = true
			break
		}
		var route travel
		for start := facts.Start; start.Before(facts.End); {
			end := start.Add(prometheus.MaxPositionRange)
			if end.After(facts.End) {
				end = facts.End
			}
			// Prometheus range vectors are left-open and right-closed. Shift
			// by one millisecond to match the report's inclusive start and
			// exclusive end without joining paths across query windows.
			positions, err := s.movement.RecordedPositions(ctx, facts.World, player,
				start.Add(-time.Millisecond), end.Add(-time.Millisecond))
			if err != nil {
				result.Partial = true
				break
			}
			route.add(observedTravel(positions.Tracks))
			start = end
		}
		if tiles := int(math.Round(route.distance)); tiles > 0 {
			name := []rune(player)
			result.Routes = append(result.Routes, MovementRoute{
				Player: string(name[:min(80, len(name))]), DistanceTiles: tiles,
				First: routePoint(route.first), Last: routePoint(route.last),
			})
		}
	}
	result.SurvivorsWithRoutes = len(result.Routes)
	slices.SortFunc(result.Routes, func(a, b MovementRoute) int {
		if a.DistanceTiles != b.DistanceTiles {
			return b.DistanceTiles - a.DistanceTiles
		}
		return strings.Compare(a.Player, b.Player)
	})
	result.Routes = result.Routes[:min(len(result.Routes), movementRouteLimit)]
	if result.SurvivorsWithRoutes == 0 && !result.Partial {
		return nil
	}
	return &result
}

func (s *Service) movementPlayers(ctx context.Context, facts Facts) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT display_name FROM tracked_players
		WHERE world_id = ? AND last_seen_at >= ? AND first_seen_at < ? AND display_name <> ''
		GROUP BY display_name
		ORDER BY MAX(last_seen_at) DESC, display_name
		LIMIT ?`, facts.World, facts.Start.UnixMilli(), facts.End.UnixMilli(), movementSurvivorLimit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var players []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		players = append(players, name)
	}
	return players, rows.Err()
}

type travel struct {
	distance float64
	first    prometheus.Position
	last     prometheus.Position
}

func (t *travel) add(next travel) {
	if next.distance <= 0 {
		return
	}
	if t.distance == 0 {
		t.first = next.first
	}
	t.distance += next.distance
	t.last = next.last
}

func observedTravel(tracks [][]prometheus.Position) travel {
	var steps []travel
	for _, track := range tracks {
		for i := 1; i < len(track); i++ {
			a, b := track[i-1], track[i]
			elapsed := float64(b.At-a.At) / 1000
			distance := math.Hypot(b.X-a.X, b.Y-a.Y)
			if elapsed > 0 && elapsed <= 60 && distance > 0 && distance <= elapsed*maxTravelTilesPerSec {
				steps = append(steps, travel{distance: distance, first: a, last: b})
			}
		}
	}
	// Scrapes from overlapping exporter series can describe the same trip.
	// Count each time span only once. Prefer shorter spans for equal starts.
	slices.SortFunc(steps, func(a, b travel) int {
		return cmp.Or(cmp.Compare(a.first.At, b.first.At), cmp.Compare(a.last.At, b.last.At),
			cmp.Compare(a.distance, b.distance), cmp.Compare(a.first.X, b.first.X),
			cmp.Compare(a.first.Y, b.first.Y), cmp.Compare(a.last.X, b.last.X), cmp.Compare(a.last.Y, b.last.Y))
	})
	var route travel
	for _, step := range steps {
		if route.distance == 0 || step.first.At >= route.last.At {
			route.add(step)
		}
	}
	return route
}

func routePoint(p prometheus.Position) RoutePoint {
	return RoutePoint{At: time.UnixMilli(p.At).UTC(), X: int(math.Round(p.X)), Y: int(math.Round(p.Y))}
}
