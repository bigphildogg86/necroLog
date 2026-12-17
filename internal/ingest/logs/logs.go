// Package logs parses Project Zomboid Build 42 dedicated server log files
// into domain events.
//
// Everything here was written against real bytes captured from the live
// server (see testdata/ and docs/DATA-SOURCES.md), not from documentation.
// B42's log families differ from B41's — connections.txt is new and
// structured, and PerkLog.txt carries both deaths and skill snapshots — so
// guessing at formats would have produced parsers that silently matched
// nothing.
//
// A parser that recognises no line is not an error. Every log family contains
// startup banners and chatter we deliberately ignore, so ParseLine returning
// false is the common case.
package logs

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Family identifies a log file kind, derived from its filename suffix.
type Family string

const (
	FamilyUser        Family = "user"
	FamilyPerk        Family = "PerkLog"
	FamilyPvP         Family = "pvp"
	FamilyConnections Family = "connections"
	FamilyNecroLog    Family = "necrolog"
	FamilyDebugServer Family = "DebugLog-server"
)

// Event kinds produced by these parsers.
const (
	// KindPlayerConnected is the authoritative session start, and comes only
	// from user.txt's "fully connected" line.
	KindPlayerConnected    = "player.connected"
	KindPlayerDisconnected = "player.disconnected"

	// KindPlayerLogin is PerkLog.txt's [Login] marker. It records the same
	// real event as KindPlayerConnected but is emitted a second or two later
	// and by a different file, so treating it as a session start too would
	// open two sessions for every connect. It is kept as an event for the
	// activity feed and for its hours-survived field, and nothing else.
	KindPlayerLogin        = "player.login"
	KindPlayerDied         = "player.died"
	KindZombieKillSnapshot = "player.zombie_kill_snapshot"
	KindSkillSnapshot      = "skill.snapshot"
	KindSkillLevelChanged  = "skill.level_changed"
	KindCharacterCreated   = "character.created"
	KindAccessDenied       = "access.denied"
	KindZombieAttack       = "player.zombie_attack"
	KindVehicleZombieHit   = "player.vehicle_zombie_hit"
)

// Position is a world coordinate triple.
type Position struct {
	X, Y, Z float64
}

// Event is one parsed log line.
type Event struct {
	Kind string
	At   time.Time

	// SteamID is present when the line carries one. Not every family does:
	// user.txt's death lines identify the player by name only.
	SteamID string
	Name    string

	Pos    *Position
	Fields map[string]string

	// Skills maps observed perk names to levels for snapshots and level changes.
	Skills map[string]int

	// Line is the raw source line, kept for the events table so a parser fix
	// can be applied retroactively without re-fetching from the server.
	Line string
}

// timestampLayout matches the bracketed prefix every log line carries.
//
// Note the ordering: DD-MM-YY, day first. Reading it as MM-DD-YY silently
// works for the first twelve days of any month and then produces impossible
// dates, which is the kind of bug that surfaces weeks later as a mangled
// timeline.
const timestampLayout = "02-01-06 15:04:05.000"

// parseTimestamp reads the leading "[DD-MM-YY HH:MM:SS.mmm]" and returns the
// time plus the remainder of the line.
//
// Timestamps are interpreted in loc. The server writes them in its own local
// zone, which for a hosted panel is usually UTC but is not guaranteed — hence
// a parameter rather than a hardcoded time.UTC.
func parseTimestamp(line string, loc *time.Location) (time.Time, string, bool) {
	if !strings.HasPrefix(line, "[") {
		return time.Time{}, "", false
	}
	end := strings.Index(line, "]")
	if end < 0 {
		return time.Time{}, "", false
	}

	ts, err := time.ParseInLocation(timestampLayout, line[1:end], loc)
	if err != nil {
		return time.Time{}, "", false
	}
	return ts, strings.TrimSpace(line[end+1:]), true
}

// parsePosition reads an "x,y,z" coordinate triple.
func parsePosition(s string) *Position {
	parts := strings.Split(s, ",")
	if len(parts) != 3 {
		return nil
	}
	vals := make([]float64, 3)
	for i, p := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return nil
		}
		vals[i] = v
	}
	return &Position{X: vals[0], Y: vals[1], Z: vals[2]}
}

// FamilyForFile derives the log family from a Project Zomboid log filename.
//
// B42 names files "YYYY-MM-DD_HH-MM_<family>.txt", where the timestamp is the
// server start time. A restart produces a whole new set of files sharing a
// new prefix, which is why the ingest checkpoint is keyed on the full
// filename: a new name is simply a new file starting at offset 0.
func FamilyForFile(name string) (Family, bool) {
	if !strings.HasSuffix(name, ".txt") {
		return "", false
	}
	base := strings.TrimSuffix(name, ".txt")

	idx := strings.LastIndex(base, "_")
	if idx < 0 {
		return "", false
	}
	switch f := Family(base[idx+1:]); f {
	case FamilyUser, FamilyPerk, FamilyPvP, FamilyConnections, FamilyNecroLog, FamilyDebugServer:
		return f, true
	default:
		return "", false
	}
}

// ParseLine dispatches to the parser for the given family. ok is false for
// lines this family carries but necroLog does not consume.
func ParseLine(family Family, line string, loc *time.Location) (Event, bool) {
	line = strings.TrimSpace(strings.TrimRight(line, "\r"))
	if line == "" {
		return Event{}, false
	}

	switch family {
	case FamilyUser:
		return parseUserLine(line, loc)
	case FamilyPerk:
		return parsePerkLine(line, loc)
	case FamilyPvP:
		return parseZombieAttack(line, loc)
	case FamilyNecroLog:
		return parseNecroLogLine(line, loc)
	case FamilyDebugServer:
		return parseVehicleZombieHit(line, loc)
	default:
		// Structured connection logs duplicate the authoritative user log.
		return Event{}, false
	}
}

func (e Event) String() string {
	return fmt.Sprintf("%s %s %s", e.At.Format(time.RFC3339), e.Kind, e.Name)
}
