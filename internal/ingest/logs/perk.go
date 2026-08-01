package logs

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// PerkLog.txt lines all share one shape:
//
//	[ts] [<steamid>][<name>][<x,y,z>][<payload>][Hours Survived: <n>].
//
// The payload slot is what varies:
//
//	[Login]                          session start, with hours survived
//	[Died]                           the death, with hours survived
//	[Created Player 1]               a fresh survivor after dying
//	[Cooking=0, Fitness=6, ...]      a full skill snapshot
//
// This file is the richest source in B42: it is the only place that reports
// hours survived, and the only place skills appear at all.
var rePerkLine = regexp.MustCompile(
	`^\[(\d{17})\]\[(.*?)\]\[([-\d,.]+)\]\[(.*)\]\[Hours Survived: (\d+)\]\.$`)

// A skill payload is recognised by containing "=" — no other payload does.
// Matching on that rather than on a list of perk names matters because B42
// added perks (Tracking, FlintKnapping, Masonry, Pottery, Carving,
// Butchering, Glassmaking) and will add more; a hardcoded list would silently
// stop recognising snapshots after a patch.
func isSkillPayload(payload string) bool {
	return strings.Contains(payload, "=")
}

func parsePerkLine(line string, loc *time.Location) (Event, bool) {
	at, rest, ok := parseTimestamp(line, loc)
	if !ok {
		return Event{}, false
	}

	m := rePerkLine.FindStringSubmatch(rest)
	if m == nil {
		return Event{}, false
	}

	steamID, name, posRaw, payload, hours := m[1], m[2], m[3], m[4], m[5]

	base := Event{
		At:      at,
		SteamID: steamID,
		Name:    name,
		Pos:     parsePosition(posRaw),
		Fields:  map[string]string{"hours_survived": hours},
		Line:    line,
	}

	switch {
	case isSkillPayload(payload):
		skills := parseSkills(payload)
		if len(skills) == 0 {
			return Event{}, false
		}
		base.Kind = KindSkillSnapshot
		base.Skills = skills
		return base, true

	case payload == "Died":
		base.Kind = KindPlayerDied
		return base, true

	case strings.HasPrefix(payload, "Created Player"):
		base.Kind = KindCharacterCreated
		return base, true

	case payload == "Login":
		// Deliberately NOT KindPlayerConnected: see the KindPlayerLogin doc.
		base.Kind = KindPlayerLogin
		return base, true

	default:
		return Event{}, false
	}
}

// parseSkills turns "Cooking=0, Fitness=6, Strength=5" into a map.
//
// Unparseable pairs are skipped rather than failing the line: a single new
// perk with an unexpected value format should cost us that one perk, not the
// whole snapshot.
func parseSkills(payload string) map[string]int {
	out := make(map[string]int)
	for _, pair := range strings.Split(payload, ",") {
		name, value, found := strings.Cut(strings.TrimSpace(pair), "=")
		if !found {
			continue
		}
		level, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			continue
		}
		out[strings.TrimSpace(name)] = level
	}
	return out
}
