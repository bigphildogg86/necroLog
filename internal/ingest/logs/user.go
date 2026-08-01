package logs

import (
	"regexp"
	"time"
)

// Line shapes consumed from user.txt. Every one of these was taken verbatim
// from the live server; see testdata/user.txt.
//
//	76561198010785339 "dmetrikx" fully connected (10770,10271,0).
//	76561197988709747 "Choopatroopa" disconnected player (10722,10628,0).
//	user LvlXLugia died at (10763,10322,0) (non pvp).
//	access denied: user "LvlXLugia" reason "UserPasswordRequired".
//
// "fully connected" is the session start, not "allowed to join" — a player
// can be allowed and then sit in the login queue for half a minute, and two
// of the observed sessions never got past the queue at all.
var (
	reFullyConnected = regexp.MustCompile(`^(\d{17}) "(.*)" fully connected \(([-\d,.]+)\)\.$`)
	reDisconnected   = regexp.MustCompile(`^(\d{17}) "(.*)" disconnected player \(([-\d,.]+)\)\.$`)

	// The death line carries no Steam ID — only a display name. PerkLog.txt
	// logs the same death with the Steam ID and hours survived, so the two
	// are correlated downstream by name and timestamp.
	reDied = regexp.MustCompile(`^user (.+) died at \(([-\d,.]+)\) \((pvp|non pvp)\)\.$`)

	reAccessDenied = regexp.MustCompile(`^access denied: user "(.*)" reason "(.*)"\.$`)
)

func parseUserLine(line string, loc *time.Location) (Event, bool) {
	at, rest, ok := parseTimestamp(line, loc)
	if !ok {
		return Event{}, false
	}

	if m := reFullyConnected.FindStringSubmatch(rest); m != nil {
		return Event{
			Kind:    KindPlayerConnected,
			At:      at,
			SteamID: m[1],
			Name:    m[2],
			Pos:     parsePosition(m[3]),
			Line:    line,
		}, true
	}

	if m := reDisconnected.FindStringSubmatch(rest); m != nil {
		return Event{
			Kind:    KindPlayerDisconnected,
			At:      at,
			SteamID: m[1],
			Name:    m[2],
			Pos:     parsePosition(m[3]),
			Line:    line,
		}, true
	}

	if m := reDied.FindStringSubmatch(rest); m != nil {
		return Event{
			Kind:   KindPlayerDied,
			At:     at,
			Name:   m[1],
			Pos:    parsePosition(m[2]),
			Fields: map[string]string{"pvp": boolStr(m[3] == "pvp")},
			Line:   line,
		}, true
	}

	if m := reAccessDenied.FindStringSubmatch(rest); m != nil {
		return Event{
			Kind:   KindAccessDenied,
			At:     at,
			Name:   m[1],
			Fields: map[string]string{"reason": m[2]},
			Line:   line,
		}, true
	}

	// Everything else in user.txt — "attempting to join", "allowed to join",
	// "Connection add/remove/disconnect", loading times, spoiled food — is
	// catalogued in docs/DATA-SOURCES.md and deliberately not consumed.
	return Event{}, false
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
