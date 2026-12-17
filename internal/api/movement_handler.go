package api

import (
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Dmetrikx/necrolog/internal/basemap"
	"github.com/Dmetrikx/necrolog/internal/prometheus"
	"github.com/Dmetrikx/necrolog/internal/repository"
	sqlitedb "github.com/Dmetrikx/necrolog/internal/repository/sqlite"
)

type MovementHandler struct {
	db        *sql.DB
	dashboard *DashboardHandler
	metrics   *prometheus.Client
	pyramid   *basemap.Pyramid
	logger    *slog.Logger
}

func NewMovementHandler(db *sql.DB, dashboard *DashboardHandler, metrics *prometheus.Client, pyramid *basemap.Pyramid, logger *slog.Logger) *MovementHandler {
	return &MovementHandler{db: db, dashboard: dashboard, metrics: metrics, pyramid: pyramid, logger: logger}
}

type movementResponse struct {
	WorldID      string                     `json:"world_id"`
	PlayerID     string                     `json:"player_id"`
	Start        int64                      `json:"start"`
	End          int64                      `json:"end"`
	Telemetry    prometheus.PositionHistory `json:"telemetry"`
	Metrics      string                     `json:"metrics"`
	LogPositions []repository.LogPosition   `json:"log_positions"`
	LogLimit     bool                       `json:"log_limit"`
	Basemap      *basemap.Metadata          `json:"basemap,omitempty"`
}

type movementSurvivor struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Character string `json:"character_name,omitempty"`
}

// Survivors takes one world-scoped snapshot, so a live poll cannot reorder
// roster pages while the browser is loading the entire comparison.
func (h *MovementHandler) Survivors(w http.ResponseWriter, r *http.Request) {
	world, ok := h.dashboard.requestedWorld(w, r)
	if !ok {
		return
	}
	start, end, ok := movementWindow(w, r)
	if !ok {
		return
	}
	rows, err := h.db.QueryContext(r.Context(),
		"SELECT id, display_name FROM tracked_players WHERE world_id = ? ORDER BY online DESC, last_seen_at DESC, id", world)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Survivor list is temporarily unavailable.")
		return
	}
	defer rows.Close()
	survivors := []movementSurvivor{}
	for rows.Next() {
		var survivor movementSurvivor
		if err := rows.Scan(&survivor.ID, &survivor.Name); err != nil {
			writeError(w, http.StatusInternalServerError, "Survivor list is temporarily unavailable.")
			return
		}
		survivors = append(survivors, survivor)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "Survivor list is temporarily unavailable.")
		return
	}
	rows.Close()
	for i := range survivors {
		s := &survivors[i]
		s.Character, err = repository.CharacterName(r.Context(), h.db, world, s.ID, start.UnixMilli(), end.UnixMilli())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Survivor names are temporarily unavailable.")
			return
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, survivors)
}

func (h *MovementHandler) MapTile(w http.ResponseWriter, r *http.Request) {
	world, ok := h.dashboard.requestedWorld(w, r)
	if !ok {
		return
	}
	level, levelErr := strconv.Atoi(chi.URLParam(r, "level"))
	x, xErr := strconv.Atoi(chi.URLParam(r, "x"))
	y, yErr := strconv.Atoi(chi.URLParam(r, "y"))
	if levelErr != nil || xErr != nil || yErr != nil {
		http.NotFound(w, r)
		return
	}
	tile, err := h.pyramid.Tile(world, level, x, y)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer tile.Close()
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	_, _ = io.Copy(w, tile)
}

func (h *MovementHandler) MapBasemap(w http.ResponseWriter, r *http.Request) {
	world, ok := h.dashboard.requestedWorld(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=300")
	writeJSON(w, http.StatusOK, h.pyramid.ForWorld(world))
}

func (h *MovementHandler) MapLabels(w http.ResponseWriter, r *http.Request) {
	world, ok := h.dashboard.requestedWorld(w, r)
	if !ok {
		return
	}
	labels := h.pyramid.Labels(world)
	if len(labels) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=300")
	writeJSON(w, http.StatusOK, labels)
}

func movementWindow(w http.ResponseWriter, r *http.Request) (time.Time, time.Time, bool) {
	duration := time.Hour
	params := r.URL.Query()
	switch params.Get("range") {
	case "1h":
	case "", "24h":
		duration = 24 * time.Hour
	case "7d":
		duration = 7 * 24 * time.Hour
	default:
		writeError(w, http.StatusBadRequest, "range must be 1h, 24h, or 7d")
		return time.Time{}, time.Time{}, false
	}
	end := time.Now().Truncate(time.Millisecond)
	if raw := params.Get("end"); raw != "" {
		at, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || at < duration.Milliseconds() || at > end.UnixMilli() {
			writeError(w, http.StatusBadRequest, "end must be a past Unix timestamp in milliseconds")
			return time.Time{}, time.Time{}, false
		}
		end = time.UnixMilli(at)
	}
	return end.Add(-duration), end, true
}

func (h *MovementHandler) Get(w http.ResponseWriter, r *http.Request) {
	world, ok := h.dashboard.requestedWorld(w, r)
	if !ok {
		return
	}
	start, end, ok := movementWindow(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	player, err := h.dashboard.q.GetPlayerForWorld(ctx, sqlitedb.GetPlayerForWorldParams{
		RequestedWorldID: world, ID: chi.URLParam(r, "id"),
	})
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no such player in this world")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Player lookup failed.")
		return
	}
	points, limited, err := repository.LogPositions(ctx, h.db, world, player.ID, start.UnixMilli(), end.UnixMilli())
	if err != nil {
		h.logger.Warn("movement log query failed", "err", err)
		writeError(w, http.StatusInternalServerError, "Log positions are temporarily unavailable.")
		return
	}
	telemetry, err := h.metrics.Positions(ctx, world, player.DisplayName, start, end)
	metrics := "ready"
	if err != nil {
		h.logger.Warn("movement telemetry query failed", "world", world, "err", err)
		metrics = "unavailable"
	} else if h.metrics == nil {
		metrics = "disabled"
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, movementResponse{
		WorldID: world, PlayerID: player.ID, Start: start.UnixMilli(), End: end.UnixMilli(),
		Telemetry: telemetry, Metrics: metrics, LogPositions: points, LogLimit: limited,
		Basemap: h.pyramid.ForWorld(world),
	})
}
