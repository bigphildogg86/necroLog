package telemetry

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/Dmetrikx/necrolog/internal/repository"
)

func TestWeatherLogUsesWorldAndRecapWindow(t *testing.T) {
	db, err := repository.Open(filepath.Join(t.TempDir(), "weather.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := repository.Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO worlds(id,name,created_at) VALUES ('another','Another',1);
		INSERT INTO events(world_id, ts, kind, source, source_ref, payload) VALUES
		('default',1000,'world.weather','logs','early','{"weather":"09:00|-5|0|0.75|1"}'),
		('default',5000,'world.weather','logs','late','{"weather":"18:30|2|0.3|0|0"}'),
		('another',3100,'world.weather','logs','other','{"weather":"01:00|0|0|0|0"}')`)
	if err != nil {
		t.Fatal(err)
	}
	source := WithLog(nil, db, time.Second)
	ctx := context.Background()
	sample := source.ReadWindow(ctx, "default", time.UnixMilli(500), time.UnixMilli(5000))
	if sample == nil || sample.GameTime != "09:00" || *sample.Temperature != -5 || *sample.Rain != 0 || *sample.Snow != 1 {
		t.Fatalf("unexpected recap sample %+v", sample)
	}
	if reading := source.ReadContext(ctx, "default", time.UnixMilli(7000)); reading.Status != "stale" ||
		reading.Sample.GameTime != "18:30" {
		t.Fatalf("unexpected dashboard reading %+v", reading)
	}
	if sample := source.ReadWindow(ctx, "default", time.UnixMilli(2000), time.UnixMilli(5000)); sample != nil {
		t.Fatalf("borrowed sample from outside the world and window: %+v", sample)
	}
}

func TestParseWeatherRejectsInvalidValues(t *testing.T) {
	for _, values := range [][]string{
		{"24:00", "10", "0", "0", "0"},
		{"15:10", "NaN", "0", "0", "0"},
		{"15:10", "10", "1.1", "0", "0"},
	} {
		if _, ok := ParseWeather(values); ok {
			t.Fatalf("accepted %v", values)
		}
	}
}

func TestWorldCalendarLogCompatibility(t *testing.T) {
	old, ok := ParseWeather([]string{"08:30", "-", "-", "-", "-"})
	if !ok || old.Version != 1 || old.GameDate != "" || old.ApocalypseDays != nil {
		t.Fatalf("old sample: %+v, %v", old, ok)
	}
	current, ok := ParseWeather([]string{"08:30", "-", "-", "-", "-", "1993-07-09", "0"})
	if !ok || current.Version != 2 || current.GameDate != "1993-07-09" || current.ApocalypseDays == nil || *current.ApocalypseDays != 0 {
		t.Fatalf("calendar sample: %+v, %v", current, ok)
	}
	for _, invalid := range [][]string{
		{"08:30", "-", "-", "-", "-", "1993-02-30", "0"},
		{"08:30", "-", "-", "-", "-", "1993-07-09", "-1"},
	} {
		if _, ok := ParseWeather(invalid); ok {
			t.Fatalf("accepted invalid calendar %v", invalid)
		}
	}
}
