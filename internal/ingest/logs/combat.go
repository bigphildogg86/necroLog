package logs

import (
	"regexp"
	"time"
)

var zombieAttackLine = regexp.MustCompile(`^\[INFO\] Combat: "([^"]+)" \(([-\d,.]+)\) hit "([^"]+)" \(([-\d,.]+)\) weapon="zombie" damage=-?\d+(?:\.\d+)?\.$`)
var structuredZombieAttack = regexp.MustCompile(`^\[INFO\] Combat: wielder="([^"]+)" coords="\(([-\d,.]+)\)" hit target="([^"]+)" coords="\(([-\d,.]+)\)" weapon="zombie" damage=-?\d+(?:\.\d+)?\.$`)

func parseZombieAttack(line string, loc *time.Location) (Event, bool) {
	at, body, ok := parseTimestamp(line, loc)
	if !ok {
		return Event{}, false
	}
	match := zombieAttackLine.FindStringSubmatch(body)
	if match == nil {
		match = structuredZombieAttack.FindStringSubmatch(body)
	}
	// Build 42 logs these hits with the victim's name on both sides.
	// The damage field can be a sentinel. Neither a kill nor damage is recorded.
	if match == nil || match[1] != match[3] {
		return Event{}, false
	}
	return Event{Kind: KindZombieAttack, At: at, Name: match[3], Pos: parsePosition(match[4]), Line: line}, true
}
