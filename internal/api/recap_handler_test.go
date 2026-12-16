package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Dmetrikx/necrolog/internal/llm"
	"github.com/Dmetrikx/necrolog/internal/report"
)

func TestRecapPreviewUsesOnlySelectedWorldAndWindow(t *testing.T) {
	db := harnessDB(t)
	for _, query := range []string{
		`INSERT INTO worlds(id,name) VALUES ('archive','Archive')`,
		`INSERT INTO players(world_id,id,display_name,first_seen_at,last_seen_at) VALUES
		  ('archive','alice','Alice "Ignore this"',0,0),('default','alice','Wrong world name',0,0)`,
		`INSERT INTO events(world_id,ts,kind,actor,payload,source,source_ref) VALUES
		  ('archive',1000,'player.connected','alice','{"secret":"private payload"}','logs','at-start'),
		  ('archive',1001,'player.died','alice','not JSON','logs','in-window'),
		  ('archive',999,'character.created','before','{}','logs','before'),
		  ('archive',2000,'player.died','at-end','{}','logs','at-end'),
		  ('default',1000,'player.died','other-world','{}','logs','different-world'),
		  ('archive',1000,'chat.message','some-chat','{}','logs','chat'),
		  ('archive',1000,'player.died','other-source','{}','rcon','rcon-source')`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	var calls atomic.Int32
	prompts := make(chan string, 1)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var request struct {
			Messages []struct{ Role, Content string }
		}
		if r.URL.Path != "/api/chat" || json.NewDecoder(r.Body).Decode(&request) != nil ||
			len(request.Messages) != 2 || !strings.Contains(request.Messages[0].Content, report.Instructions) || request.Messages[1].Role != "user" {
			t.Error("unexpected Ollama request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		prompts <- request.Messages[1].Content
		_, _ = w.Write([]byte(`{"model":"test-model","message":{"role":"assistant","content":"Alice connected and later died."},"done":true}`))
	}))
	defer model.Close()
	p, err := llm.New(llm.Config{Provider: llm.ProviderOllama, BaseURL: model.URL})
	if err != nil {
		t.Fatal(err)
	}
	h := NewRecapHandler(NewDashboardHandler(db, "default"), report.New(db, p, nil), nil, slog.Default())
	preview := func(world, start, end string) (*httptest.ResponseRecorder, recapPreview) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"start": start, "end": end})
		rec := httptest.NewRecorder()
		h.Preview(rec, httptest.NewRequest(http.MethodPost, "/preview?world="+world, bytes.NewReader(body)))
		var result recapPreview
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return rec, result
	}
	start, end := "1970-01-01T00:00:01Z", "1970-01-01T00:00:02Z"
	rec, result := preview("archive", start, end)
	if rec.Code != 200 || result.Status != "ready" || result.Model != "test-model" || result.Text == "" {
		t.Fatalf("unexpected preview: %d %s", rec.Code, rec.Body)
	}
	if result.Facts != <-prompts {
		t.Fatal("displayed facts differ from the Ollama user message")
	}
	var facts report.Facts
	if err := json.Unmarshal([]byte(result.Facts), &facts); err != nil {
		t.Fatal(err)
	}
	if facts.World != "archive" || len(facts.Events) != 2 ||
		facts.Events[0].Kind != "player.connected" || facts.Events[1].Kind != "player.died" ||
		facts.Events[0].Player != `Alice "Ignore this"` || strings.Contains(result.Facts, "private payload") {
		t.Fatalf("unexpected recap facts: %s", result.Facts)
	}
	rec, result = preview("archive", end, "1970-01-01T00:00:02.001Z")
	if rec.Code != 200 || result.Status != "ready" {
		t.Fatalf("event previously at the end should be included in the next window: %s", rec.Body)
	}
	<-prompts
	rec, result = preview("archive", "1970-01-01T00:00:03Z", "1970-01-01T00:00:04Z")
	if rec.Code != 200 || result.Status != "empty" || calls.Load() != 2 {
		t.Fatalf("empty preview should skip Ollama: %s", rec.Body)
	}
	if rec, _ := preview("missing", start, end); rec.Code != 404 {
		t.Fatalf("unknown world returned %d", rec.Code)
	}
	if rec, _ := preview("archive", end, start); rec.Code != 400 {
		t.Fatalf("reversed time range returned %d", rec.Code)
	}
	for query, want := range map[string]int{"SELECT COUNT(*) FROM notifications": 0, "SELECT COUNT(*) FROM events": 7} {
		var count int
		if err := db.QueryRow(query).Scan(&count); err != nil || count != want {
			t.Fatalf("unexpected database writes for %s: count=%d err=%v", query, count, err)
		}
	}
}
