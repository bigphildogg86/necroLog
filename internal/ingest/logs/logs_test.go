package logs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// readFixture returns the lines of a captured log file. These are real bytes
// from the live server, trimmed and with IP addresses redacted.
func readFixture(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

func TestFamilyForFile(t *testing.T) {
	cases := []struct {
		name string
		want Family
		ok   bool
	}{
		{"2026-07-31_02-52_user.txt", FamilyUser, true},
		{"2026-07-31_02-52_PerkLog.txt", FamilyPerk, true},
		{"2026-07-31_02-52_pvp.txt", FamilyPvP, true},
		{"2026-07-31_02-52_connections.txt", FamilyConnections, true},
		{"2026-07-31_02-52_cmd.txt", "", false},
		{"2026-07-31_02-52_DebugLog-server.txt", FamilyDebugServer, true},
		{"2026-07-31_02-52_ClientActionLog.txt", "", false},
		{"2026-07-31_02-52_chat.txt", "", false},
		{"notalog", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := FamilyForFile(tc.name)
			if ok != tc.ok || got != tc.want {
				t.Errorf("FamilyForFile(%q) = (%q, %v), want (%q, %v)", tc.name, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestParseTimestamp_IsDayFirst(t *testing.T) {
	// 05-01-26 is 5 January 2026, not 1 May. Reading it month-first works for
	// twelve days of every month and then silently produces wrong dates.
	at, rest, ok := parseTimestamp("[05-01-26 14:30:00.123] hello", time.UTC)
	if !ok {
		t.Fatal("failed to parse a well-formed timestamp")
	}
	if at.Day() != 5 || at.Month() != time.January || at.Year() != 2026 {
		t.Errorf("parsed %v, want 5 January 2026", at)
	}
	if rest != "hello" {
		t.Errorf("rest = %q, want %q", rest, "hello")
	}
}

func TestParseTimestamp_RejectsMalformed(t *testing.T) {
	for _, line := range []string{"", "no brackets", "[unclosed", "[not a date] x"} {
		if _, _, ok := parseTimestamp(line, time.UTC); ok {
			t.Errorf("parseTimestamp(%q) succeeded, want failure", line)
		}
	}
}

func TestParseUser_Fixture(t *testing.T) {
	// Exactly what the parser is expected to pick out of the real file.
	want := map[string]int{
		KindPlayerConnected:    3,
		KindPlayerDisconnected: 3,
		KindPlayerDied:         3,
		KindAccessDenied:       1,
	}

	got := make(map[string]int)
	for _, line := range readFixture(t, "user.txt") {
		if e, ok := ParseLine(FamilyUser, line, time.UTC); ok {
			got[e.Kind]++
		}
	}

	for kind, n := range want {
		if got[kind] != n {
			t.Errorf("%s: got %d, want %d", kind, got[kind], n)
		}
	}
	for kind, n := range got {
		if want[kind] == 0 {
			t.Errorf("unexpected kind %s (%d occurrences)", kind, n)
		}
	}
}

func TestParseUser_Connected(t *testing.T) {
	line := `[31-07-26 03:08:56.759] 76561198010785339 "dmetrikx" fully connected (10770,10271,0).`

	e, ok := ParseLine(FamilyUser, line, time.UTC)
	if !ok {
		t.Fatal("line not recognised")
	}
	if e.Kind != KindPlayerConnected {
		t.Errorf("Kind = %q, want %q", e.Kind, KindPlayerConnected)
	}
	if e.SteamID != "76561198010785339" {
		t.Errorf("SteamID = %q", e.SteamID)
	}
	if e.Name != "dmetrikx" {
		t.Errorf("Name = %q", e.Name)
	}
	if e.Pos == nil || e.Pos.X != 10770 || e.Pos.Y != 10271 || e.Pos.Z != 0 {
		t.Errorf("Pos = %+v", e.Pos)
	}
	if !e.At.Equal(time.Date(2026, 7, 31, 3, 8, 56, 759000000, time.UTC)) {
		t.Errorf("At = %v", e.At)
	}
}

func TestParseUser_DeathClassifiesPvP(t *testing.T) {
	cases := []struct {
		line    string
		wantPvP string
	}{
		{`[31-07-26 05:06:44.952] user LvlXLugia died at (10763,10322,0) (non pvp).`, "false"},
		{`[31-07-26 05:06:44.952] user LvlXLugia died at (10763,10322,0) (pvp).`, "true"},
	}
	for _, tc := range cases {
		e, ok := ParseLine(FamilyUser, tc.line, time.UTC)
		if !ok {
			t.Fatalf("line not recognised: %s", tc.line)
		}
		if e.Kind != KindPlayerDied {
			t.Errorf("Kind = %q, want %q", e.Kind, KindPlayerDied)
		}
		if e.Fields["pvp"] != tc.wantPvP {
			t.Errorf("pvp = %q, want %q", e.Fields["pvp"], tc.wantPvP)
		}
		// This line identifies the player by name only; the Steam ID has to
		// come from PerkLog.
		if e.SteamID != "" {
			t.Errorf("SteamID = %q, want empty for a user.txt death line", e.SteamID)
		}
		if e.Name != "LvlXLugia" {
			t.Errorf("Name = %q", e.Name)
		}
	}
}

func TestParseUser_IgnoresNoise(t *testing.T) {
	// Real lines from the file that must NOT become events. "allowed to join"
	// in particular is not a session start: two observed players were allowed
	// and then sat in the login queue.
	for _, line := range []string{
		`[31-07-26 02:56:52.962] 76561197988709747 "Choopatroopa" attempting to join.`,
		`[31-07-26 02:56:52.962] 76561197988709747 "Choopatroopa" allowed to join.`,
		`[31-07-26 03:08:24.326] 76561198010785339 "dmetrikx" attempting to join used queue.`,
		`[31-07-26 03:08:54.385] player dmetrikx loading time was: 26328 ms.`,
		`[31-07-26 02:56:51.428] Connection add index=0 guid=477381614908427100 id=null.`,
		`[31-07-26 04:07:01.103] Connection remove index=3 guid=657525641796983767 id=76561199635685466.`,
		`[31-07-26 04:52:17.258] Player dmetrikx just ate spoiled food Burger with poison power 3.496767.`,
	} {
		if e, ok := ParseLine(FamilyUser, line, time.UTC); ok {
			t.Errorf("noise line produced %s: %s", e.Kind, line)
		}
	}
}

func TestParsePerk_Fixture(t *testing.T) {
	want := map[string]int{
		// PerkLog's [Login] is KindPlayerLogin, never KindPlayerConnected:
		// only user.txt starts a session. Emitting both opened two sessions
		// per connect and inflated everyone's playtime.
		KindPlayerLogin:      2,
		KindSkillSnapshot:    2,
		KindPlayerDied:       3,
		KindCharacterCreated: 2,
	}

	got := make(map[string]int)
	for _, line := range readFixture(t, "PerkLog.txt") {
		if e, ok := ParseLine(FamilyPerk, line, time.UTC); ok {
			got[e.Kind]++
		}
	}

	for kind, n := range want {
		if got[kind] != n {
			t.Errorf("%s: got %d, want %d", kind, got[kind], n)
		}
	}
}

func TestParsePerk_DeathCarriesHoursSurvived(t *testing.T) {
	line := `[31-07-26 20:43:52.740] [76561197988709747][Choopatroopa][10743,10485,0][Died][Hours Survived: 47].`

	e, ok := ParseLine(FamilyPerk, line, time.UTC)
	if !ok {
		t.Fatal("line not recognised")
	}
	if e.Kind != KindPlayerDied {
		t.Errorf("Kind = %q, want %q", e.Kind, KindPlayerDied)
	}
	// PerkLog is the ONLY source of hours survived — it is what makes an
	// obituary say something more interesting than "someone died".
	if e.Fields["hours_survived"] != "47" {
		t.Errorf("hours_survived = %q, want 47", e.Fields["hours_survived"])
	}
	if e.SteamID != "76561197988709747" {
		t.Errorf("SteamID = %q", e.SteamID)
	}
}

func TestParsePerk_SkillSnapshot(t *testing.T) {
	line := `[31-07-26 03:08:57.294] [76561198010785339][dmetrikx][10770,10271,0][Cooking=0, Fitness=6, Strength=5, Blunt=2, Axe=1, Butchering=3, Glassmaking=0][Hours Survived: 0].`

	e, ok := ParseLine(FamilyPerk, line, time.UTC)
	if !ok {
		t.Fatal("line not recognised")
	}
	if e.Kind != KindSkillSnapshot {
		t.Fatalf("Kind = %q, want %q", e.Kind, KindSkillSnapshot)
	}
	if len(e.Skills) != 7 {
		t.Errorf("parsed %d skills, want 7: %v", len(e.Skills), e.Skills)
	}
	for perk, want := range map[string]int{
		"Cooking": 0, "Fitness": 6, "Strength": 5, "Blunt": 2, "Axe": 1,
		// B42 additions — these must parse without being on any hardcoded list.
		"Butchering": 3, "Glassmaking": 0,
	} {
		if got := e.Skills[perk]; got != want {
			t.Errorf("%s = %d, want %d", perk, got, want)
		}
	}
}

func TestParsePerk_UnknownPerkNamesStillParse(t *testing.T) {
	// A future build adding a perk must not break the whole snapshot.
	line := `[31-07-26 03:08:57.294] [76561198010785339][dmetrikx][10770,10271,0][Fitness=6, Zombiology=4][Hours Survived: 0].`

	e, ok := ParseLine(FamilyPerk, line, time.UTC)
	if !ok {
		t.Fatal("line not recognised")
	}
	if e.Skills["Zombiology"] != 4 {
		t.Errorf("unknown perk dropped: %v", e.Skills)
	}
}

func TestParsePerk_MalformedPairSkipsOnlyThatPerk(t *testing.T) {
	line := `[31-07-26 03:08:57.294] [76561198010785339][dmetrikx][10770,10271,0][Fitness=6, Broken=NaN, Strength=5][Hours Survived: 0].`

	e, ok := ParseLine(FamilyPerk, line, time.UTC)
	if !ok {
		t.Fatal("line not recognised")
	}
	if len(e.Skills) != 2 || e.Skills["Fitness"] != 6 || e.Skills["Strength"] != 5 {
		t.Errorf("one bad pair cost more than itself: %v", e.Skills)
	}
}

func TestParsePerk_LoginIsNotASessionStart(t *testing.T) {
	// Regression guard: user.txt "fully connected" and PerkLog "[Login]"
	// describe the same connect a second or two apart. If both mapped to
	// KindPlayerConnected, every connect would open two sessions.
	line := `[31-07-26 03:08:57.293] [76561198010785339][dmetrikx][10770,10271,0][Login][Hours Survived: 0].`

	e, ok := ParseLine(FamilyPerk, line, time.UTC)
	if !ok {
		t.Fatal("line not recognised")
	}
	if e.Kind == KindPlayerConnected {
		t.Fatal("PerkLog [Login] must not be KindPlayerConnected — it would double-open sessions")
	}
	if e.Kind != KindPlayerLogin {
		t.Errorf("Kind = %q, want %q", e.Kind, KindPlayerLogin)
	}
}

func TestParsePerk_CreatedPlayer(t *testing.T) {
	line := `[31-07-26 05:08:41.018] [76561199635685466][LvlXLugia][10997,9699,0][Created Player 1][Hours Survived: 0].`

	e, ok := ParseLine(FamilyPerk, line, time.UTC)
	if !ok {
		t.Fatal("line not recognised")
	}
	if e.Kind != KindCharacterCreated {
		t.Errorf("Kind = %q, want %q", e.Kind, KindCharacterCreated)
	}
}

func TestParseLine_UnconsumedFamiliesReturnFalse(t *testing.T) {
	for _, line := range readFixture(t, "connections.txt") {
		if _, ok := ParseLine(FamilyConnections, line, time.UTC); ok {
			t.Errorf("unexpectedly consumed %q", line)
		}
	}
}

func TestZombieAttackIsAHitOnTheSurvivor(t *testing.T) {
	line := `[31-07-26 03:13:55.952][INFO] Combat: "Alice" (10751,10283,0) hit "Alice" (10752,10283,0) weapon="zombie" damage=-1.000000.`
	event, ok := ParseLine(FamilyPvP, line, time.UTC)
	if !ok || event.Kind != KindZombieAttack || event.Name != "Alice" || event.Pos == nil ||
		event.Pos.X != 10752 || len(event.Fields) != 0 {
		t.Fatalf("unexpected zombie attack: %#v", event)
	}
	structured := `[31-07-26 03:13:55.952][INFO] Combat: wielder="Alice" coords="(10751,10283,0)" hit target="Alice" coords="(10752,10283,0)" weapon="zombie" damage=-1.000000.`
	if event, ok := ParseLine(FamilyPvP, structured, time.UTC); !ok || event.Name != "Alice" || event.Kind != KindZombieAttack {
		t.Fatalf("structured attack: %#v", event)
	}
	for _, unrelated := range []string{
		strings.Replace(line, `hit "Alice"`, `hit "Bob"`, 1), strings.Replace(line, `"zombie"`, `"Axe"`, 1),
	} {
		if _, ok := ParseLine(FamilyPvP, unrelated, time.UTC); ok {
			t.Fatalf("unrelated combat parsed as a zombie attack: %s", unrelated)
		}
	}
}

func TestParseLine_EveryFixtureLineIsEitherParsedOrDeliberatelyIgnored(t *testing.T) {
	// A guard against silent regression: if a future edit breaks a regex,
	// the counts above drop and this reports how much of each file we
	// actually understand.
	for _, tc := range []struct {
		file   string
		family Family
		want   int
	}{
		{"user.txt", FamilyUser, 10},
		{"PerkLog.txt", FamilyPerk, 9},
		{"pvp.txt", FamilyPvP, 6},
	} {
		lines := readFixture(t, tc.file)
		parsed := 0
		for _, line := range lines {
			if _, ok := ParseLine(tc.family, line, time.UTC); ok {
				parsed++
			}
		}
		if parsed != tc.want {
			t.Errorf("%s: parsed %d of %d lines, want %d", tc.file, parsed, len(lines), tc.want)
		}
	}
}
