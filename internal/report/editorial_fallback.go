package report

import (
	"fmt"
	"strings"
)

// EditorialFallback writes from bounded highlights and keeps the report's voice
// when Ollama cannot produce a usable draft. The saved evidence stays intact.
func (f Facts) EditorialFallback(kind Kind) string {
	var kills, death, learning, skill, encounter, movement string
	if f.ZombieKills > 0 {
		kills = fmt.Sprintf("At least %d zombie kills went on the tally.", f.ZombieKills)
		if len(f.KillHighlights) > 0 {
			h := f.KillHighlights[0]
			if h.Player != "" && h.Kills > 0 {
				kills += fmt.Sprintf(" %s accounted for %d", h.Player, h.Kills)
				if h.LikelyRoadkills > 0 {
					kills += fmt.Sprintf(", including %d likely roadkills", h.LikelyRoadkills)
				}
				kills += "."
			}
		}
	}
	for _, e := range f.Events {
		if e.Kind != "player.died" || e.Player == "" {
			continue
		}
		death = e.Player + " died"
		if e.Death != nil && e.Death.Hours != nil {
			death += fmt.Sprintf(" with %g hours survived", *e.Death.Hours)
		}
		death += "."
		break
	}
	if death == "" && f.Deaths > 0 {
		death = fmt.Sprintf("The death toll in the logs was %d.", f.Deaths)
	}
	for _, item := range f.Learning {
		if item.Player != "" && item.Pages > 0 {
			learning = fmt.Sprintf("%s read %d pages", item.Player, item.Pages)
			switch {
			case item.Finished == 1:
				learning += " and finished a book"
			case item.Finished > 1:
				learning += fmt.Sprintf(" and finished %d books", item.Finished)
			}
			learning += "."
			break
		}
	}
	for _, change := range f.SkillGains {
		if change.Player == "" || change.Skill == "" {
			continue
		}
		switch {
		case change.Previous == nil:
			skill = fmt.Sprintf("%s reached %s level %d.", change.Player, change.Skill, change.Level)
		case change.Level > *change.Previous:
			skill = fmt.Sprintf("%s took %s from level %d to %d.", change.Player, change.Skill, *change.Previous, change.Level)
		default:
			skill = fmt.Sprintf("%s's %s changed from level %d to %d.", change.Player, change.Skill, *change.Previous, change.Level)
		}
		break
	}
	if len(f.Encounters) > 0 && f.Encounters[0].Player != "" && f.Encounters[0].Hits > 0 {
		h := f.Encounters[0]
		encounter = fmt.Sprintf("%s took %d zombie hits in one logged encounter.", h.Player, h.Hits)
	}
	if f.Movement != nil && len(f.Movement.Routes) > 0 {
		path := f.Movement.Routes[0]
		if path.Player != "" && path.DistanceTiles > 0 {
			movement = fmt.Sprintf("%s covered the longest observed route, about %d tiles.", path.Player, path.DistanceTiles)
		}
	}

	var lead, kicker string
	var highlights []string
	switch kind {
	case Newspaper:
		lead = "Well now, here's the news from the county desk."
		highlights = []string{death, kills, learning, skill, encounter, movement}
		if learning != "" {
			kicker = "Good to see the library end of civilization holding up."
		}
	case Journal:
		lead = "A few things worth putting in the camp notebook."
		highlights = []string{learning, skill, encounter, death, kills, movement}
		if learning != "" {
			kicker = "Page turns count as progress out here."
		}
	case Weekly:
		lead = "From the Sunday desk, here are the numbers worth remembering."
		highlights = []string{kills, skill, learning, death, movement, encounter}
		if skill != "" && kills != "" {
			kicker = "The undead got a tally. The living got a skill upgrade."
		}
	default:
		lead = "Here's what made the lead on the night desk."
		highlights = []string{kills, encounter, death, movement, skill, learning}
		if kills != "" && death == "" {
			kicker = "The undead are doing wonders for the statistics desk."
		}
	}
	lines := []string{lead}
	for _, highlight := range highlights {
		if highlight != "" {
			lines = append(lines, highlight)
			if len(lines) == 5 {
				break
			}
		}
	}
	if len(lines) == 1 {
		lines = append(lines, f.Summary())
	} else if kicker != "" {
		lines = append(lines, kicker)
	}
	return strings.Join(lines, " ")
}
