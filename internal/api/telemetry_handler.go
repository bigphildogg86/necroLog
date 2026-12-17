package api

import (
	"net/http"
	"time"

	"github.com/Dmetrikx/necrolog/internal/telemetry"
)

type TelemetryHandler struct {
	dashboard *DashboardHandler
	source    *telemetry.Source
}

func NewTelemetryHandler(dashboard *DashboardHandler, source *telemetry.Source) *TelemetryHandler {
	return &TelemetryHandler{dashboard: dashboard, source: source}
}

func (h *TelemetryHandler) Get(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	world, ok := h.dashboard.requestedWorld(w, r)
	if ok {
		writeJSON(w, http.StatusOK, h.source.ReadContext(r.Context(), world, time.Now()))
	}
}
