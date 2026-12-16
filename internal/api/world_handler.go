package api

import (
	"database/sql"
	"net/http"

	sqlitedb "github.com/Dmetrikx/necrolog/internal/repository/sqlite"
)

// WorldHandler exposes configured identities without allowing the dashboard
// to mutate which world ingest writes to.
type WorldHandler struct {
	q        *sqlitedb.Queries
	features WorldFeatures
}

type WorldFeatures struct {
	MovementMap  bool
	RecapPreview bool
	Telemetry    bool
}

func NewWorldHandler(db *sql.DB, features WorldFeatures) *WorldHandler {
	return &WorldHandler{q: sqlitedb.New(db), features: features}
}

func (h *WorldHandler) List(w http.ResponseWriter, r *http.Request) {
	rows, err := h.q.ListWorlds(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		items = append(items, map[string]any{
			"id": row.ID, "name": row.Name, "active": row.Active == 1,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items, "movement_map": h.features.MovementMap,
		"recap_preview": h.features.RecapPreview, "world_telemetry": h.features.Telemetry,
	})
}
