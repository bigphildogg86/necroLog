package logs

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Dmetrikx/necrolog/internal/telemetry"
)

// Zomboid's writeLog appends a period to the supplied message.
var zombieKillsLine = regexp.MustCompile(`^v1\|(player_death|player_kills|driver_enter|driver_exit)\|([^|\x00-\x1f\x7f]{1,64})\|([0-9]{1,10})(?:\|([^|\x00-\x1f\x7f]{1,128}))?\.$`)

func parseNecroLogLine(line string, loc *time.Location) (Event, bool) {
	at, body, ok := parseTimestamp(line, loc)
	if !ok {
		return Event{}, false
	}
	weather, legacy := strings.CutPrefix(body, "v1|world_weather|")
	modernWeather, modern := strings.CutPrefix(body, "v2|world_weather|")
	if legacy || modern {
		if modern {
			weather = modernWeather
		}
		values, terminated := strings.CutSuffix(weather, ".")
		if sample, valid := telemetry.ParseWeather(strings.Split(values, "|")); !terminated || !valid || (sample.Version == 2) != modern {
			return Event{}, false
		}
		return Event{Kind: telemetry.KindWeather, At: at, Line: line,
			Fields: map[string]string{"weather": values}}, true
	}
	if strings.HasPrefix(body, "v1|vehicle_zombie_hit|") {
		return parseObservedVehicleHit(body, line, at)
	}
	parts := zombieKillsLine.FindStringSubmatch(body)
	if parts == nil {
		if e, ok := parseLearning(body, line, at); ok {
			return e, true
		}
		return parseSurvivor(body, line, at)
	}
	if _, err := strconv.ParseUint(parts[3], 10, 31); err != nil {
		return Event{}, false
	}
	kind := KindZombieKillSnapshot
	fields := map[string]string{"zombie_kills": parts[3]}
	switch parts[1] {
	case "player_death":
		kind = KindPlayerDied
	case "driver_enter", "driver_exit":
		fields["driver_sample"] = parts[1]
	}
	if name := strings.TrimSpace(parts[4]); name != "" {
		fields["character_name"] = name
	}
	return Event{Kind: kind, At: at, Name: parts[2], Line: line, Fields: fields}, true
}
