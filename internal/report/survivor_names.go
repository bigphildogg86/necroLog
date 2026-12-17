package report

import (
	"context"
	"database/sql"
	"time"

	"github.com/Dmetrikx/necrolog/internal/ingest"
	"github.com/Dmetrikx/necrolog/internal/repository"
)

func (e Event) survivor() string { return repository.SurvivorName(e.Player, e.Character) }

func (f *Facts) qualifyPlayers(ctx context.Context, db *sql.DB) error {
	for i := range f.Events {
		event := &f.Events[i]
		at := event.At.UnixMilli()
		var err error
		if event.Kind == "player.died" {
			event.Character, err = repository.DeathCharacterName(ctx, db, f.World, event.actor, at, ingest.DeathMergeWindow.Milliseconds())
		} else {
			event.Character, err = repository.CharacterName(ctx, db, f.World, event.actor, at, at)
		}
		if err != nil {
			return err
		}
	}
	type labelWindow struct {
		player     *string
		start, end time.Time
	}
	var labels []labelWindow
	for i := range f.SkillGains {
		entry := &f.SkillGains[i]
		labels = append(labels, labelWindow{&entry.Player, entry.At, entry.At})
	}
	for i := range f.Encounters {
		entry := &f.Encounters[i]
		labels = append(labels, labelWindow{&entry.Player, entry.Start, entry.End})
	}
	for i := range f.SurvivorActivity {
		entry := &f.SurvivorActivity[i]
		labels = append(labels, labelWindow{&entry.Player, entry.At, entry.At})
	}
	for i := range f.AttackDetails {
		labels = append(labels, labelWindow{&f.AttackDetails[i].Player, f.Start, f.End.Add(-time.Millisecond)})
	}
	for i := range f.Learning {
		labels = append(labels, labelWindow{&f.Learning[i].Player, f.Start, f.End.Add(-time.Millisecond)})
	}
	if f.Movement != nil {
		for i := range f.Movement.Routes {
			route := &f.Movement.Routes[i]
			labels = append(labels, labelWindow{&route.Player, route.First.At, route.Last.At})
		}
	}
	for _, label := range labels {
		name, err := repository.CharacterNameForDisplay(ctx, db, f.World, *label.player, label.start.UnixMilli(), label.end.UnixMilli())
		if err != nil {
			return err
		}
		*label.player = repository.SurvivorName(*label.player, name)
	}
	return nil
}
