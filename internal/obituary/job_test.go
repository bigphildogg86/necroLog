package obituary

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dmetrikx/necrolog/internal/ingest"
	"github.com/Dmetrikx/necrolog/internal/llm"
	"github.com/Dmetrikx/necrolog/internal/notify"
	"github.com/Dmetrikx/necrolog/internal/repository"
	sqlitedb "github.com/Dmetrikx/necrolog/internal/repository/sqlite"
)

// fakeProvider stands in for a model. No test in this package makes a real
// API call, the same rule the notification tests follow with a fake Sink.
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

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := repository.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := repository.Migrate(db, nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// seedDeath inserts a player and a death that has already settled, i.e. is
// older than the merge window and therefore eligible for the job.
func seedDeath(t *testing.T, db *sql.DB, playerID, name string, ago time.Duration) int64 {
	t.Helper()
	at := time.Now().Add(-ago).UnixMilli()
	if _, err := db.Exec(
		`INSERT OR IGNORE INTO players (id, display_name, first_seen_at, last_seen_at, death_count)
		 VALUES (?, ?, ?, ?, 1)`, playerID, name, at, at); err != nil {
		t.Fatalf("insert player: %v", err)
	}
	res, err := db.Exec(
		`INSERT INTO deaths (player_id, died_at, is_pvp, hours_alive) VALUES (?, ?, 0, 12.0)`,
		playerID, at)
	if err != nil {
		t.Fatalf("insert death: %v", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("last insert id: %v", err)
	}
	return id
}

func newJob(t *testing.T, db *sql.DB, p llm.Provider, opts Options) *Job {
	t.Helper()
	return NewJob(db, notify.NewOutbox(db, nil), NewGenerator(p),
		opts, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func count(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

func TestRunWritesObituaryAndNotificationTogether(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	deathID := seedDeath(t, db, "bob", "Bob", time.Hour)

	provider := &fakeProvider{text: "Bob went quietly, which was unlike him."}
	if err := newJob(t, db, provider, Options{}).Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	row, err := sqlitedb.New(db).GetObituary(ctx, deathID)
	if err != nil {
		t.Fatalf("get obituary: %v", err)
	}
	if row.Status != statusGenerated {
		t.Errorf("status = %q, want %q", row.Status, statusGenerated)
	}
	if row.Body != provider.text {
		t.Errorf("body = %q", row.Body)
	}
	// The model that actually ran is recorded, not the one requested: when a
	// run reads oddly months later, that is the first question.
	if row.Provider != "fake" || row.Model != "fake-model-1" {
		t.Errorf("provider/model = %q/%q", row.Provider, row.Model)
	}

	if got := count(t, db, `SELECT COUNT(*) FROM notifications WHERE kind = ?`,
		notify.KindPlayerObituary); got != 1 {
		t.Errorf("%d obituary notifications, want 1", got)
	}
	// One announcement per death, not two.
	if got := count(t, db, `SELECT COUNT(*) FROM notifications WHERE kind = ?`,
		notify.KindPlayerDeath); got != 0 {
		t.Errorf("%d plain death notifications, want 0", got)
	}
}

func TestRunIsIdempotent(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	seedDeath(t, db, "bob", "Bob", time.Hour)

	provider := &fakeProvider{text: "Once."}
	job := newJob(t, db, provider, Options{})

	for i := 0; i < 3; i++ {
		if err := job.Run(ctx); err != nil {
			t.Fatalf("Run %d: %v", i, err)
		}
	}

	// A generated death leaves the queue: re-running must not re-bill the
	// model, and must not re-announce.
	if provider.calls != 1 {
		t.Errorf("provider called %d times, want 1", provider.calls)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM notifications`); got != 1 {
		t.Errorf("%d notifications after 3 runs, want 1", got)
	}
}

func TestFreshArchiveDeathNeverEnqueuesAnAnnouncement(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	root := t.TempDir()
	startup := filepath.Join(root, "FirstLive", "2026-12-16T01-37-48")
	if err := os.MkdirAll(startup, 0700); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-time.Minute)
	line := "[" + at.Format("02-01-06 15:04:05.000") + "] user Bob died at (10,20,0) (non pvp).\n"
	if err := os.WriteFile(filepath.Join(startup, "2026-12-16_01-37_user.txt"), []byte(line), 0600); err != nil {
		t.Fatal(err)
	}
	outbox := notify.NewOutbox(db, nil)
	if err := ingest.NewArchiveImporter(root, time.UTC, ingest.NewStore(db, outbox)).Run(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM deaths WHERE world_id = 'FirstLive'"); n != 1 {
		t.Fatalf("archive deaths = %d, want 1", n)
	}
	// The previous binary ignores deaths.historical and relies on this row.
	if n := count(t, db, "SELECT COUNT(*) FROM obituaries WHERE world_id = 'FirstLive' AND status = 'skipped'"); n != 1 {
		t.Fatalf("archive death is missing its durable obituary skip: %d", n)
	}
	model := &fakeProvider{text: "This would be announced for a live death."}
	if err := newJob(t, db, model, Options{}).Run(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM notifications"); n != 0 || model.calls != 0 {
		t.Fatalf("archive death caused %d outbox rows and %d model calls", n, model.calls)
	}
}

func TestRunProcessesDeathAfterWorldSwitch(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	deathID := seedDeath(t, db, "bob", "Bob", time.Hour)
	if err := repository.ConfigureWorld(ctx, db, "rosewood", "Rosewood"); err != nil {
		t.Fatal(err)
	}
	if err := repository.ConfigureWorld(ctx, db, "muldraugh", "Muldraugh"); err != nil {
		t.Fatal(err)
	}

	if err := newJob(t, db, &fakeProvider{text: "unused"}, Options{}).Run(ctx); err != nil {
		t.Fatal(err)
	}
	var status, notificationWorld string
	if err := db.QueryRow(`SELECT status FROM obituaries WHERE world_id = 'rosewood' AND death_id = ?`, deathID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != statusGenerated {
		t.Fatalf("obituary status = %q, want %q", status, statusGenerated)
	}
	if err := db.QueryRow(`SELECT world_id FROM notifications WHERE kind = ?`, notify.KindPlayerObituary).Scan(&notificationWorld); err != nil {
		t.Fatal(err)
	}
	if notificationWorld != "rosewood" {
		t.Fatalf("notification world = %q, want rosewood", notificationWorld)
	}
}

func TestRunSkipsDeathsInsideTheMergeWindow(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	// The same death is logged twice by two files, seconds apart, and only
	// the merged row carries both the pvp flag and the hours survived.
	// Generating before the window closes writes from half a record.
	seedDeath(t, db, "bob", "Bob", ingest.DeathMergeWindow/2)

	provider := &fakeProvider{text: "too soon"}
	if err := newJob(t, db, provider, Options{}).Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if provider.calls != 0 {
		t.Errorf("provider called %d times for an unsettled death, want 0", provider.calls)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM notifications`); got != 0 {
		t.Errorf("%d notifications, want 0", got)
	}
}

func TestRunNeverPicksUpSkippedDeaths(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	deathID := seedDeath(t, db, "bob", "Bob", time.Hour)

	// This is what migration 0002 does to every death that predates the
	// feature. Without it, the first run after deploying replays years of
	// obituaries into Discord at full API cost.
	if _, err := db.Exec(
		`INSERT INTO obituaries (death_id, status, created_at) VALUES (?, 'skipped', ?)`,
		deathID, time.Now().UnixMilli()); err != nil {
		t.Fatalf("mark skipped: %v", err)
	}

	provider := &fakeProvider{text: "should not happen"}
	if err := newJob(t, db, provider, Options{}).Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if provider.calls != 0 {
		t.Errorf("provider called %d times for a skipped death, want 0", provider.calls)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM notifications`); got != 0 {
		t.Errorf("%d notifications, want 0", got)
	}
}

func TestRunFallsBackToPlainEmbedWhenGenerationIsDisabled(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	seedDeath(t, db, "bob", "Bob", time.Hour)

	// No provider: the state of every operator who has not set an API key.
	// Deaths must be announced exactly as they were before obituaries
	// existed, not go unannounced.
	if err := newJob(t, db, nil, Options{}).Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got := count(t, db, `SELECT COUNT(*) FROM notifications WHERE kind = ?`,
		notify.KindPlayerDeath); got != 1 {
		t.Errorf("%d plain death notifications, want 1", got)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM notifications WHERE kind = ?`,
		notify.KindPlayerObituary); got != 0 {
		t.Errorf("%d obituary notifications, want 0", got)
	}
}

func TestRunFallsBackWhenNoPersonaIsConfigured(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	seedDeath(t, db, "bob", "Bob", time.Hour)
	if _, err := db.Exec(`DELETE FROM personas`); err != nil {
		t.Fatalf("clear personas: %v", err)
	}

	provider := &fakeProvider{text: "nobody to speak"}
	if err := newJob(t, db, provider, Options{}).Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if provider.calls != 0 {
		t.Errorf("provider called %d times with no persona, want 0", provider.calls)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM notifications WHERE kind = ?`,
		notify.KindPlayerDeath); got != 1 {
		t.Errorf("%d plain death notifications, want 1", got)
	}
}

func TestRunRetriesRetryableFailuresThenFallsBack(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	deathID := seedDeath(t, db, "bob", "Bob", time.Hour)

	// A rate limit clears on its own, so it must not burn the death's
	// attempts in one tick.
	provider := &fakeProvider{err: notify.Retryable(errors.New("rate limited"), 0)}
	job := newJob(t, db, provider, Options{MaxAttempts: 3})
	q := sqlitedb.New(db)

	for i := 1; i <= 2; i++ {
		if err := job.Run(ctx); err != nil {
			t.Fatalf("Run %d: %v", i, err)
		}
		row, err := q.GetObituary(ctx, deathID)
		if err != nil {
			t.Fatalf("get obituary: %v", err)
		}
		if row.Status != statusPending {
			t.Fatalf("after %d attempts status = %q, want %q", i, row.Status, statusPending)
		}
		if row.Attempts != int64(i) {
			t.Errorf("attempts = %d, want %d", row.Attempts, i)
		}
		if got := count(t, db, `SELECT COUNT(*) FROM notifications`); got != 0 {
			t.Fatalf("%d notifications while still retrying, want 0", got)
		}
	}

	// Third attempt hits the cap: give up and announce plainly, so the death
	// is never silently lost.
	if err := job.Run(ctx); err != nil {
		t.Fatalf("Run 3: %v", err)
	}
	row, err := q.GetObituary(ctx, deathID)
	if err != nil {
		t.Fatalf("get obituary: %v", err)
	}
	if row.Status != statusFailed {
		t.Errorf("status = %q, want %q", row.Status, statusFailed)
	}
	if row.LastError == "" {
		t.Error("last_error should record why it gave up")
	}
	if got := count(t, db, `SELECT COUNT(*) FROM notifications WHERE kind = ?`,
		notify.KindPlayerDeath); got != 1 {
		t.Errorf("%d plain death notifications, want exactly 1", got)
	}

	// And it stops costing money.
	callsBefore := provider.calls
	if err := job.Run(ctx); err != nil {
		t.Fatalf("Run 4: %v", err)
	}
	if provider.calls != callsBefore {
		t.Errorf("a failed death was retried: calls %d -> %d", callsBefore, provider.calls)
	}
}

func TestRunTreatsRefusalAsPermanent(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	deathID := seedDeath(t, db, "bob", "Bob", time.Hour)

	// The same prompt earns the same refusal. Retrying spends the death's
	// attempts on a foregone conclusion, so skip straight to the fallback.
	provider := &fakeProvider{err: llm.ErrRefused}
	if err := newJob(t, db, provider, Options{MaxAttempts: 3}).Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	row, err := sqlitedb.New(db).GetObituary(ctx, deathID)
	if err != nil {
		t.Fatalf("get obituary: %v", err)
	}
	if row.Status != statusFailed {
		t.Errorf("status = %q, want %q after one refusal", row.Status, statusFailed)
	}
	if provider.calls != 1 {
		t.Errorf("provider called %d times, want 1", provider.calls)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM notifications WHERE kind = ?`,
		notify.KindPlayerDeath); got != 1 {
		t.Errorf("%d plain death notifications, want 1", got)
	}
}

// The generalisation of migration 0002's backfill guard. That guard seeds
// existing deaths as skipped at migration time, which does nothing on a database
// that starts empty -- and then the first log sync re-ingests months of history
// that all looks like fresh work. This is the regression that costs real money
// and posts real messages, so it is asserted on both sides.
func TestRunRetiresDeathsOlderThanMaxDeathAge(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	oldID := seedDeath(t, db, "old", "Old", 72*time.Hour)

	provider := &fakeProvider{text: "should not happen"}
	if err := newJob(t, db, provider, Options{MaxDeathAge: 24 * time.Hour}).Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if provider.calls != 0 {
		t.Errorf("provider called %d times for a stale death, want 0", provider.calls)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM notifications`); got != 0 {
		t.Errorf("%d notifications, want 0", got)
	}

	// Retired with a reason rather than silently dropped from the queue: an
	// unannounced death should be explicable from the admin page.
	row, err := sqlitedb.New(db).GetObituary(ctx, oldID)
	if err != nil {
		t.Fatalf("get obituary: %v", err)
	}
	if row.Status != "skipped" {
		t.Errorf("status = %q, want skipped", row.Status)
	}
	if row.LastError == "" {
		t.Error("skipped death should record why it was never announced")
	}
}

func TestRunStillAnnouncesDeathsInsideMaxDeathAge(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	seedDeath(t, db, "old", "Old", 72*time.Hour)
	freshID := seedDeath(t, db, "fresh", "Fresh", time.Hour)

	provider := &fakeProvider{text: "Fresh did not last."}
	if err := newJob(t, db, provider, Options{MaxDeathAge: 24 * time.Hour}).Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if provider.calls != 1 {
		t.Errorf("provider called %d times, want 1 (only the recent death)", provider.calls)
	}
	row, err := sqlitedb.New(db).GetObituary(ctx, freshID)
	if err != nil {
		t.Fatalf("get obituary: %v", err)
	}
	if row.Status != statusGenerated {
		t.Errorf("status = %q, want %q", row.Status, statusGenerated)
	}
}

// A generated death that has aged past the window was already announced. Its
// row records that, and retiring it would erase the fact.
func TestRunDoesNotRetireAlreadyAnnouncedDeaths(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	deathID := seedDeath(t, db, "bob", "Bob", time.Hour)

	provider := &fakeProvider{text: "Bob, briefly."}
	if err := newJob(t, db, provider, Options{MaxDeathAge: 24 * time.Hour}).Run(ctx); err != nil {
		t.Fatalf("Run wide: %v", err)
	}
	// Now the same death sits outside a narrower window, as it eventually will
	// under any window at all.
	if err := newJob(t, db, provider, Options{MaxDeathAge: 30 * time.Minute}).Run(ctx); err != nil {
		t.Fatalf("Run narrow: %v", err)
	}

	row, err := sqlitedb.New(db).GetObituary(ctx, deathID)
	if err != nil {
		t.Fatalf("get obituary: %v", err)
	}
	if row.Status != statusGenerated {
		t.Errorf("status = %q, want %q — an announced death must not be retired",
			row.Status, statusGenerated)
	}
}

func TestRunHonoursMaxPerRun(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		seedDeath(t, db, name, name, time.Hour)
	}

	// The cost ceiling: a backlog drains at this rate rather than all at once.
	provider := &fakeProvider{text: "gone"}
	if err := newJob(t, db, provider, Options{MaxPerRun: 2}).Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if provider.calls != 2 {
		t.Errorf("provider called %d times, want 2", provider.calls)
	}
}

func TestRunContinuesAfterOneDeathFails(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	seedDeath(t, db, "a", "A", time.Hour)
	seedDeath(t, db, "b", "B", time.Hour)

	// An unwritable obituary for one player must not hold up everyone else's
	// announcement.
	provider := &fakeProvider{err: llm.ErrRefused}
	if err := newJob(t, db, provider, Options{MaxAttempts: 1}).Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if provider.calls != 2 {
		t.Errorf("provider called %d times, want 2 (both deaths attempted)", provider.calls)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM notifications WHERE kind = ?`,
		notify.KindPlayerDeath); got != 2 {
		t.Errorf("%d fallback notifications, want 2", got)
	}
}

func TestRunUsesTheActivePersonaIdentity(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	seedDeath(t, db, "bob", "Bob", time.Hour)

	now := time.Now().UnixMilli()
	if _, err := db.Exec(`UPDATE personas SET active = 0`); err != nil {
		t.Fatalf("clear active: %v", err)
	}
	if _, err := db.Exec(
		`INSERT INTO personas (name, username, avatar_url, system_prompt, active, created_at, updated_at)
		 VALUES ('Undertaker', 'The Undertaker', 'https://example.invalid/a.png', 'be grim', 1, ?, ?)`,
		now, now); err != nil {
		t.Fatalf("insert persona: %v", err)
	}

	provider := &fakeProvider{text: "TITLE: Bob is worm food\n\nGone."}
	if err := newJob(t, db, provider, Options{}).Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// The persona identity has to reach the payload, because that is what the
	// Discord sink reads to override the webhook's name and avatar per
	// message -- the whole reason this uses a webhook rather than a bot.
	var payload string
	if err := db.QueryRow(
		`SELECT payload FROM notifications WHERE kind = ?`, notify.KindPlayerObituary,
	).Scan(&payload); err != nil {
		t.Fatalf("read payload: %v", err)
	}
	for _, want := range []string{
		`"username":"The Undertaker"`,
		`"avatar_url":"https://example.invalid/a.png"`,
		// The model's headline, not one of the two strings every death used to
		// share.
		`"title":"Bob is worm food"`,
	} {
		if !strings.Contains(payload, want) {
			t.Errorf("payload missing %s:\n%s", want, payload)
		}
	}

	// And it is stored beside the prose, so the dashboard can show what the
	// channel actually got.
	var title, body string
	if err := db.QueryRow(`SELECT title, body FROM obituaries`).Scan(&title, &body); err != nil {
		t.Fatalf("read obituary: %v", err)
	}
	if title != "Bob is worm food" || body != "Gone." {
		t.Errorf("stored title/body = %q/%q", title, body)
	}
}

func TestFallbackAnnouncesWithAPoolHeadline(t *testing.T) {
	// The fallback is what an operator with no API key sees on every death. It
	// should not read as the same string over and over just because no model
	// was involved.
	ctx := context.Background()
	db := testDB(t)
	seedDeath(t, db, "bob", "Bob", time.Hour)

	if err := newJob(t, db, nil, Options{}).Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	var payload string
	if err := db.QueryRow(
		`SELECT payload FROM notifications WHERE kind = ?`, notify.KindPlayerDeath,
	).Scan(&payload); err != nil {
		t.Fatalf("read payload: %v", err)
	}

	var got struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal([]byte(payload), &got); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if !inPool(deathTitlePool, got.Title, "Bob") {
		t.Errorf("title = %q, want an entry from the fallback pool", got.Title)
	}
}
