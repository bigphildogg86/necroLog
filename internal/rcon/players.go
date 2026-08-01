package rcon

import (
	"strconv"
	"strings"
)

// Player is one connected player as reported by the `players` command.
type Player struct {
	Name string
}

// ParsePlayers extracts names from the `players` response.
//
// Project Zomboid answers with a count line followed by one dash-prefixed
// name per line:
//
//	Players connected (2):
//	-Choopatroopa
//	-dmetrikx
//
// The parser is deliberately lenient about the surrounding text — the exact
// header wording has changed between builds, and a header tweak should not
// silently empty the live player list. Only the dash-prefixed lines are
// treated as data, and the header count is used solely as a cross-check.
func ParsePlayers(raw string) []Player {
	var out []Player
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(strings.TrimRight(line, "\r"))
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "-") {
			continue // header, count line, or an unrecognised trailer
		}
		name := strings.TrimSpace(strings.TrimPrefix(line, "-"))
		if name == "" {
			continue
		}
		out = append(out, Player{Name: name})
	}
	return out
}

// ParsePlayerCount reads the count out of the `players` header, returning
// -1 when there isn't one.
//
// It exists to catch a specific silent failure: if a future build stops
// dash-prefixing names, ParsePlayers returns an empty list and the dashboard
// would confidently show "0 online" forever. Comparing against the header
// count turns that into a visible mismatch.
func ParsePlayerCount(raw string) int {
	for _, line := range strings.Split(raw, "\n") {
		open := strings.LastIndex(line, "(")
		closeIdx := strings.LastIndex(line, ")")
		if open < 0 || closeIdx < open {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(line[open+1 : closeIdx]))
		if err != nil {
			continue
		}
		return n
	}
	return -1
}
