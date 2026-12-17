// Package obituary turns a death row into a written announcement.
//
// The shape is deliberately three separable pieces:
//
//   - A Profile is everything we know about the player who died. Loading it
//     is a pure read.
//   - BuildPrompt renders a Profile as text. It is pure, so the interesting
//     property -- that a player-chosen name can never become an instruction --
//     is testable without a model.
//   - Generator calls an llm.Provider. That is the only part that touches the
//     network, and it never runs on the ingest goroutine.
//
// The job in job.go wires them together and is the only thing that writes.
package obituary

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	sqlitedb "github.com/Dmetrikx/necrolog/internal/repository/sqlite"
)

// maxPriorDeaths is how far back the "how does this compare" context reaches.
// Enough for the model to notice a pattern, few enough that the prompt does
// not become a list.
const maxPriorDeaths = 5

// maxSkills is how many perks are worth mentioning. They arrive sorted by
// level, so this keeps the headline abilities and drops the noise floor.
const maxSkills = 6

// Death is one death, in the shape the prompt and the notification need.
//
// It is a plain struct rather than the generated row type because the test
// harness synthesizes one that never touched the database -- a death "as of
// now" for a real player, so a persona can be tried out without waiting for
// someone to actually die.
type Death struct {
	ID          int64
	WorldID     string
	PlayerID    string
	DisplayName string
	SteamID     string
	DiedAt      time.Time
	Cause       string
	Killer      string
	IsPvP       bool
	X, Y        *float64
	HoursAlive  *float64
	ZombieKills *int64
}

// Skill is a perk level at the time of death.
type Skill struct {
	Perk  string
	Level int64
}

// PriorDeath is one earlier death, for comparison.
type PriorDeath struct {
	DiedAt     time.Time
	IsPvP      bool
	HoursAlive *float64
}

// Profile is the full context handed to the model.
//
// The point of carrying playtime, session count, skills, and prior deaths is
// specificity: with only the death itself, every obituary reads the same by
// the third one. A veteran of forty hours falling in the same street as last
// time is a different story from a fresh spawn, and the model can only tell
// them apart if it is told.
type Profile struct {
	Death Death

	TotalPlaytime time.Duration
	SessionCount  int64
	DeathCount    int64
	FirstSeen     time.Time
	LastSeen      time.Time

	Skills      []Skill
	PriorDeaths []PriorDeath
}

// LoadProfile gathers everything known about the player who died.
//
// It reuses the existing player, skill, and death queries rather than adding
// aggregates: these rows are already maintained by RecomputePlayerTotals, and
// a second source of truth for "how many deaths" is a second thing to drift.
//
// A missing player is not an error. The roster row is upserted by the same
// ingest that wrote the death, so its absence means a hand-built Death (as the
// test harness produces) -- worth writing up with less context, not worth
// failing over.
func LoadProfile(ctx context.Context, q *sqlitedb.Queries, d Death) (Profile, error) {
	p := Profile{Death: d}

	var player sqlitedb.Player
	var err error
	if d.WorldID == "" {
		player, err = q.GetPlayer(ctx, d.PlayerID)
	} else {
		player, err = q.GetPlayerForWorld(ctx, sqlitedb.GetPlayerForWorldParams{
			RequestedWorldID: d.WorldID, ID: d.PlayerID,
		})
	}
	switch {
	case err == nil:
		p.TotalPlaytime = time.Duration(player.TotalPlaytimeMs) * time.Millisecond
		p.SessionCount = player.SessionCount
		p.DeathCount = player.DeathCount
		p.FirstSeen = time.UnixMilli(player.FirstSeenAt)
		p.LastSeen = time.UnixMilli(player.LastSeenAt)
		if p.Death.DisplayName == "" {
			p.Death.DisplayName = player.DisplayName
		}
		if p.Death.SteamID == "" {
			p.Death.SteamID = player.SteamID
		}
	case !errors.Is(err, sql.ErrNoRows):
		return Profile{}, fmt.Errorf("get player %s: %w", d.PlayerID, err)
	}

	var skills []sqlitedb.ListSkillsForPlayerInWorldRow
	if d.WorldID == "" {
		activeSkills, activeErr := q.ListSkillsForPlayer(ctx, d.PlayerID)
		err = activeErr
		for _, skill := range activeSkills {
			skills = append(skills, sqlitedb.ListSkillsForPlayerInWorldRow(skill))
		}
	} else {
		skills, err = q.ListSkillsForPlayerInWorld(ctx, sqlitedb.ListSkillsForPlayerInWorldParams{
			RequestedWorldID: d.WorldID, PlayerID: d.PlayerID,
		})
	}
	if err != nil {
		return Profile{}, fmt.Errorf("list skills for %s: %w", d.PlayerID, err)
	}
	for _, s := range skills {
		if len(p.Skills) == maxSkills {
			break
		}
		p.Skills = append(p.Skills, Skill{Perk: s.Perk, Level: s.Level})
	}

	// One extra, because this death is itself in the list and gets filtered
	// out below.
	var prior []sqlitedb.ListDeathsForPlayerInWorldRow
	if d.WorldID == "" {
		activePrior, activeErr := q.ListDeathsForPlayer(ctx, sqlitedb.ListDeathsForPlayerParams{
			PlayerID: d.PlayerID, Limit: maxPriorDeaths + 1,
		})
		err = activeErr
		for _, death := range activePrior {
			prior = append(prior, sqlitedb.ListDeathsForPlayerInWorldRow(death))
		}
	} else {
		prior, err = q.ListDeathsForPlayerInWorld(ctx, sqlitedb.ListDeathsForPlayerInWorldParams{
			RequestedWorldID: d.WorldID, PlayerID: d.PlayerID, Limit: maxPriorDeaths + 1,
		})
	}
	if err != nil {
		return Profile{}, fmt.Errorf("list deaths for %s: %w", d.PlayerID, err)
	}
	for _, row := range prior {
		if row.ID == d.ID {
			continue
		}
		if len(p.PriorDeaths) == maxPriorDeaths {
			break
		}
		pd := PriorDeath{DiedAt: time.UnixMilli(row.DiedAt), IsPvP: row.IsPvp != 0}
		if row.HoursAlive.Valid {
			h := row.HoursAlive.Float64
			pd.HoursAlive = &h
		}
		p.PriorDeaths = append(p.PriorDeaths, pd)
	}

	return p, nil
}

// DeathFromRow converts a queue row into a Death.
func DeathFromRow(r sqlitedb.ListDeathsAwaitingObituaryRow) Death {
	d := Death{
		ID:          r.ID,
		WorldID:     r.WorldID,
		PlayerID:    r.PlayerID,
		DisplayName: r.DisplayName,
		SteamID:     r.SteamID,
		DiedAt:      time.UnixMilli(r.DiedAt),
		Cause:       r.Cause,
		Killer:      r.Killer,
		IsPvP:       r.IsPvp != 0,
	}
	if r.X.Valid {
		x := r.X.Float64
		d.X = &x
	}
	if r.Y.Valid {
		y := r.Y.Float64
		d.Y = &y
	}
	if r.HoursAlive.Valid {
		h := r.HoursAlive.Float64
		d.HoursAlive = &h
	}
	if r.ZombieKills.Valid {
		d.ZombieKills = &r.ZombieKills.Int64
	}
	return d
}

// FormatSurvival renders hours survived the way a player would say it.
//
// It lives here rather than in ingest because the only thing that needs it is
// the announcement, and the announcement is this package's job.
func FormatSurvival(hours float64) string {
	if hours < 24 {
		return fmt.Sprintf("%.0f hours", hours)
	}
	days := int(hours / 24)
	rem := int(hours) % 24
	var b strings.Builder
	fmt.Fprintf(&b, "%d day", days)
	if days != 1 {
		b.WriteString("s")
	}
	if rem > 0 {
		fmt.Fprintf(&b, ", %d hour", rem)
		if rem != 1 {
			b.WriteString("s")
		}
	}
	return b.String()
}
