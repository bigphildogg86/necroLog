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
	Auth        api.AuthConfig
	Sessions    *api.SessionStore
	AuthHandler *api.AuthHandler
	OpsHandler  *api.OpsHandler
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

		r.Group(func(r chi.Router) {
			r.Use(api.RequireAuth(d.Auth, d.Sessions))

			r.Post("/logout", d.AuthHandler.Logout)

			r.Get("/version", d.OpsHandler.Version)

			r.Route("/jobs", func(r chi.Router) {
				r.Get("/", d.OpsHandler.Jobs)
				r.Post("/{name}/run", d.OpsHandler.RunJob)
			})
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
