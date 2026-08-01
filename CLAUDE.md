# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Quick Start Commands

```bash
make dev              # Run backend + frontend concurrently (port 8080 + 5173)
make dev-backend      # Go API server only (port 8080)
make dev-frontend     # Vite dev server only (port 5173)
make test             # Run all Go tests
make test-v            # Run tests with verbose output
make sqlc              # Regenerate sqlc query code after modifying SQL
make build              # Production build (frontend compiled into binary)
make clean              # Remove build artifacts (bin/, web/dist/)
```

## Architecture Overview

This is a Go + React starter template: a Go REST API backend + React TypeScript frontend, wired with a working example resource (`item`) demonstrating the intended architecture. Delete/rename `item` and its frontend equivalents once you add real domain logic — see "Adding a New Resource" in README.md.

### Technology Stack
- **Backend**: Go 1.25+ with chi HTTP router
- **Database**: SQLite (modernc/sqlite, CGO-free) with sqlc for type-safe queries
- **Frontend**: React 18 + TypeScript with Vite

### Key Design Decisions

**Handler Package Placement**
- HTTP handlers live in `internal/api/` (not in domain packages like `internal/item/`)
- Keep handlers as thin wrappers around the service layer

**Code Generation**
- sqlc is the source of truth for database queries
- **Never edit** `internal/repository/sqlite/*.sql.go` files directly
- Modify SQL in `internal/repository/sqlite/queries/` or `schema.sql`, then run `make sqlc`

**Auth**
- `internal/api/auth.go` + `auth_handler.go` implement single-shared-password auth (no per-user accounts): an in-memory `SessionStore`, a `RequireAuth` middleware, and login/logout/me handlers.
- Gated by `DASHBOARD_PASSWORD` — empty (the default) disables auth and `RequireAuth` becomes a pass-through, so local dev needs no login.
- All `/api/*` routes except `POST /login` and `GET /auth/me` sit behind `RequireAuth` in `router.go`.

**Background jobs**
- `internal/scheduler` provides a generic `Job` (see its doc comment) for anything that needs to run on a timer — the shape used by e.g. a dashboard that periodically pulls from an external source. It's a standalone package, not wired into the `item` example since there's nothing for `item` to poll; wire it in once a real resource needs it.

### Dependency Injection Flow
```
cmd/server/main.go
  ├─ config.Load()
  ├─ repository.Open() → *sql.DB
  ├─ repository.Migrate()
  ├─ sqlitedb.NewItemRepository(db)
  ├─ item.NewService(itemRepo)
  ├─ api.NewItemHandler(itemSvc)
  ├─ api.NewSessionStore() + api.NewAuthHandler()
  ├─ server.NewRouter(server.Deps{...})
  └─ server.New() + server.Start()
```

## Project Structure

```
cmd/server/main.go                   # Entry point, wires all dependencies

internal/
  api/                               # HTTP handlers (thin layer)
    item_handler.go                  # Item CRUD
    auth.go                          # SessionStore + RequireAuth middleware
    auth_handler.go                  # login/logout/me handlers
    response.go                      # Common response types

  item/                              # Example domain — rename/delete once you add real domain logic
    service.go                       # ItemService
    item.go                          # Item type

  scheduler/                         # Generic ticker + overlap-safe job runner for background polling — see its doc comment
    scheduler.go

  config/                            # Environment-based config
    config.go                        # Loads PORT, DATABASE_PATH, ENV, DASHBOARD_PASSWORD

  repository/                        # Repository abstraction
    item_repository.go               # ItemRepository interface
    db.go                            # Open(path), Migrate(db)
    sqlite/
      schema.sql                     # Source of truth for DDL
      queries/
        items.sql                    # Item queries
      item_repository.go             # SQLite implementation
      *.sql.go                       # sqlc-generated (DO NOT EDIT)

  server/                            # HTTP server wiring
    router.go                        # chi router, route definitions
    server.go                        # http.Server, graceful shutdown

web/
  src/
    api/
      client.ts                      # Base HTTP client
      items.ts                       # Item API methods
      auth.ts                        # login/logout/me API methods
    types/
      item.ts                        # TypeScript Item interface
      auth.ts                        # AuthState interface
    pages/
      ItemsPage.tsx                  # List + create + delete
      LoginPage.tsx                  # Password form, shown when auth_required && !authenticated
    components/
      layout/                        # Nav, layout wrapper (Navbar takes an optional onLogout)
    hooks/
      useItems.ts                    # Fetch + manage item list
      useAuth.ts                     # GET /api/auth/me on mount + login/logout
```

## Database

**Schema** is defined in `internal/repository/sqlite/schema.sql`. Migrations run automatically on startup.

**Tables**:
- `items(id, name, description, created_at, updated_at)`

**Modifying Queries**:
1. Edit SQL in `internal/repository/sqlite/queries/` (`.sql` files)
2. Run `make sqlc` to regenerate `*.sql.go` files
3. Update `internal/repository/sqlite/item_repository.go` if method signatures changed

## API Routes

All routes are under `/api`. Everything except `Auth` (`Me`/`Login`) sits behind `RequireAuth` (a pass-through when `DASHBOARD_PASSWORD` is unset):

**Auth**
- `GET /auth/me` — `{auth_required, authenticated}`; unauthenticated, used by the SPA to decide what to show
- `POST /login` — `{password}` → sets session cookie
- `POST /logout` — revokes the session cookie

**Items**
- `GET /items` — list all items
- `POST /items` — create item
- `GET /items/:id` — get item
- `PUT /items/:id` — update item
- `DELETE /items/:id` — delete item

**Health**
- `GET /health` → `200 "ok"` (unauthenticated)

## Testing

Tests follow Go conventions with `*_test.go` files alongside source code.

**Test Patterns**:
- Service-layer tests use a fake in-memory `Repository` implementation (see `internal/item/service_test.go`) — no real database needed for business-logic tests.
- Use standard library `testing` package (no external frameworks)

**Run Tests**:
```bash
make test           # All tests
make test-v         # Verbose
go test ./...       # Manual invocation
go test -run TestCreate_Success ./internal/item
```

## Adding a New Resource

See "Adding a New Resource" in README.md for the full walkthrough — the short version: mirror `internal/item/` (types + service), `internal/api/item_handler.go`, `internal/repository/item_repository.go` + `internal/repository/sqlite/item_repository.go`, and the corresponding SQL/schema, then wire the new repo → service → handler into `cmd/server/main.go` and add routes in `internal/server/router.go`.

## Frontend Patterns

**API Client**:
- Typed wrappers in `src/api/` (`items.ts`)
- Base client in `src/api/client.ts` handles `Content-Type`, error handling
- All requests go to `/api/*` (Vite dev proxies to Go backend)

**Hooks**:
- Data fetching: `useItems` — list/create/delete against the API, holds loading/error state
- Auth: `useAuth` — fetches `/api/auth/me` on mount; `App.tsx` renders `LoginPage` when `auth_required && !authenticated` and passes `logout` down to the navbar otherwise

**Component Organization**:
- Page components in `src/pages/` correspond to route paths
- Reusable components in `src/components/` with CSS modules
- Props pass data down, events bubble up

## Configuration

Environment variables (defaults provided for development):
```
PORT=8080                       # HTTP listen port
DATABASE_PATH=__PROJECT_NAME__.db   # SQLite file
ENV=development                 # development or production
DASHBOARD_PASSWORD=             # empty disables auth (default); set to require login
```

## Development Tips

**Vite proxy issue**: The Vite dev server proxies `/api/*` to `http://localhost:8080`. Make sure the Go backend is running (`make dev-backend`).

**CORS**: Development CORS allows `localhost:5173` and `localhost:8080`. For other origins, update `internal/server/router.go`.

**sqlc installation**: Required only when modifying SQL queries. Install via:
```bash
go install github.com/sqlc-dev/sqlc/cmd/sqlc@latest
```

**IDE Setup**: The `.idea/` directory is gitignored. IntelliJ projects rebuild on open.

## Related Documentation

- README.md — Project overview, getting started, detailed API reference, deployment
- TEMPLATE.md — How to bootstrap a new project from this template (deleted after `init-template.sh` runs)

## Projects built from this template

- [paltracker](https://github.com/Dmetrikx/paltracker) (`~/GolandProjects/palTracker`) — Palworld dedicated server dashboard. Useful as a real-world reference for how the `item` example pattern gets replaced with actual domain logic, and for a non-trivial `fly.toml`/deploy setup (persistent volume, `min_machines_running = 1` to keep a background sync loop alive, Python sidecar in the Docker build).
