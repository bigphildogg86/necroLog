package report

import (
	"context"
	"database/sql"
	"encoding/json"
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
	for index, label := range f.playerLabels() {
		account := *label.player
		name, err := repository.CharacterNameForDisplay(ctx, db, f.World, account, label.start.UnixMilli(), label.end.UnixMilli())
		if err != nil {
			return err
		}
		display := repository.SurvivorName(account, name)
		if display != account {
			if f.prosePlayers == nil {
				f.prosePlayers = make(map[int]string)
			}
			f.prosePlayers[index] = account
		}
		*label.player = display
	}
	return nil
}

type labelWindow struct {
	player     *string
	start, end time.Time
}

func (f *Facts) playerLabels() []labelWindow {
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
	return labels
}

// reportEvidence keeps the originals for saved report cards and exact account
// names for the model. The lookup avoids guessing where parentheses belong.
type reportEvidence struct {
	Facts
	ProsePlayers map[int]string `json:"prose_player_names,omitempty"`
}

func (f Facts) savedJSON() (string, error) {
	encoded, err := json.Marshal(reportEvidence{Facts: f, ProsePlayers: f.prosePlayers})
	return string(encoded), err
}

func (f Facts) ProseFacts() (Facts, error) {
	raw, err := f.JSON()
	if err != nil {
		return Facts{}, err
	}
	var prose Facts
	if err := json.Unmarshal([]byte(raw), &prose); err != nil {
		return Facts{}, err
	}
	prose.usePlayerNames(f.prosePlayers)
	return prose, nil
}

func (f *Facts) usePlayerNames(accounts map[int]string) {
	for i := range f.Events {
		f.Events[i].Character = ""
	}
	for i := range f.KillHighlights {
		f.KillHighlights[i].Character = ""
	}
	for index, label := range f.playerLabels() {
		if account, ok := accounts[index]; ok {
			*label.player = account
		}
	}
}
