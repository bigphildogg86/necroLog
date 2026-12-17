package telemetry

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"
)

const KindWeather = "world.weather"

// ParseWeather converts the fixed collector fields into typed evidence.
func ParseWeather(values []string) (Sample, bool) {
	if len(values) != 5 && len(values) != 7 {
		return Sample{}, false
	}
	sample := Sample{Version: 1, GameTime: values[0]}
	fields := [4]**float64{&sample.Temperature, &sample.Rain, &sample.Fog, &sample.Snow}
	for i, field := range fields {
		if values[i+1] == "-" {
			continue
		}
		value, err := strconv.ParseFloat(values[i+1], 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			return Sample{}, false
		}
		*field = &value
	}
	if len(values) == 7 {
		sample.Version = 2
		if values[5] != "-" {
			sample.GameDate = values[5]
		}
		if values[6] != "-" {
			days, err := strconv.ParseUint(values[6], 10, 32)
			if err != nil || days > 1000000 {
				return Sample{}, false
			}
			n := int(days)
			sample.ApocalypseDays = &n
		}
	}
	return sample, sample.GameTime != "" && sample.valid()
}

// WithLog adds the existing world-scoped log store as a reading source.
func WithLog(source *Source, db *sql.DB, maxAge time.Duration) *Source {
	if source == nil {
		source = &Source{maxAge: maxAge}
	}
	source.db = db
	return source
}

func (s *Source) ReadContext(ctx context.Context, world string, asOf time.Time) Reading {
	sample, status := s.latest(ctx, world, time.UnixMilli(0), asOf, false)
	if sample != nil && asOf.Sub(sample.ObservedAt) > s.maxAge {
		status = "stale"
	}
	return Reading{Status: status, Sample: sample}
}

// ReadWindow returns the latest recorded reading inside the report window.
func (s *Source) ReadWindow(ctx context.Context, world string, start, end time.Time) *Sample {
	sample, _ := s.latest(ctx, world, start, end, true)
	return sample
}

func (s *Source) latest(ctx context.Context, world string, start, end time.Time, report bool) (*Sample, string) {
	var latest *Sample
	status := "missing"
	if s.root != nil {
		latest, status = s.read(world)
		if latest != nil && (latest.ObservedAt.Before(start) || latest.ObservedAt.After(end) ||
			(report && (!latest.ObservedAt.Before(end) || end.Sub(latest.ObservedAt) > s.maxAge))) {
			latest, status = nil, "missing"
		}
	}
	if s.db == nil {
		return latest, status
	}
	endMs := end.UnixMilli()
	if report {
		endMs--
	}
	var payload string
	var timestamp int64
	err := s.db.QueryRowContext(ctx, `
		SELECT ts, payload FROM events
		WHERE world_id=? AND kind=? AND source='logs' AND ts>=? AND ts<=?
		ORDER BY ts DESC, id DESC LIMIT 1`, world, KindWeather, start.UnixMilli(), endMs).Scan(&timestamp, &payload)
	if errors.Is(err, sql.ErrNoRows) {
		return latest, status
	}
	var fields map[string]string
	if err != nil || json.Unmarshal([]byte(payload), &fields) != nil {
		if latest != nil {
			return latest, status
		}
		return nil, "invalid"
	}
	sample, valid := ParseWeather(strings.Split(fields["weather"], "|"))
	if !valid {
		if latest != nil {
			return latest, status
		}
		return nil, "invalid"
	}
	sample.World, sample.ObservedAt = world, time.UnixMilli(timestamp).UTC()
	if latest != nil && latest.ObservedAt.After(sample.ObservedAt) {
		return latest, status
	}
	return &sample, "ready"
}
