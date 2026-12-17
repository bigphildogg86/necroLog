package logs

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Dmetrikx/necrolog/internal/learning"
)

var bookType = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
var learningName = regexp.MustCompile(`^[^|\x00-\x1f\x7f]{1,64}$`)

func parseLearning(body, line string, at time.Time) (Event, bool) {
	fields := strings.Split(strings.TrimSuffix(body, "."), "|")
	if len(fields) < 4 || fields[0] != "v1" || !strings.HasSuffix(body, ".") || !learningName.MatchString(fields[2]) {
		return Event{}, false
	}
	e := Event{At: at, Name: fields[2], Line: line}
	switch fields[1] {
	case "book_pages":
		if len(fields) != 8 || !bookType.MatchString(fields[3]) || strings.TrimSpace(fields[7]) == "" || len(fields[7]) > 120 {
			return Event{}, false
		}
		before, errBefore := strconv.ParseUint(fields[4], 10, 16)
		page, errPage := strconv.ParseUint(fields[5], 10, 16)
		length, errLength := strconv.ParseUint(fields[6], 10, 16)
		if errBefore != nil || errPage != nil || errLength != nil || before >= page || page > length {
			return Event{}, false
		}
		e.Kind = learning.KindReading
		e.Fields = map[string]string{"book_type": fields[3], "before": fields[4], "page": fields[5], "length": fields[6], "title": fields[7]}
	case "tv_exposure":
		if len(fields) != 5 {
			return Event{}, false
		}
		seconds, secErr := strconv.ParseUint(fields[3], 10, 16)
		elapsed, msErr := strconv.ParseUint(fields[4], 10, 16)
		if secErr != nil || msErr != nil || seconds == 0 || seconds > 3600 || elapsed == 0 || elapsed > 10000 {
			return Event{}, false
		}
		e.Kind = learning.KindTV
		e.Fields = map[string]string{"game_seconds": fields[3], "elapsed_ms": fields[4]}
	default:
		return Event{}, false
	}
	return e, true
}
