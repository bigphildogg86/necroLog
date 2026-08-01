package ingest

import "strings"

// PlayerID derives the primary key for a player from their display name.
//
// Using the name rather than the Steam ID is a deliberate compromise forced
// by the data. RCON's `players` command reports display names only — no Steam
// ID — so a Steam-ID-keyed roster could not record who is online right now
// without first correlating against a log file that may be minutes stale.
// The name is the only identifier both sources always carry.
//
// The cost: a player who renames themselves becomes a new row, and their
// history splits. The Steam ID is stored alongside as an attribute, so
// merging renamed accounts later is a migration over existing data rather
// than a re-ingest.
//
// See docs/DATA-SOURCES.md — connections.txt carries a reliable Steam ID on
// every connect and is the intended path to fixing this properly.
func PlayerID(displayName string) string {
	return strings.ToLower(strings.TrimSpace(displayName))
}
