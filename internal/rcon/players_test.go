package rcon

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParsePlayers_RealFixture(t *testing.T) {
	// Captured verbatim from the live server: "Players connected (1): \n-Choopatroopa\n"
	// — note the trailing space after the colon.
	b, err := os.ReadFile(filepath.Join("testdata", "players.txt"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	raw := string(b)

	got := ParsePlayers(raw)
	if len(got) != 1 {
		t.Fatalf("parsed %d players, want 1: %+v", len(got), got)
	}
	if got[0].Name != "Choopatroopa" {
		t.Errorf("Name = %q, want Choopatroopa", got[0].Name)
	}

	// The header count must agree, which is the cross-check that catches a
	// future build dropping the dash prefix.
	if n := ParsePlayerCount(raw); n != len(got) {
		t.Errorf("header count %d disagrees with %d parsed names", n, len(got))
	}
}

func TestParsePlayers(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want []string
	}{
		{
			name: "empty server",
			raw:  "Players connected (0): \n",
			want: nil,
		},
		{
			name: "several players",
			raw:  "Players connected (3): \n-alice\n-bob\n-carol\n",
			want: []string{"alice", "bob", "carol"},
		},
		{
			name: "CRLF line endings",
			raw:  "Players connected (2): \r\n-alice\r\n-bob\r\n",
			want: []string{"alice", "bob"},
		},
		{
			name: "names containing spaces and dashes",
			raw:  "Players connected (2): \n-Jean-Luc Picard\n-a b c\n",
			want: []string{"Jean-Luc Picard", "a b c"},
		},
		{
			name: "blank lines are skipped",
			raw:  "Players connected (1): \n\n-alice\n\n",
			want: []string{"alice"},
		},
		{
			name: "no response at all",
			raw:  "",
			want: nil,
		},
		{
			// A header reworded by a future build must not break the list.
			name: "unfamiliar header still yields names",
			raw:  "Connected survivors [2]\n-alice\n-bob\n",
			want: []string{"alice", "bob"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParsePlayers(tc.raw)
			if len(got) != len(tc.want) {
				t.Fatalf("parsed %d players, want %d: %+v", len(got), len(tc.want), got)
			}
			for i := range tc.want {
				if got[i].Name != tc.want[i] {
					t.Errorf("player %d = %q, want %q", i, got[i].Name, tc.want[i])
				}
			}
		})
	}
}

func TestParsePlayerCount(t *testing.T) {
	cases := []struct {
		raw  string
		want int
	}{
		{"Players connected (0): \n", 0},
		{"Players connected (12): \n-a\n", 12},
		{"no count here\n", -1},
		{"", -1},
		{"Players connected (abc): \n", -1},
	}
	for _, tc := range cases {
		if got := ParsePlayerCount(tc.raw); got != tc.want {
			t.Errorf("ParsePlayerCount(%q) = %d, want %d", tc.raw, got, tc.want)
		}
	}
}

func TestQuery_RejectsMutatingCommands(t *testing.T) {
	// The safety invariant, enforced rather than documented. These all exist
	// on a real B42 server (confirmed via `help`) and must be unreachable.
	c := New("127.0.0.1:1", "pw", 0)
	for _, cmd := range []string{
		"quit", "kick alice", "kickuser alice", "banid 123", "banuser alice",
		"save", "servermsg hi", "additem alice Base.Axe", "removezombies",
		"godmod alice", "changeoption x y", "reloadlua", "noclip alice",
		"players; quit", "PLAYERS", " players",
	} {
		if _, err := c.Query(t.Context(), cmd); err == nil {
			t.Errorf("Query(%q) was allowed", cmd)
		}
	}
}
