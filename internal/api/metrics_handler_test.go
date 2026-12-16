package api

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Dmetrikx/necrolog/internal/prometheus"
)

func TestMetricsAPIUsesSelectedWorld(t *testing.T) {
	db := harnessDB(t)
	if _, err := db.Exec(`INSERT INTO worlds (id, name) VALUES ('servertest', 'Test')`); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query().Get("query"); !strings.Contains(q, `world="servertest"`) || strings.Contains(q, "raw-query") {
			t.Errorf("unscoped query %q", q)
		}
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[]}}`)
	}))
	defer upstream.Close()
	client, err := prometheus.New(upstream.URL, "pzserver")
	if err != nil {
		t.Fatal(err)
	}
	handler := NewMetricsHandler(NewDashboardHandler(db, "default"), client, slog.Default())
	for _, test := range []struct {
		query  string
		status int
		body   string
	}{
		{"world=servertest&range=1h&query=raw-query", 200, `"world_id":"servertest"`},
		{"world=missing", 404, "no such world"},
		{"world=servertest&range=90d", 400, "range must be"},
	} {
		rec := httptest.NewRecorder()
		handler.History(rec, httptest.NewRequest(http.MethodGet, "/api/server/metrics/history?"+test.query, nil))
		if rec.Code != test.status || !strings.Contains(rec.Body.String(), test.body) {
			t.Errorf("%s: %d %s", test.query, rec.Code, rec.Body.String())
		}
	}
	var active string
	if err := db.QueryRow(`SELECT world_id FROM active_world`).Scan(&active); err != nil || active != "default" {
		t.Fatalf("active world = %q, error = %v", active, err)
	}
}
