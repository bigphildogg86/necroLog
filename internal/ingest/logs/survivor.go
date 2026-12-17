package logs

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Dmetrikx/necrolog/internal/survivor"
)

var perkToken = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,39}$`)

func parseSurvivor(body, line string, at time.Time) (Event, bool) {
	trimmed, terminated := strings.CutSuffix(body, ".")
	fields := strings.Split(trimmed, "|")
	if !terminated || len(fields) < 4 || fields[0] != "v1" || !learningName.MatchString(fields[2]) {
		return Event{}, false
	}
	values := fields[3:]
	e := Event{At: at, Name: fields[2], Line: line}
	switch fields[1] {
	case "injuries":
		if len(values) != 3 || !countIn(values[0], 0, 64) || !countIn(values[1], 0, 64) || !countIn(values[2], 0, 64) {
			return Event{}, false
		}
		e.Kind = survivor.KindInjury
		e.Fields = map[string]string{"bites": values[0], "scratches": values[1], "bleeding": values[2]}
	case "travel_mode":
		if len(values) != 1 || (values[0] != "on_foot" && values[0] != "driver" && values[0] != "passenger") {
			return Event{}, false
		}
		e.Kind = survivor.KindTravel
		e.Fields = map[string]string{"mode": values[0]}
	case "xp_gain":
		if len(values) != 2 || !perkToken.MatchString(values[0]) || !countIn(values[1], 1, 100000000) {
			return Event{}, false
		}
		e.Kind = survivor.KindXP
		e.Fields = map[string]string{"perk": values[0], "xp_milli": values[1]}
	case "recipe_learned", "occupation":
		if len(values) != 1 || strings.TrimSpace(values[0]) == "" || len(values[0]) > 120 ||
			strings.ContainsAny(values[0], "\r\n\t\x00") {
			return Event{}, false
		}
		e.Kind = survivor.KindRecipe
		if fields[1] == "occupation" {
			e.Kind = survivor.KindOccupation
		}
		e.Fields = map[string]string{"label": values[0]}
	case "media_training":
		if len(values) != 2 || !bookType.MatchString(values[0]) || !countIn(values[1], 0, 100000000) {
			return Event{}, false
		}
		e.Kind = survivor.KindMedia
		e.Fields = map[string]string{"media_id": values[0], "xp_milli": values[1]}
	default:
		return Event{}, false
	}
	return e, true
}

func countIn(s string, low, high uint64) bool {
	n, err := strconv.ParseUint(s, 10, 32)
	return err == nil && n >= low && n <= high
}
