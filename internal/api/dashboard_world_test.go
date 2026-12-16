package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
