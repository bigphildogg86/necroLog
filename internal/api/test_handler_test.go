package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Dmetrikx/necrolog/internal/llm"
	"github.com/Dmetrikx/necrolog/internal/notify"
	"github.com/Dmetrikx/necrolog/internal/notify/discord"
	"github.com/Dmetrikx/necrolog/internal/obituary"
	"github.com/Dmetrikx/necrolog/internal/repository"
)

func TestRegenerateObituaryWorksForInactiveWorld(t *testing.T) {
	db := harnessDB(t)
	ctx := context.Background()
	if err := repository.ConfigureWorld(ctx, db, "rosewood", "Rosewood"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		INSERT INTO deaths (world_id, player_id, died_at) VALUES ('rosewood', 'bob', 1)`); err != nil {
		t.Fatal(err)
	}
	var deathID int64
	if err := db.QueryRow(`SELECT id FROM deaths WHERE world_id = 'rosewood'`).Scan(&deathID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		INSERT INTO obituaries (world_id, death_id, status, body, created_at)
		VALUES ('rosewood', ?, 'generated', 'Old body', 1)`, deathID); err != nil {
		t.Fatal(err)
	}
	if err := repository.ConfigureWorld(ctx, db, "muldraugh", "Muldraugh"); err != nil {
		t.Fatal(err)
	}

	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("id", strconv.FormatInt(deathID, 10))
	req := httptest.NewRequest(http.MethodPost, "/api/deaths/1/obituary/regenerate", nil)
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, routeCtx))
	rec := httptest.NewRecorder()
	NewTestHandler(TestDeps{DB: db}).RegenerateObituary(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if got := countRows(t, db, "obituaries"); got != 0 {
		t.Fatalf("obituaries = %d, want 0", got)
	}
}

type fakeProvider struct {
	text  string
	err   error
	calls int
}

func (f *fakeProvider) Name() string { return "fake" }

func (f *fakeProvider) Complete(context.Context, llm.Request) (llm.Response, error) {
	f.calls++
	if f.err != nil {
		return llm.Response{}, f.err
	}
	return llm.Response{Text: f.text, Model: "fake-model-1"}, nil
}

func harnessDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := repository.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := repository.Migrate(db, nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	at := time.Now().Add(-time.Hour).UnixMilli()
	if _, err := db.Exec(
		`INSERT INTO players (id, display_name, first_seen_at, last_seen_at, death_count, total_playtime_ms)
		 VALUES ('bob', 'Bob', ?, ?, 2, 3600000)`, at, at); err != nil {
		t.Fatalf("insert player: %v", err)
	}
	return db
}

func countRows(t *testing.T, db *sql.DB, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// postJSON runs one harness request through a chi-free handler call. The
// regenerate route needs a URL param, so it is exercised separately.
func postJSON(t *testing.T, h http.HandlerFunc, body any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodPost, "/api/test/obituary", strings.NewReader(string(raw))))

	var decoded map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode response (%d): %s", rec.Code, rec.Body.String())
	}
	return rec, decoded
}

// TestObituaryHarnessWritesNothing is the regression this whole design exists
// to prevent.
//
// The outbox is keyed on dedupe_key, and that key names the real-world
// occurrence. If a test event were enqueued under "obituary:bob:<ts>", it
// would claim that key permanently -- and when Bob actually died at that
// instant, the genuine alert would be silently swallowed as a duplicate. The
// failure would be invisible: no error, no log line, just a death that never
// got announced.
//
// So the harness renders and posts directly, and touches no table at all.
func TestObituaryHarnessWritesNothing(t *testing.T) {
	db := harnessDB(t)

	var posted int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		posted++
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	h := NewTestHandler(TestDeps{
		DB:                 db,
		Generator:          obituary.NewGenerator(&fakeProvider{text: "Bob is gone."}),
		TestSink:           discord.New(discord.Config{WebhookURL: srv.URL}),
		ConfiguredProvider: "fake",
	})

	_, resp := postJSON(t, h.Obituary, map[string]any{
		"player_id": "bob", "send": true, "target": "test",
	})

	if resp["sent"] != true {
		t.Fatalf("send failed: %v", resp)
	}
	if posted != 1 {
		t.Errorf("posted %d times, want 1", posted)
	}

	for _, table := range []string{"notifications", "deaths", "obituaries", "events"} {
		if n := countRows(t, db, table); n != 0 {
			t.Errorf("harness wrote %d rows to %s, want 0", n, table)
		}
	}
}

// TestRealDeathStillAnnouncesAfterATestSend is the other half of the same
// property: having tested a player, that player's next real death must still
// produce an alert.
func TestRealDeathStillAnnouncesAfterATestSend(t *testing.T) {
	ctx := context.Background()
	db := harnessDB(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	h := NewTestHandler(TestDeps{
		DB:                 db,
		Generator:          obituary.NewGenerator(&fakeProvider{text: "A dry run."}),
		TestSink:           discord.New(discord.Config{WebhookURL: srv.URL}),
		ConfiguredProvider: "fake",
	})

	// Test the harness against a death "as of now"...
	testAt := time.Now()
	if _, resp := postJSON(t, h.Obituary, map[string]any{
		"player_id": "bob", "send": true, "target": "test",
	}); resp["sent"] != true {
		t.Fatalf("send failed: %v", resp)
	}

	// ...then have Bob genuinely die at that same instant, which is the worst
	// case for a dedupe collision.
	if _, err := db.Exec(
		`INSERT INTO deaths (player_id, died_at, is_pvp) VALUES ('bob', ?, 0)`,
		testAt.UnixMilli()); err != nil {
		t.Fatalf("insert death: %v", err)
	}

	outbox := notify.NewOutbox(db, nil)
	recorded, err := outbox.Enqueue(ctx, obituary.ObituaryEvent(obituary.Death{
		PlayerID: "bob", DisplayName: "Bob", DiedAt: testAt,
	}, obituary.Persona{Username: "The Chronicler"}, "Bob is worm food", "The real one."))
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if !recorded {
		t.Fatal("the real death was swallowed as a duplicate of the test send")
	}
	if n := countRows(t, db, "notifications"); n != 1 {
		t.Errorf("%d notifications, want 1", n)
	}
}

func TestObituaryHarnessDryRunPostsNothing(t *testing.T) {
	db := harnessDB(t)

	var posted int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		posted++
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	provider := &fakeProvider{text: "Bob is gone."}
	h := NewTestHandler(TestDeps{
		DB:                 db,
		Generator:          obituary.NewGenerator(provider),
		TestSink:           discord.New(discord.Config{WebhookURL: srv.URL}),
		ConfiguredProvider: "fake",
	})

	// send:false is the cheap default for iterating on a prompt -- one model
	// call, no message in anyone's channel.
	_, resp := postJSON(t, h.Obituary, map[string]any{"player_id": "bob"})

	if resp["sent"] != false {
		t.Errorf("sent = %v, want false", resp["sent"])
	}
	if posted != 0 {
		t.Errorf("posted %d times on a dry run, want 0", posted)
	}
	if provider.calls != 1 {
		t.Errorf("provider called %d times, want 1", provider.calls)
	}
	// The point of a dry run is seeing both halves of the round trip.
	if resp["body"] != "Bob is gone." {
		t.Errorf("body = %v", resp["body"])
	}
	if p, _ := resp["prompt"].(string); !strings.Contains(p, "name: Bob") {
		t.Errorf("prompt not returned: %v", resp["prompt"])
	}
	if _, ok := resp["payload"]; !ok {
		t.Error("payload should show what would hit Discord")
	}
}

func TestObituaryHarnessShowsTheFallbackWhenGenerationFails(t *testing.T) {
	db := harnessDB(t)
	h := NewTestHandler(TestDeps{
		DB:                 db,
		Generator:          obituary.NewGenerator(&fakeProvider{err: llm.ErrRefused}),
		ConfiguredProvider: "fake",
	})

	// What the channel actually receives when a model declines is part of
	// what is being tested, so show the fallback rather than only the error.
	_, resp := postJSON(t, h.Obituary, map[string]any{"player_id": "bob"})

	if resp["fallback"] != true {
		t.Errorf("fallback = %v, want true", resp["fallback"])
	}
	if resp["generation_error"] == nil {
		t.Error("generation_error should explain why")
	}
	if _, ok := resp["payload"]; !ok {
		t.Error("the fallback payload should still be rendered")
	}
}

func TestObituaryHarnessPreviewsTheFallbackWithNoAPIKey(t *testing.T) {
	db := harnessDB(t)

	var posted int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		posted++
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	// No provider at all. This is the state of every operator who has not set
	// a key, and it must still be testable: the plain embed is exactly what a
	// real death produces here, and checking the webhook shouldn't require
	// buying model credits first.
	h := NewTestHandler(TestDeps{
		DB:                 db,
		Generator:          obituary.NewGenerator(nil),
		TestSink:           discord.New(discord.Config{WebhookURL: srv.URL}),
		ConfiguredProvider: llm.ProviderAnthropic,
	})

	rec, resp := postJSON(t, h.Obituary, map[string]any{
		"player_id": "bob", "send": true, "target": "test",
	})

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %v", rec.Code, resp)
	}
	if resp["fallback"] != true {
		t.Errorf("fallback = %v, want true", resp["fallback"])
	}
	if resp["sent"] != true || posted != 1 {
		t.Errorf("the plain embed should still be postable: sent=%v posted=%d", resp["sent"], posted)
	}
	// The prompt is still worth showing: a persona can be worked on before a
	// key is in place.
	if p, _ := resp["prompt"].(string); !strings.Contains(p, "name: Bob") {
		t.Errorf("prompt not returned: %v", resp["prompt"])
	}
}

func TestObituaryHarnessRejectsUnknownProvider(t *testing.T) {
	db := harnessDB(t)
	h := NewTestHandler(TestDeps{
		DB:                 db,
		Generator:          obituary.NewGenerator(&fakeProvider{text: "x"}),
		ConfiguredProvider: "fake",
		ProviderFor: func(name string) (llm.Provider, error) {
			return llm.New(llm.Config{Provider: name, APIKey: "k"})
		},
	})

	// A typo'd provider name is a client error, distinct from a known
	// provider with no key configured.
	rec, _ := postJSON(t, h.Obituary, map[string]any{
		"player_id": "bob", "provider": "openai",
	})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

func TestObituaryHarnessGuardsTheLiveChannel(t *testing.T) {
	db := harnessDB(t)

	var posted int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		posted++
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	h := NewTestHandler(TestDeps{
		DB:                 db,
		Generator:          obituary.NewGenerator(&fakeProvider{text: "x"}),
		ProdSink:           discord.New(discord.Config{WebhookURL: srv.URL}),
		ConfiguredProvider: "fake",
	})

	// Posting a fake death into the channel people actually read should take
	// more than one careless click.
	rec, _ := postJSON(t, h.Obituary, map[string]any{
		"player_id": "bob", "send": true, "target": "prod",
	})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 without confirm", rec.Code)
	}
	if posted != 0 {
		t.Errorf("posted %d times without confirmation, want 0", posted)
	}

	// With an explicit confirmation it goes through.
	_, resp := postJSON(t, h.Obituary, map[string]any{
		"player_id": "bob", "send": true, "target": "prod", "confirm": true,
	})
	if resp["sent"] != true {
		t.Fatalf("confirmed send failed: %v", resp)
	}
	if posted != 1 {
		t.Errorf("posted %d times, want 1", posted)
	}
}

func TestObituaryHarnessReportsMissingTestWebhook(t *testing.T) {
	db := harnessDB(t)
	h := NewTestHandler(TestDeps{
		DB:                 db,
		Generator:          obituary.NewGenerator(&fakeProvider{text: "x"}),
		ConfiguredProvider: "fake",
	})

	rec, _ := postJSON(t, h.Obituary, map[string]any{
		"player_id": "bob", "send": true, "target": "test",
	})
	if rec.Code != http.StatusPreconditionFailed {
		t.Errorf("status = %d, want 412 with no test webhook", rec.Code)
	}
}

func TestObituaryHarnessRejectsUnknownPlayer(t *testing.T) {
	db := harnessDB(t)
	h := NewTestHandler(TestDeps{
		DB:                 db,
		Generator:          obituary.NewGenerator(&fakeProvider{text: "x"}),
		ConfiguredProvider: "fake",
	})

	rec, _ := postJSON(t, h.Obituary, map[string]any{"player_id": "nobody"})
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestObituaryHarnessHonoursDeathOverrides(t *testing.T) {
	db := harnessDB(t)
	h := NewTestHandler(TestDeps{
		DB:                 db,
		Generator:          obituary.NewGenerator(&fakeProvider{text: "x"}),
		ConfiguredProvider: "fake",
	})

	// The pvp flag and the survived field are the two paths a real death may
	// or may not exercise, depending on which log file landed first. The flag
	// shows as a field rather than in the title: the headline is a euphemism
	// now and may not name the killer at all.
	_, resp := postJSON(t, h.Obituary, map[string]any{
		"player_id": "bob", "is_pvp": true, "hours_alive": 50.0,
	})

	payload, _ := json.Marshal(resp["payload"])
	body := string(payload)
	if !strings.Contains(body, `"name":"Killed by","value":"another player"`) {
		t.Errorf("pvp override not applied:\n%s", body)
	}
	if !strings.Contains(body, "2 days, 2 hours") {
		t.Errorf("hours_alive override not applied:\n%s", body)
	}
}

func TestHarnessConfigReportsWhatIsAvailable(t *testing.T) {
	db := harnessDB(t)
	h := NewTestHandler(TestDeps{
		DB:                 db,
		Generator:          obituary.NewGenerator(nil),
		ConfiguredProvider: llm.ProviderXAI,
	})

	rec := httptest.NewRecorder()
	h.Config(rec, httptest.NewRequest(http.MethodGet, "/api/test/config", nil))

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %s", rec.Body.String())
	}

	// The UI disables controls from this rather than letting the operator
	// discover the gap by submitting the form.
	if resp["generation_enabled"] != false {
		t.Errorf("generation_enabled = %v, want false", resp["generation_enabled"])
	}
	targets, _ := resp["targets"].(map[string]any)
	if targets["prod"] != false || targets["test"] != false {
		t.Errorf("targets = %v, want both false", targets)
	}
	if resp["configured_provider"] != llm.ProviderXAI {
		t.Errorf("configured_provider = %v", resp["configured_provider"])
	}
	providers, _ := resp["providers"].([]any)
	if !slices.Contains(providers, any(llm.ProviderOllama)) {
		t.Errorf("providers = %v, want ollama available to the preview", providers)
	}
	// The default persona from migration 0002 should be listed.
	if personas, _ := resp["personas"].([]any); len(personas) == 0 {
		t.Error("no personas listed")
	}
}
