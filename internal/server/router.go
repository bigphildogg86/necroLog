package server

import (
	"io/fs"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"

	"github.com/Dmetrikx/necrolog/internal/api"
	webstatic "github.com/Dmetrikx/necrolog/web"
)

// Deps holds everything the router serves.
type Deps struct {
	Auth           api.AuthConfig
	Sessions       *api.SessionStore
	AuthHandler    *api.AuthHandler
	OpsHandler     *api.OpsHandler
	Dashboard      *api.DashboardHandler
	Personas       *api.PersonaHandler
	Testing        *api.TestHandler
	OllamaSettings *api.OllamaSettingsHandler
	Worlds         *api.WorldHandler
	Metrics        *api.MetricsHandler
	Movement       *api.MovementHandler
	Recap          *api.RecapHandler
	Telemetry      *api.TelemetryHandler
}

// NewRouter builds and returns the application chi router.
func NewRouter(d Deps) http.Handler {
	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   []string{"http://localhost:5173", "http://localhost:8080"},
		AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Content-Type"},
		AllowCredentials: true,
	}))

	r.Route("/api", func(r chi.Router) {
		// Reachable without a session so the SPA can decide what to show.
		r.Get("/auth/me", d.AuthHandler.Me)
		r.Post("/login", d.AuthHandler.Login)
		requireAdmin := api.RequireAuth(d.Auth, d.Sessions)

		r.Group(func(r chi.Router) {
			r.Use(api.AllowGuestReads(d.Auth, d.Sessions))

			r.Get("/stats", d.Dashboard.Stats)

			r.Route("/server", func(r chi.Router) {
				r.Get("/status", d.Dashboard.ServerStatus)
				r.Get("/history", d.Dashboard.ServerHistory)
				if d.Telemetry != nil {
					r.Get("/world-telemetry", d.Telemetry.Get)
				}
				if d.Metrics != nil {
					r.Get("/metrics/live", d.Metrics.Live)
					r.Get("/metrics/history", d.Metrics.History)
				}
			})

			r.Route("/players", func(r chi.Router) {
				r.Get("/", d.Dashboard.Players)
				r.Get("/{id}", d.Dashboard.Player)
				if d.Movement != nil {
					r.Get("/{id}/movement", d.Movement.Get)
				}
			})

			r.Route("/deaths", func(r chi.Router) {
				r.Get("/", d.Dashboard.Deaths)
				r.With(requireAdmin).Post("/{id}/obituary/regenerate", d.Testing.RegenerateObituary)
			})
			r.Get("/activity", d.Dashboard.Activity)
			if d.Movement != nil {
				r.Get("/map/tiles/{level}/{x}/{y}", d.Movement.MapTile)
				r.Get("/map/survivors", d.Movement.Survivors)
				r.Get("/map/labels", d.Movement.MapLabels)
				r.Get("/map/basemap", d.Movement.MapBasemap)
			}
			if d.Recap != nil {
				r.Get("/reports/history", d.Recap.Recent)
			}
			if d.Worlds != nil {
				r.Get("/worlds", d.Worlds.List)
			}
		})

		r.Group(func(r chi.Router) {
			r.Use(requireAdmin)
			r.Post("/logout", d.AuthHandler.Logout)
			r.Get("/version", d.OpsHandler.Version)
			r.Get("/ingest/runs", d.Dashboard.IngestRuns)
			r.Get("/events", d.Dashboard.Events)
			r.Route("/jobs", func(r chi.Router) {
				r.Get("/", d.OpsHandler.Jobs)
				r.Post("/{name}/run", d.OpsHandler.RunJob)
			})
			if d.Recap != nil {
				r.Post("/reports/session-recap/preview", d.Recap.Preview)
			}

			r.Route("/personas", func(r chi.Router) {
				r.Get("/", d.Personas.List)
				r.Post("/", d.Personas.Create)
				r.Put("/{id}", d.Personas.Update)
				r.Delete("/{id}", d.Personas.Delete)
				r.Post("/{id}/activate", d.Personas.Activate)
			})

			// The notification harness. Every route here renders and posts
			// directly; none of them write to the outbox. A test event
			// enqueued under a real dedupe_key would permanently suppress the
			// genuine alert for that occurrence.
			r.Route("/test", func(r chi.Router) {
				r.Get("/config", d.Testing.Config)
				r.Post("/obituary", d.Testing.Obituary)
				r.Post("/ping", d.Testing.Ping)
			})

			if d.OllamaSettings != nil {
				r.Route("/settings/ollama", func(r chi.Router) {
					r.Get("/", d.OllamaSettings.Get)
					r.Put("/", d.OllamaSettings.Update)
					r.Delete("/", d.OllamaSettings.Reset)
				})
			}
		})
	})

	// Health check
	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok")) //nolint:errcheck
	})

	// Serve embedded frontend (SPA fallback: unknown paths → index.html).
	//
	// This route deliberately sits OUTSIDE the RequireAuth group. The login
	// page is served by it, so gating it would make logging in impossible.
	dist, _ := fs.Sub(webstatic.Static, "dist")
	fileServer := http.FileServer(http.FS(dist))
	r.Get("/*", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path[1:] // strip leading "/"
		if path == "" {
			path = "index.html"
		}
		if _, err := dist.Open(path); err != nil {
			// Rewrite to "/" rather than "/index.html": http.FileServer
			// redirects a request for "/index.html" to "./", which on a
			// nested route like /players/abc resolves to /players/ and
			// misses again, looping until the browser gives up.
			r.URL.Path = "/"
		}
		fileServer.ServeHTTP(w, r)
	})

	return r
}
