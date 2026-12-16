package report

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Dmetrikx/necrolog/internal/prometheus"
	"github.com/Dmetrikx/necrolog/internal/repository"
)

func TestObservedTravelSkipsGapsJumpsAndOverlappingSeries(t *testing.T) {
	point := func(seconds int64, x, y float64) prometheus.Position {
		return prometheus.Position{At: seconds * 1000, X: x, Y: y}
	}
	track := []prometheus.Position{
		point(1, 10, 20), point(11, 13, 24), point(21, 1000, 24),
		point(91, 1500, 24), point(101, 1500, 36),
	}
	duplicate := []prometheus.Position{point(1, 10, 20), point(11, 13, 24)}
	other := []prometheus.Position{point(201, 20, 20), point(211, 22, 20)}
	result := observedTravel([][]prometheus.Position{track, duplicate, other})
	if result.distance != 19 || result.first != track[0] || result.last != other[1] {
		t.Fatalf("unexpected observed travel: %+v", result)
	}
}

type movementFixture func(context.Context, string, string, time.Time, time.Time) (prometheus.PositionHistory, error)

func (f movementFixture) RecordedPositions(ctx context.Context, world, player string, start, end time.Time) (prometheus.PositionHistory, error) {
	return f(ctx, world, player, start, end)
}

func TestSessionRecapMovementIsWorldScopedAndKeepsUsableRoutes(t *testing.T) {
	db, err := repository.Open(filepath.Join(t.TempDir(), "movement.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := repository.Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		INSERT INTO worlds(id,name) VALUES ('past','Past');
		INSERT INTO players(world_id,id,display_name,first_seen_at,last_seen_at) VALUES
		('default','alice','Alice',0,20000),('default','bob','Bob',0,21000),
		('default','old','Old',0,500),('past','alice','Wrong world',0,22000);`); err != nil {
		t.Fatal(err)
	}
	from, to := time.Unix(1, 0).UTC(), time.Unix(31, 0).UTC()
	var queried []string
	source := movementFixture(func(_ context.Context, world, player string, start, end time.Time) (prometheus.PositionHistory, error) {
		queried = append(queried, player)
		if world != "default" || !start.Equal(from.Add(-time.Millisecond)) || !end.Equal(to.Add(-time.Millisecond)) {
			t.Errorf("wrong movement window: %s, %s to %s", world, start, end)
		}
		if player != "Alice" {
			return prometheus.PositionHistory{}, errors.New("positions unavailable")
		}
		return prometheus.PositionHistory{Tracks: [][]prometheus.Position{{{At: 1000, X: 10, Y: 20}, {At: 11000, X: 13, Y: 24}}}}, nil
	})
	service := New(db, nil, nil, source)
	facts, err := service.Collect(context.Background(), SessionRecap, "default", from, to)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(queried, []string{"Bob", "Alice"}) {
		t.Fatalf("queried the wrong survivors: %v", queried)
	}
	if !facts.HasActivity() || facts.Movement == nil || !facts.Movement.Partial || facts.Movement.SurvivorsWithRoutes != 1 ||
		facts.Movement.Routes[0].Player != "Alice" || facts.Movement.Routes[0].DistanceTiles != 5 {
		t.Fatalf("unexpected recap movement: %#v", facts.Movement)
	}
	other, err := service.Collect(context.Background(), Journal, "default", from, to)
	if err != nil || other.Movement != nil || len(queried) != 2 {
		t.Fatalf("journal fetched movement unexpectedly: %#v %v", other.Movement, err)
	}
}
