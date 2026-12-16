package api

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/Dmetrikx/necrolog/internal/prometheus"
)

type MetricsHandler struct {
	dashboard *DashboardHandler
	client    *prometheus.Client
	logger    *slog.Logger
}

func NewMetricsHandler(dashboard *DashboardHandler, client *prometheus.Client, logger *slog.Logger) *MetricsHandler {
	return &MetricsHandler{dashboard: dashboard, client: client, logger: logger}
}

func (h *MetricsHandler) Live(w http.ResponseWriter, r *http.Request) {
	world, ok := h.dashboard.requestedWorld(w, r)
	if !ok {
		return
	}
	snapshot, err := h.client.Live(r.Context(), world, time.Now())
	h.respond(w, r, snapshot, err)
}

func (h *MetricsHandler) History(w http.ResponseWriter, r *http.Request) {
	world, ok := h.dashboard.requestedWorld(w, r)
	if !ok {
		return
	}
	snapshot, err := h.client.History(r.Context(), world, r.URL.Query().Get("range"), time.Now())
	h.respond(w, r, snapshot, err)
}

func (h *MetricsHandler) respond(w http.ResponseWriter, r *http.Request, snapshot prometheus.Snapshot, err error) {
	if errors.Is(err, prometheus.ErrHistoryRange) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		if r.Context().Err() == nil {
			h.logger.Warn("Prometheus query failed", "world", snapshot.WorldID, "err", err)
		}
		writeError(w, http.StatusBadGateway, "Prometheus metrics are temporarily unavailable.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, snapshot)
}
