package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/Dmetrikx/necrolog/internal/learning"
	"github.com/Dmetrikx/necrolog/internal/report"
	"github.com/Dmetrikx/necrolog/internal/repository"
	"github.com/Dmetrikx/necrolog/internal/survivor"
	"github.com/Dmetrikx/necrolog/internal/telemetry"
)

type recapPreview struct {
	SkillGains       []report.SkillGain       `json:"skill_gains,omitempty"`
	Encounters       []report.Encounter       `json:"combat_encounters,omitempty"`
	EncounterPartial bool                     `json:"combat_encounter_coverage_partial,omitempty"`
	SurvivorActivity []survivor.Observation   `json:"survivor_activity,omitempty"`
	Injuries         []survivor.Injury        `json:"private_injury_observations,omitempty"`
	ZombieKills      int64                    `json:"zombie_kills_observed_in_window,omitempty"`
	KillHighlights   []report.KillHighlight   `json:"zombie_kills_by_character,omitempty"`
	Weather          *telemetry.Sample        `json:"world_telemetry,omitempty"`
	Learning         []learning.Activity      `json:"learning_highlights,omitempty"`
	Facts            string                   `json:"facts_json"`
	Status           string                   `json:"status"`
	Text             string                   `json:"recap,omitempty"`
	Model            string                   `json:"model,omitempty"`
	Movement         *report.MovementEvidence `json:"movement,omitempty"`
	Deaths           []report.Event           `json:"death_highlights,omitempty"`
	DeathCount       int                      `json:"recorded_deaths,omitempty"`
}

type recapWindow struct {
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	StartDate string    `json:"start_date"`
	Through   string    `json:"through_date"`
	TimeZone  string    `json:"time_zone"`
}

func (window recapWindow) bounds() (time.Time, time.Time, error) {
	if window.StartDate == "" && window.Through == "" && window.TimeZone == "" {
		start, end := window.Start.UTC().Truncate(time.Millisecond), window.End.UTC().Truncate(time.Millisecond)
		if start.IsZero() || end.IsZero() || !start.Before(end) || end.Sub(start) > report.MaxWindow {
			return time.Time{}, time.Time{}, errors.New("select a time range greater than zero and at most 31 days")
		}
		return start, end, nil
	}
	if !window.Start.IsZero() || !window.End.IsZero() {
		return time.Time{}, time.Time{}, errors.New("provide calendar dates or timestamps")
	}
	zone, err := time.LoadLocation(window.TimeZone)
	if err != nil || window.TimeZone == "" || window.TimeZone == "Local" {
		return time.Time{}, time.Time{}, errors.New("select a valid time zone")
	}
	if window.Through == "" {
		window.Through = window.StartDate
	}
	first, firstErr := time.Parse(time.DateOnly, window.StartDate)
	last, lastErr := time.Parse(time.DateOnly, window.Through)
	if firstErr != nil || lastErr != nil || last.Before(first) || !last.Before(first.AddDate(0, 0, 31)) {
		return time.Time{}, time.Time{}, errors.New("select up to 31 calendar days in order")
	}
	next := last.AddDate(0, 0, 1)
	start, end := calendarStart(first, zone), calendarStart(next, zone)
	if !start.Before(end) {
		return time.Time{}, time.Time{}, errors.New("the selected date has no hours in that time zone")
	}
	return start.UTC(), end.UTC(), nil
}

func calendarStart(date time.Time, zone *time.Location) time.Time {
	midnight := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, zone)
	begin, end := midnight.ZoneBounds()
	// Some time zones jump forward at midnight. If Go resolves the gap
	// backwards, use the transition instant instead.
	if midnight.Format(time.DateOnly) < date.Format(time.DateOnly) && !end.IsZero() {
		return end
	}
	// If midnight occurs twice, include both occurrences in the day.
	if !begin.IsZero() {
		_, priorOffset := begin.Add(-time.Second).Zone()
		earlier := date.Add(-time.Duration(priorOffset) * time.Second).In(zone)
		if earlier.Before(midnight) && earlier.Format(time.DateTime) == date.Format(time.DateTime) {
			return earlier
		}
	}
	return midnight
}

type RecapHandler struct {
	dashboard *DashboardHandler
	reports   *report.Service
	options   []report.Options
	logger    *slog.Logger
}

func NewRecapHandler(dashboard *DashboardHandler, reports *report.Service, options []report.Options, logger *slog.Logger) *RecapHandler {
	return &RecapHandler{dashboard: dashboard, reports: reports, options: options, logger: logger}
}

func (h *RecapHandler) Preview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	world, ok := h.dashboard.requestedWorld(w, r)
	if !ok {
		return
	}
	kind := report.Kind(r.URL.Query().Get("kind"))
	if kind == "" {
		kind = report.SessionRecap
	}
	if kind.Title() == "" {
		writeError(w, http.StatusBadRequest, "unknown report type")
		return
	}
	var window recapWindow
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&window); err != nil {
		writeError(w, http.StatusBadRequest, "provide calendar dates or RFC 3339 timestamps")
		return
	}
	start, end, err := window.bounds()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if kind == report.DailyObituaries {
		digest, err := h.reports.ObituaryDigest(r.Context(), world, start, end, true)
		if err != nil {
			h.logger.Error("load obituary digest", "err", err)
			writeError(w, http.StatusInternalServerError, "could not load the obituary digest")
			return
		}
		facts, err := json.MarshalIndent(digest, "", "  ")
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not encode obituary records")
			return
		}
		preview := recapPreview{Facts: string(facts), Status: "empty"}
		if digest.Deaths > 0 {
			preview.Status, preview.Text = "ready", digest.Text()
		}
		writeJSON(w, http.StatusOK, preview)
		return
	}

	evidence, err := h.reports.Collect(r.Context(), kind, world, start, end)
	if err != nil {
		h.logger.Error("load recap facts", "err", err)
		writeError(w, http.StatusInternalServerError, "could not load recap facts")
		return
	}
	prose, err := evidence.ProseFacts()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not select recap facts")
		return
	}
	facts, err := prose.JSON()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not encode recap facts")
		return
	}

	preview := recapPreview{Facts: facts, Status: "empty", Movement: evidence.Movement, Learning: evidence.Learning, Weather: evidence.Telemetry, ZombieKills: evidence.ZombieKills, KillHighlights: evidence.KillHighlights,
		SkillGains: evidence.SkillGains, Encounters: evidence.Encounters, EncounterPartial: evidence.EncounterCoveragePartial,
		SurvivorActivity: evidence.SurvivorActivity}
	if signedInAdmin(r) {
		preview.Injuries, err = survivor.Injuries(r.Context(), h.dashboard.db, world, "", start.UnixMilli(), end.UnixMilli())
		if err != nil {
			h.logger.Error("load private injury observations", "err", err)
			writeError(w, http.StatusInternalServerError, "could not load private injury observations")
			return
		}
		for i := range preview.Injuries {
			entry := &preview.Injuries[i]
			at := entry.At.UnixMilli()
			name, err := repository.CharacterNameForDisplay(r.Context(), h.dashboard.db, world, entry.Player, at, at)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "could not load injury observation names")
				return
			}
			entry.Player = repository.SurvivorName(entry.Player, name)
		}
	}
	if kind == report.SessionRecap {
		preview.DeathCount = evidence.Deaths
		for _, event := range evidence.Events {
			if event.Kind == "player.died" {
				preview.Deaths = append(preview.Deaths, event)
			}
		}
	}
	if !evidence.HasActivity() {
		writeJSON(w, http.StatusOK, preview)
		return
	}
	opts := report.Options{Kind: kind}
	for _, candidate := range h.options {
		if candidate.Kind == kind {
			opts = candidate
			break
		}
	}
	result, input, err := h.reports.Generate(r.Context(), opts, preview.Facts)
	if input != "" {
		preview.Facts = input
	}
	if err != nil {
		reason := "provider error"
		if errors.Is(err, report.ErrUnusableProse) {
			reason = "invalid output"
		}
		h.logger.Warn("recap generation unavailable", "world", world, "reason", reason)
		preview.Status = "unavailable"
		preview.Text = prose.EditorialFallback(kind)
	} else {
		preview.Status, preview.Text, preview.Model = "ready", result.Text, result.Model
	}
	writeJSON(w, http.StatusOK, preview)
}

func (h *RecapHandler) Recent(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	world, ok := h.dashboard.requestedWorld(w, r)
	if !ok {
		return
	}
	records, err := h.reports.Recent(r.Context(), world)
	if err != nil {
		h.logger.Error("load saved reports", "err", err)
		writeError(w, http.StatusInternalServerError, "could not load reports")
		return
	}
	type savedReport struct {
		report.Record
		Encounters []report.Encounter `json:"combat_encounters,omitempty"`
		Partial    bool               `json:"combat_encounter_coverage_partial,omitempty"`
	}
	results := make([]savedReport, 0, len(records))
	guest := guestRequest(r)
	for _, record := range records {
		result := savedReport{Record: record}
		if record.Kind == report.SessionRecap {
			var evidence struct {
				Encounters []report.Encounter `json:"combat_encounters"`
				Partial    bool               `json:"combat_encounter_coverage_partial"`
			}
			if json.Unmarshal([]byte(record.Facts), &evidence) == nil {
				result.Encounters = evidence.Encounters[:min(3, len(evidence.Encounters))]
				result.Partial = evidence.Partial
			}
		}
		if guest {
			result.Facts = ""
		}
		results = append(results, result)
	}
	writeJSON(w, http.StatusOK, results)
}
