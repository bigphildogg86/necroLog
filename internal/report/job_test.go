package report

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dmetrikx/necrolog/internal/llm"
	"github.com/Dmetrikx/necrolog/internal/notify"
	"github.com/Dmetrikx/necrolog/internal/notify/discord"
	"github.com/Dmetrikx/necrolog/internal/repository"
	"github.com/Dmetrikx/necrolog/internal/telemetry"
)

type reportModel struct {
	requests []llm.Request
	fail     bool
	text     string
}

func (p *reportModel) Name() string { return "ollama" }
func (p *reportModel) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	p.requests = append(p.requests, req)
	if p.fail {
		return llm.Response{}, errors.New("model temporarily unavailable")
	}
	if p.text != "" {
		return llm.Response{Model: "fixture", Text: p.text}, nil
	}
	return llm.Response{Model: "fixture", Text: "@everyone Alice connected."}, nil
}

func TestAcceptsReadableRecapAcrossLines(t *testing.T) {
	model := &reportModel{text: "\nAlice died after 18 hours.\r\n\r\nBob took three hits.\n"}
	result, _, err := New(nil, model, nil, nil).Generate(context.Background(), Options{Kind: SessionRecap}, "{}")
	if err != nil || result.Text != "Alice died after 18 hours. Bob took three hits." {
		t.Fatalf("multiline prose = %#v, %v", result, err)
	}
}

func TestReportPersonasShareNamingAndEvidenceRules(t *testing.T) {
	for kind, voice := range map[Kind]string{
		SessionRecap: "Riley Knox",
		Journal:      "Jo Mercer",
		Newspaper:    "Mabel Reed",
		Weekly:       "Cal Finch",
	} {
		prompt := instructionFor(Options{Kind: kind, Persona: "Use a dry tone."})
		if !strings.HasPrefix(prompt, "You are "+voice) ||
			!strings.Contains(prompt, "Refer to people by the supplied player names only") ||
			!strings.Contains(prompt, "Use only the recorded evidence.") ||
			!strings.Contains(prompt, "Use a dry tone.") {
			t.Errorf("%s prompt lost its persona or shared rules", kind)
		}
	}
}

func TestReportSeparatesIndependentTotalsWithoutAcceptingUnobservedSequence(t *testing.T) {
	facts := `{"skill_gains":[{"player":"Sam"}]}`
	model := &reportModel{text: "Sam recorded 12 kills, while Jo logged 9."}
	service := New(nil, model, nil, nil)
	result, _, err := service.Generate(t.Context(), Options{Kind: SessionRecap}, facts)
	if err != nil || result.Text != "Sam recorded 12 kills. Jo logged 9." {
		t.Fatalf("independent totals = %q, %v", result.Text, err)
	}
	model.text = "No one died. The clock showed 22:47."
	if _, _, err := service.Generate(t.Context(), Options{Kind: Newspaper}, "{}"); !errors.Is(err, ErrUnusableProse) {
		t.Fatalf("expected rejection for exact time and unobserved outcomes, got %v", err)
	}
	model.text = "Sam took two zombie hits while riding as a passenger."
	if _, _, err := service.Generate(t.Context(), Options{Kind: SessionRecap}, facts); !errors.Is(err, ErrUnusableProse) {
		t.Fatalf("expected rejection for an unsupported sequence, got %v", err)
	}
}

func TestReportProseUsesAccountNamesAndPreservesSavedDetails(t *testing.T) {
	facts := Facts{
		Events:         []Event{{Player: "GroveFox", Character: "Marta Finch"}},
		KillHighlights: []KillHighlight{{Player: "GroveFox", Character: "Marta Finch", Kills: 4}},
		Encounters:     []Encounter{{Player: "GroveFox (Marta Finch)"}, {Player: "GroveFox (Marta Finch)"}},
		prosePlayers:   map[int]string{0: "GroveFox"},
	}
	saved, err := facts.savedJSON()
	if err != nil {
		t.Fatal(err)
	}
	var snapshot reportEvidence
	if err := json.Unmarshal([]byte(saved), &snapshot); err != nil {
		t.Fatal(err)
	}
	snapshot.Facts.usePlayerNames(snapshot.ProsePlayers)
	preview, err := facts.ProseFacts()
	if err != nil {
		t.Fatal(err)
	}
	for _, prose := range []Facts{snapshot.Facts, preview} {
		if prose.Events[0].Character != "" || prose.KillHighlights[0].Character != "" ||
			prose.Encounters[0].Player != "GroveFox" || prose.Encounters[1].Player != "GroveFox (Marta Finch)" {
			t.Fatalf("incorrect prose naming: %+v", prose)
		}
	}
	if facts.Events[0].Character != "Marta Finch" || facts.Encounters[0].Player != "GroveFox (Marta Finch)" {
		t.Fatal("original display details were modified")
	}
}

func TestReportLengthAllowsLongerProseWithinDiscordBudget(t *testing.T) {
	service := New(nil, &reportModel{text: strings.Repeat("recorded ", 210)}, nil, nil)
	if _, _, err := service.Generate(t.Context(), Options{Kind: SessionRecap}, "{}"); err != nil {
		t.Fatalf("rejected 210 words: %v", err)
	}
	model := &reportModel{text: strings.Repeat("recorded ", 251)}
	service = New(nil, model, nil, nil)
	if _, _, err := service.Generate(t.Context(), Options{Kind: SessionRecap}, "{}"); !errors.Is(err, ErrUnusableProse) {
		t.Fatalf("expected length error for 251 words, got %v", err)
	}
	if len(model.requests) != 2 || !strings.Contains(model.requests[1].User, "recorded_highlights") ||
		!strings.HasPrefix(model.requests[1].System, "You are Riley Knox") ||
		len(model.requests[1].System) >= len(model.requests[0].System) {
		t.Fatalf("invalid preview should retry once with condensed facts and a shorter prompt")
	}
}

func TestReportRetriesSnapshotAndDeliversToOneRoute(t *testing.T) {
	ctx := context.Background()
	db, err := repository.Open(filepath.Join(t.TempDir(), "reports.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := repository.Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 16, 18, 30, 0, 0, time.UTC)
	at := now.Add(-time.Hour).UnixMilli()
	exec("INSERT INTO worlds(id,name) VALUES ('past','Past')")
	exec(`INSERT INTO events(world_id,ts,kind,actor,payload,source,source_ref) VALUES
		('default',?,'player.zombie_attack','Alice','{}','logs','a'),
		('past',?,'player.died','Past only','{}','logs','b')`, at, at)
	model := &reportModel{fail: true}
	service := New(db, model, nil, nil)
	options := Options{Kind: SessionRecap, Interval: time.Hour, Lookback: 24 * time.Hour, Persona: "First voice"}
	outbox := notify.NewOutbox(db, nil)
	publish := Delivery(outbox, "https://pz.example")
	if err := service.Run(ctx, options, now, publish); err == nil {
		t.Fatal("expected model failure")
	}
	exec("UPDATE events SET actor='Changed later' WHERE world_id='default'")
	model.fail = false
	options.Persona = "New voice"
	if err := service.Run(ctx, options, now, func(ctx context.Context, tx *sql.Tx, record Record) error {
		if err := publish(ctx, tx, record); err != nil {
			return err
		}
		return errors.New("simulated commit failure")
	}); err == nil {
		t.Fatal("expected publication error")
	}
	if n, err := outbox.PendingCount(ctx); err != nil || n != 0 {
		t.Fatalf("rolled-back enqueue left %d notifications: %v", n, err)
	}
	for range 2 {
		if err := service.Run(ctx, options, now, publish); err != nil {
			t.Fatal(err)
		}
	}
	if len(model.requests) != 3 || model.requests[1].User != model.requests[2].User ||
		!strings.HasPrefix(model.requests[2].System, model.requests[0].System) ||
		!strings.Contains(model.requests[2].System, "three to six standalone sentences") ||
		strings.Contains(model.requests[0].User, "Past only") || !strings.Contains(model.requests[0].User, "Alice") ||
		!strings.Contains(model.requests[2].User, "recorded_highlights") || strings.Contains(model.requests[2].User, "Changed later") {
		t.Fatalf("retry did not use the captured evidence and instructions: %#v", model.requests)
	}
	records, err := service.Recent(ctx, "default")
	if err != nil || len(records) != 1 || records[0].Model != "fixture" {
		t.Fatalf("unexpected saved report: %#v %v", records, err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, []byte(records[0].Facts)); err != nil || compact.String() != model.requests[0].User {
		t.Fatalf("provider did not receive the captured facts as compact JSON: %v", err)
	}
	if other, err := service.Recent(ctx, "past"); err != nil || len(other) != 0 {
		t.Fatalf("cross-world history: %#v %v", other, err)
	}
	if n, err := outbox.PendingCount(ctx); err != nil || n != 1 {
		t.Fatalf("expected one queued report, got %d: %v", n, err)
	}
	var dedicated, defaults atomic.Int32
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/report" {
			defaults.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var payload struct {
			Content         string
			AllowedMentions struct{ Parse []string } `json:"allowed_mentions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil ||
			payload.Content != "" || payload.AllowedMentions.Parse == nil || len(payload.AllowedMentions.Parse) != 0 {
			t.Errorf("unexpected mentions: %#v (%v)", payload, err)
		}
		if dedicated.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer hook.Close()
	sink := discord.WithRoutes(discord.New(discord.Config{WebhookURL: hook.URL + "/default"}), map[string]*discord.Sink{
		SessionRecap.NotificationKind(): discord.New(discord.Config{WebhookURL: hook.URL + "/report"}),
	})
	dispatcher := notify.NewDispatcher(outbox, slog.Default(), sink)
	for range 2 {
		if err := dispatcher.Drain(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := outbox.PendingCount(ctx); err != nil || n != 0 || dedicated.Load() != 2 || defaults.Load() != 0 {
		t.Fatalf("unexpected delivery: pending=%d dedicated=%d default=%d err=%v", n, dedicated.Load(), defaults.Load(), err)
	}
}

func TestReportIncludesOnlyFreshTelemetryInsideItsWindow(t *testing.T) {
	root := t.TempDir()
	db, err := repository.Open(filepath.Join(root, "report.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := repository.Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "default.json"), []byte(
		`{"version":1,"world":"default","observed_at":"2026-12-16T18:00:00Z","game_time":"12:30"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	source, err := telemetry.Open(root, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	service := New(db, &reportModel{}, source, nil)
	at := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		start, end time.Time
		included   bool
	}{
		{at, at.Add(time.Minute), true},
		{at.Add(time.Second), at.Add(time.Minute), false},
		{at.Add(-time.Minute), at, false},
		{at, at.Add(6 * time.Minute), false},
	} {
		facts, err := service.Collect(context.Background(), SessionRecap, "default", tc.start, tc.end)
		if err != nil || (facts.Telemetry != nil) != tc.included {
			t.Errorf("%s to %s: unexpected telemetry %#v (%v)", tc.start, tc.end, facts.Telemetry, err)
		}
	}
}
