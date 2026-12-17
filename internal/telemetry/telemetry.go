package telemetry

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"time"

	"github.com/Dmetrikx/necrolog/internal/repository"
)

const maxFileSize = 4096

type Sample struct {
	Version        int       `json:"version"`
	World          string    `json:"world"`
	ObservedAt     time.Time `json:"observed_at"`
	GameTime       string    `json:"game_time,omitempty"`
	GameDate       string    `json:"game_date,omitempty"`
	ApocalypseDays *int      `json:"days_since_apocalypse,omitempty"`
	Temperature    *float64  `json:"temperature_c,omitempty"`
	Rain           *float64  `json:"rain,omitempty"`
	Fog            *float64  `json:"fog,omitempty"`
	Snow           *float64  `json:"snow,omitempty"`
}

type Reading struct {
	Status string  `json:"status"`
	Sample *Sample `json:"sample,omitempty"`
}

type Source struct {
	root   *os.Root
	db     *sql.DB
	maxAge time.Duration
}

func Open(path string, maxAge time.Duration) (*Source, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	return &Source{root: root, maxAge: maxAge}, nil
}

func (s *Source) Close() error { return s.root.Close() }

func (s *Source) Read(world string, asOf time.Time) Reading {
	sample, status := s.read(world)
	if sample == nil {
		return Reading{Status: status}
	}
	if sample.ObservedAt.After(asOf) {
		return Reading{Status: "missing"}
	}
	if asOf.Sub(sample.ObservedAt) > s.maxAge {
		return Reading{Status: "stale", Sample: sample}
	}
	return Reading{Status: "ready", Sample: sample}
}

func (s *Source) read(world string) (*Sample, string) {
	if !repository.ValidWorldID(world) {
		return nil, "invalid"
	}
	name := world + ".json"
	stat, err := s.root.Stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "missing"
	}
	if err != nil || !stat.Mode().IsRegular() || stat.Size() > maxFileSize {
		return nil, "invalid"
	}
	file, err := s.root.Open(name)
	if err != nil {
		return nil, "invalid"
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, maxFileSize+1))
	if err != nil || len(body) > maxFileSize {
		return nil, "invalid"
	}
	var sample Sample
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&sample) != nil || decoder.Decode(new(any)) != io.EOF ||
		sample.Version != 1 || sample.World != world || sample.ObservedAt.IsZero() || !sample.valid() {
		return nil, "invalid"
	}
	sample.ObservedAt = sample.ObservedAt.UTC()
	return &sample, "ready"
}

func (s Sample) valid() bool {
	if s.GameTime != "" {
		clock, err := time.Parse("15:04", s.GameTime)
		if err != nil || clock.Format("15:04") != s.GameTime {
			return false
		}
	}
	if s.GameDate != "" {
		date, err := time.Parse(time.DateOnly, s.GameDate)
		if err != nil || date.Format(time.DateOnly) != s.GameDate || date.Year() < 1 {
			return false
		}
	}
	if s.ApocalypseDays != nil && (*s.ApocalypseDays < 0 || *s.ApocalypseDays > 1000000) {
		return false
	}
	for _, intensity := range []*float64{s.Rain, s.Fog, s.Snow} {
		if intensity != nil && (*intensity < 0 || *intensity > 1) {
			return false
		}
	}
	if s.Temperature != nil && (*s.Temperature < -100 || *s.Temperature > 100) {
		return false
	}
	return s.GameTime != "" || s.GameDate != "" || s.ApocalypseDays != nil || s.Temperature != nil || s.Rain != nil || s.Fog != nil || s.Snow != nil
}
