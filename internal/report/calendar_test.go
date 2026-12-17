package report

import (
	"testing"
	"time"
)

func TestCalendarReportPeriods(t *testing.T) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	const day = 24 * time.Hour
	opts := Options{Interval: day, Lookback: day, CalendarZone: zone, CalendarDelay: 30 * time.Minute}
	now := time.Date(2026, 3, 9, 0, 29, 0, 0, zone)
	if _, _, due := reportPeriod(opts, now); due {
		t.Fatal("daily report became eligible before its delay")
	}
	start, end, due := reportPeriod(opts, now.Add(time.Minute))
	if !due || end.Sub(start) != 23*time.Hour || start.Hour() != 0 || end.Hour() != 0 {
		t.Fatalf("expected the short DST calendar day, got %v to %v (due %v)", start, end, due)
	}
	opts.FirstPeriodEnd = end.AddDate(0, 0, 1)
	if _, _, due := reportPeriod(opts, now.Add(time.Hour)); due {
		t.Fatal("a report older than the first enabled period became eligible")
	}
	opts.Interval, opts.Lookback, opts.FirstPeriodEnd = 7*day, 7*day, time.Time{}
	start, end, due = reportPeriod(opts, now.AddDate(0, 0, 2))
	if !due || start.Weekday() != time.Monday || end.Day() != 9 || end.Sub(start) != 7*day-time.Hour {
		t.Fatalf("expected the last complete local week, got %v to %v (due %v)", start, end, due)
	}
}
