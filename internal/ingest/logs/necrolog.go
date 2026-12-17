package logs

import (
	"regexp"
	"strconv"
	"time"
)

// Zomboid's writeLog appends a period to the supplied message.
var zombieKillsLine = regexp.MustCompile(`^v1\|(player_death|player_kills)\|([^|\x00-\x1f\x7f]{1,64})\|([0-9]{1,10})\.$`)

func parseNecroLogLine(line string, loc *time.Location) (Event, bool) {
	at, body, ok := parseTimestamp(line, loc)
	if !ok {
		return Event{}, false
	}
	parts := zombieKillsLine.FindStringSubmatch(body)
	if parts == nil {
		return parseLearning(body, line, at)
	}
	if _, err := strconv.ParseUint(parts[3], 10, 31); err != nil {
		return Event{}, false
	}
	kind := KindPlayerDied
	if parts[1] == "player_kills" {
		kind = KindZombieKillSnapshot
	}
	return Event{Kind: kind, At: at, Name: parts[2], Line: line,
		Fields: map[string]string{"zombie_kills": parts[3]}}, true
}
