package api

import (
	"database/sql"
	"net/http"

	sqlitedb "github.com/Dmetrikx/necrolog/internal/repository/sqlite"
)

// WorldHandler exposes configured identities without allowing the dashboard
// to mutate which world ingest writes to.
type WorldHandler struct {
	q            *sqlitedb.Queries
	movementMap  bool
	recapPreview bool
}

func NewWorldHandler(db *sql.DB, movementMap, recapPreview bool) *WorldHandler {
	return &WorldHandler{q: sqlitedb.New(db), movementMap: movementMap, recapPreview: recapPreview}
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
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "movement_map": h.movementMap, "recap_preview": h.recapPreview})
}
