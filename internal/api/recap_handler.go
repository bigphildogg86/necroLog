package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/Dmetrikx/necrolog/internal/report"
)

type recapPreview struct {
	Facts  string `json:"facts_json"`
	Status string `json:"status"`
	Text   string `json:"recap,omitempty"`
	Model  string `json:"model,omitempty"`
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
	var window struct {
		Start time.Time `json:"start"`
		End   time.Time `json:"end"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&window); err != nil {
		writeError(w, http.StatusBadRequest, "start and end must be RFC 3339 timestamps")
		return
	}
	start, end := window.Start.UTC().Truncate(time.Millisecond), window.End.UTC().Truncate(time.Millisecond)
	if start.IsZero() || end.IsZero() || !start.Before(end) || end.Sub(start) > report.MaxWindow {
		writeError(w, http.StatusBadRequest, "select a time range greater than zero and at most 31 days")
		return
	}

	evidence, err := h.reports.Collect(r.Context(), world, start, end)
	if err != nil {
		h.logger.Error("load recap facts", "err", err)
		writeError(w, http.StatusInternalServerError, "could not load recap facts")
		return
	}
	facts, err := evidence.JSON()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not encode recap facts")
		return
	}

	preview := recapPreview{Facts: facts, Status: "empty"}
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
	result, err := h.reports.Generate(r.Context(), opts, preview.Facts)
	if err != nil {
		reason := "provider error"
		if errors.Is(err, report.ErrUnusableProse) {
			reason = "invalid output"
		}
		h.logger.Warn("recap generation unavailable", "world", world, "reason", reason)
		preview.Status = "unavailable"
		preview.Text = evidence.Summary()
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
	writeJSON(w, http.StatusOK, records)
}
