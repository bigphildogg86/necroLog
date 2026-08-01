package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/Dmetrikx/necrolog/internal/scheduler"
	"github.com/Dmetrikx/necrolog/internal/version"
)

// OpsHandler serves build metadata and the background-job control surface
// that backs the dashboard's admin page.
type OpsHandler struct {
	jobs *scheduler.Registry

	// runCtx is the application's long-lived context, not the request's. A
	// manually triggered job must not be cancelled when the browser tab that
	// started it closes — a half-applied ingest is worse than a slow one.
	runCtx context.Context
}

func NewOpsHandler(runCtx context.Context, jobs *scheduler.Registry) *OpsHandler {
	return &OpsHandler{jobs: jobs, runCtx: runCtx}
}

// Version reports the running build.
func (h *OpsHandler) Version(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"version": version.String()})
}

// Jobs lists every registered background job and its last-run status.
func (h *OpsHandler) Jobs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.jobs.Statuses())
}

// RunJob triggers a job by name and blocks until it finishes.
func (h *OpsHandler) RunJob(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")

	err := h.jobs.RunNow(h.runCtx, name)
	switch {
	case errors.Is(err, scheduler.ErrUnknownJob):
		writeError(w, http.StatusNotFound, "no such job: "+name)
	case errors.Is(err, scheduler.ErrAlreadyRunning):
		writeError(w, http.StatusConflict, "job already running")
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"job": name, "status": "ok"})
	}
}
