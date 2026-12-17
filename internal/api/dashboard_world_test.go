package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/Dmetrikx/necrolog/internal/repository"
)

func TestDashboardPlayersFiltersByWorldWithoutChangingActiveWorld(t *testing.T) {
	db := harnessDB(t)
	if err := repository.ConfigureWorld(context.Background(), db, "rosewood", "Rosewood"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO worlds (id, name) VALUES ('muldraugh', 'Muldraugh')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		INSERT INTO players (world_id, id, display_name, first_seen_at, last_seen_at)
		VALUES ('muldraugh', 'bob', 'Other Bob', 1, 2)`); err != nil {
		t.Fatal(err)
	}

	h := NewDashboardHandler(db, "rosewood")
	rec := httptest.NewRecorder()
	h.Players(rec, httptest.NewRequest(http.MethodGet, "/api/players?world=muldraugh", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var response struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Total != 1 || len(response.Items) != 1 {
		t.Fatalf("response = %#v", response)
	}
	if response.Items[0]["world_id"] != "muldraugh" || response.Items[0]["display_name"] != "Other Bob" {
		t.Fatalf("item = %#v", response.Items[0])
	}

	var active string
	if err := db.QueryRow(`SELECT world_id FROM active_world WHERE singleton = 1`).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != "rosewood" {
		t.Fatalf("world filter changed active world to %q", active)
	}
}

func TestDashboardWorldFilterRejectsUnknownWorld(t *testing.T) {
	h := NewDashboardHandler(harnessDB(t), "default")
	rec := httptest.NewRecorder()
	h.Players(rec, httptest.NewRequest(http.MethodGet, "/api/players?world=missing", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestDashboardDeathsKeepsWorldScopedJoins(t *testing.T) {
	db := harnessDB(t)
	if err := repository.ConfigureWorld(context.Background(), db, "rosewood", "Rosewood"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO worlds (id, name) VALUES ('muldraugh', 'Muldraugh')`); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range []string{
		`INSERT INTO players (world_id, id, display_name, first_seen_at, last_seen_at) VALUES ('rosewood', 'same', 'Rosewood Bob', 1, 2)`,
		`INSERT INTO players (world_id, id, display_name, first_seen_at, last_seen_at) VALUES ('muldraugh', 'same', 'Muldraugh Bob', 1, 2)`,
		`INSERT INTO deaths (id, world_id, player_id, died_at) VALUES (99, 'rosewood', 'same', 2)`,
		`INSERT INTO deaths (id, world_id, player_id, died_at) VALUES (100, 'muldraugh', 'same', 2)`,
		`INSERT INTO obituaries (world_id, death_id, status, body, created_at) VALUES ('rosewood', 99, 'generated', 'Rosewood obituary', 2)`,
		`INSERT INTO obituaries (world_id, death_id, status, body, created_at) VALUES ('muldraugh', 100, 'generated', 'Muldraugh obituary', 2)`,
	} {
		if _, err := db.Exec(fixture); err != nil {
			t.Fatal(err)
		}
	}

	h := NewDashboardHandler(db, "rosewood")
	rec := httptest.NewRecorder()
	h.Deaths(rec, httptest.NewRequest(http.MethodGet, "/api/deaths?world=muldraugh", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var response struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Total != 1 || len(response.Items) != 1 {
		t.Fatalf("response = %#v", response)
	}
	item := response.Items[0]
	if item["display_name"] != "Muldraugh Bob" || item["obituary"] != "Muldraugh obituary" {
		t.Fatalf("cross-world joined item = %#v", item)
	}
}

func TestDashboardStatsRanksRecordedKillsWithinEachWorld(t *testing.T) {
	db := harnessDB(t)
	if err := repository.ConfigureWorld(context.Background(), db, "rosewood", "Rosewood"); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range []string{
		`INSERT INTO worlds (id, name) VALUES ('muldraugh', 'Muldraugh'), ('riverside', 'Riverside')`,
		`INSERT INTO players (world_id, id, display_name, first_seen_at, last_seen_at) VALUES
			('rosewood', 'same', 'Alice', 1, 5), ('rosewood', 'zero', 'Bob', 1, 5),
			('rosewood', 'missing', 'Charlie', 1, 5), ('rosewood', 'other', 'Drew', 1, 5),
			('muldraugh', 'same', 'Different Alice', 1, 5)`,
		`INSERT INTO deaths (world_id, player_id, died_at, zombie_kills) VALUES
			('rosewood', 'same', 2, 7), ('rosewood', 'same', 3, 5),
			('rosewood', 'same', 4, NULL), ('rosewood', 'zero', 3, 0),
			('rosewood', 'missing', 3, NULL), ('rosewood', 'other', 2, 8),
			('muldraugh', 'same', 2, 50)`,
	} {
		if _, err := db.Exec(fixture); err != nil {
			t.Fatal(err)
		}
	}

	h := NewDashboardHandler(db, "rosewood")
	for _, tc := range []struct {
		world string
		want  []zombieKillLeader
	}{
		{"rosewood", []zombieKillLeader{
			{PlayerID: "same", DisplayName: "Alice", ZombieKills: 12, RecordedDeaths: 2, BestLifeKills: 7},
			{PlayerID: "other", DisplayName: "Drew", ZombieKills: 8, RecordedDeaths: 1, BestLifeKills: 8},
			{PlayerID: "zero", DisplayName: "Bob", ZombieKills: 0, RecordedDeaths: 1},
		}},
		{"muldraugh", []zombieKillLeader{
			{PlayerID: "same", DisplayName: "Different Alice", ZombieKills: 50, RecordedDeaths: 1, BestLifeKills: 50},
		}},
		{"riverside", []zombieKillLeader{}},
	} {
		t.Run(tc.world, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.Stats(rec, httptest.NewRequest(http.MethodGet, "/api/stats?world="+tc.world, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body)
			}
			var body struct {
				Leaders []zombieKillLeader `json:"zombie_kill_leaders"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Leaders == nil || !slices.Equal(body.Leaders, tc.want) {
				t.Fatalf("leaders = %+v, want %+v", body.Leaders, tc.want)
			}
			if tc.world == "rosewood" {
				var rankings struct {
					Best []zombieKillLeader `json:"zombie_kill_best_lives"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &rankings); err != nil {
					t.Fatal(err)
				}
				if len(rankings.Best) != 3 || rankings.Best[0].PlayerID != "other" || rankings.Best[0].BestLifeKills != 8 {
					t.Fatalf("single-life ranking = %+v", rankings.Best)
				}
			}
		})
	}
}

func TestDashboardInactiveWorldDoesNotReportStaleLiveState(t *testing.T) {
	db := harnessDB(t)
	if err := repository.ConfigureWorld(context.Background(), db, "rosewood", "Rosewood"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO server_pings (world_id, ts, online, player_count) VALUES ('rosewood', 1, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := repository.ConfigureWorld(context.Background(), db, "muldraugh", "Muldraugh"); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	NewDashboardHandler(db, "muldraugh").ServerStatus(rec,
		httptest.NewRequest(http.MethodGet, "/api/server/status?world=rosewood", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response["known"] != false || response["online"] != false {
		t.Fatalf("inactive status = %#v", response)
	}
}

func TestDashboardKillSnapshotsAreReplacedByFinalDeathCount(t *testing.T) {
	db := harnessDB(t)
	h := NewDashboardHandler(db, "default")
	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := db.Exec(statement, args...); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(total int64, current *int64) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.Stats(rec, httptest.NewRequest(http.MethodGet, "/api/stats", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", rec.Code, rec.Body)
		}
		var body struct {
			Leaders []zombieKillLeader `json:"zombie_kill_leaders"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if len(body.Leaders) != 1 || body.Leaders[0].ZombieKills != total {
			t.Fatalf("leaders = %+v, want %d kills", body.Leaders, total)
		}
		got := body.Leaders[0].CurrentKills
		if (got == nil) != (current == nil) || (got != nil && *got != *current) {
			t.Fatalf("wrong current character count: got %v, want %v", got, current)
		}
	}
	snapshot := func(at, kills int64, ref string) {
		t.Helper()
		exec(`INSERT INTO events (world_id, ts, kind, actor, payload, source, source_ref)
			VALUES ('default', ?, 'player.zombie_kill_snapshot', 'alice', json_object('zombie_kills', ?), 'logs', ?)`,
			at, kills, ref)
	}
	exec(`INSERT INTO players (world_id, id, display_name, first_seen_at, last_seen_at)
		VALUES ('default','alice','Alice',1,50)`)
	exec(`INSERT INTO deaths (world_id, player_id, died_at, zombie_kills)
		VALUES ('default','alice',10,3)`)
	snapshot(20, 2, "first")
	snapshot(25, 5, "latest")
	snapshot(22, 4, "late-replay")
	five := int64(5)
	expect(8, &five)
	exec(`INSERT INTO deaths (world_id, player_id, died_at, zombie_kills)
		VALUES ('default','alice',30,6)`)
	snapshot(28, 5, "replayed-after-death")
	expect(9, nil)
	snapshot(40, 1, "respawn")
	one := int64(1)
	expect(10, &one)
}
