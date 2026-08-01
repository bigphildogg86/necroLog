# __PROJECT_NAME__

> New here? See [TEMPLATE.md](./TEMPLATE.md) for how to bootstrap a project from this template before reading the rest of this file.

A Go + React starter with a working example resource (`items`) wired end-to-end: SQLite persistence, a REST API, and a frontend page — plus Docker, CI, Fly.io deploy, single-password dashboard auth, and a background-job pattern already set up.

## Stack

| Layer | Technology |
|---|---|
| Backend | Go, [chi](https://github.com/go-chi/chi) router |
| Database | SQLite via [modernc/sqlite](https://pkg.go.dev/modernc.org/sqlite) (CGO-free) |
| DB queries | [sqlc](https://sqlc.dev) — type-safe Go generated from SQL |
| Frontend | React 18 + TypeScript, Vite |
| Deploy | Docker + [Fly.io](https://fly.io) |

## Projects built from this template

- [paltracker](https://github.com/Dmetrikx/paltracker) — Palworld dedicated server dashboard, deployed at paltracker.fly.dev.

---

## Prerequisites

- **Go** 1.25+
- **Node.js** 18+ with npm
- **sqlc** (only needed when changing SQL queries): `go install github.com/sqlc-dev/sqlc/cmd/sqlc@latest`

---

## Getting Started

```bash
# 1. Clone and enter the repo
git clone <repo-url>
cd __PROJECT_NAME__

# 2. Install frontend dependencies
cd web && npm install && cd ..

# 3. Run everything
make dev
```

`make dev` starts both servers concurrently:

| Server | URL |
|---|---|
| Go API | http://localhost:8080 |
| Vite (React) | http://localhost:5173 |

The Vite dev server proxies `/api/*` to the Go server, so the frontend just calls `/api/...` without any CORS configuration needed in development.

---

## Project Structure

```
__PROJECT_NAME__/
├── cmd/
│   └── server/main.go          # Entry point — wires all dependencies
│
├── internal/
│   ├── api/                    # HTTP handlers (item_handler.go, auth.go, auth_handler.go)
│   ├── config/                 # Env-based config (PORT, DATABASE_PATH, ENV, DASHBOARD_PASSWORD)
│   ├── item/                   # Example domain: types + Service
│   ├── scheduler/               # Generic ticker + overlap-safe background job runner (not wired in by default — see its doc comment)
│   ├── repository/
│   │   ├── db.go               # Open DB + run schema migrations
│   │   ├── item_repository.go  # ItemRepository interface
│   │   └── sqlite/
│   │       ├── schema.sql      # Source-of-truth DDL (edit this, then run sqlc)
│   │       ├── queries/        # SQL input for sqlc
│   │       │   └── items.sql
│   │       ├── item_repository.go   # SQLite implementation
│   │       └── *.sql.go        # sqlc-generated (do not edit)
│   └── server/
│       ├── router.go           # chi router + all route definitions
│       └── server.go           # http.Server + graceful shutdown
│
├── web/                        # React + TypeScript frontend
│   └── src/
│       ├── api/                # Typed API wrappers (client.ts, items.ts, auth.ts)
│       ├── types/               # Shared TypeScript types (item.ts, auth.ts)
│       ├── pages/               # ItemsPage, LoginPage
│       ├── components/          # UI components (layout/)
│       └── hooks/                # useItems, useAuth
│
├── sqlc.yaml                   # sqlc configuration
├── Makefile
├── Dockerfile
├── fly.toml
└── go.mod
```

---

## Make Targets

```bash
make dev             # Run backend + frontend concurrently
make dev-backend     # Go API server only (port 8080)
make dev-frontend    # Vite dev server only (port 5173)
make build           # Production build (frontend → binary with embed.FS)
make test            # go test ./...
make test-v          # go test -v ./...
make sqlc            # Regenerate DB query code from SQL
make clean           # Remove bin/ and web/dist/
make help            # List all targets
```

---

## Configuration

The server reads configuration from environment variables. All have sensible defaults for local development.

| Variable | Default | Description |
|---|---|---|
| `PORT` | `8080` | HTTP listen port |
| `DATABASE_PATH` | `__PROJECT_NAME__.db` | SQLite file path |
| `ENV` | `development` | `development` or `production` |
| `DASHBOARD_PASSWORD` | *(empty)* | Shared password gating the API. Empty = auth disabled (the local-dev default). |

---

## Authentication

The template ships single-shared-password auth, suited to a personal dashboard sitting behind one secret rather than per-user accounts:

- Set `DASHBOARD_PASSWORD` (in production, via `fly secrets set DASHBOARD_PASSWORD=...` — never in `fly.toml`) to require login.
- `internal/api/auth.go` holds an in-memory `SessionStore` and the `RequireAuth` middleware; `router.go` wraps every `/api/*` route with it except `POST /login` and `GET /auth/me`.
- Sessions are in-memory cookies (7-day TTL) that don't survive a restart — acceptable for a single-user tool; move to the database if that matters for your case.
- On the frontend, `useAuth` calls `GET /api/auth/me` on load; `App.tsx` shows `LoginPage` until authenticated, then renders normally with a logout button in the navbar.
- Leaving `DASHBOARD_PASSWORD` unset disables all of this — `RequireAuth` becomes a pass-through and the SPA never shows the login screen.

---

## Background Jobs

Some apps need to periodically pull from an external source (poll an API, fetch a file over FTP/SFTP, etc.) rather than only reacting to HTTP requests. `internal/scheduler` provides that shape — an overlap-safe `Job` with a ticking `RunLoop`, a manual `Run` for a "sync now" button, and a `Status()` snapshot — without committing the template's `items` example to using it (there's nothing for `items` to poll). See the package doc comment in `internal/scheduler/scheduler.go` for the wiring snippet.

If you do wire one in, set `min_machines_running = 1` in `fly.toml` — a scaled-to-zero machine doesn't tick, so scale-to-zero silently pauses the loop.

---

## API Reference

All endpoints are under `/api`. Everything is behind `RequireAuth` (see [Authentication](#authentication)) except `Auth`.

### Auth

| Method | Path | Description |
|---|---|---|
| `GET` | `/api/auth/me` | `{ auth_required, authenticated }` — unauthenticated |
| `POST` | `/api/login` | `{ password }` → sets session cookie |
| `POST` | `/api/logout` | Revokes the session cookie |

### Items

| Method | Path | Description |
|---|---|---|
| `GET` | `/api/items` | List all items |
| `POST` | `/api/items` | Create an item `{ name, description }` |
| `GET` | `/api/items/:id` | Get a single item |
| `PUT` | `/api/items/:id` | Update an item `{ name, description }` |
| `DELETE` | `/api/items/:id` | Delete an item |

### Health

```
GET /health  →  200 "ok"
```

---

## Database

The schema is defined in `internal/repository/sqlite/schema.sql`. The application applies it automatically on startup — there is no separate migration step during development.

```sql
items (id, name, description, created_at, updated_at)
```

---

## Adding a New Resource

The `items` resource demonstrates the pattern: `internal/{resource}/` (types + service) → `internal/api/{resource}_handler.go` → `internal/repository/{resource}_repository.go` (interface) → `internal/repository/sqlite/{resource}_repository.go` (implementation) → wired in `cmd/server/main.go` and `internal/server/router.go`.

To add a new resource:

1. Add `internal/<resource>/<resource>.go` (struct) and `service.go` (Repository interface + Service with validation) — mirror `internal/item/`.
2. Add `internal/api/<resource>_handler.go` — mirror `internal/api/item_handler.go`.
3. Add a table to `internal/repository/sqlite/schema.sql` and queries to `internal/repository/sqlite/queries/<resource>.sql`, then run `make sqlc`.
4. Add `internal/repository/<resource>_repository.go` (interface) and implement it in `internal/repository/sqlite/<resource>_repository.go` — mirror the `item` equivalents.
5. Wire it up in `cmd/server/main.go` (repo → service → handler) and add routes in `internal/server/router.go`.
6. On the frontend, add `web/src/types/<resource>.ts`, `web/src/api/<resource>.ts`, `web/src/hooks/use<Resource>.ts`, and a page under `web/src/pages/`, then add a route in `web/src/App.tsx`.

---

## Modifying Database Queries

Queries are generated by sqlc — **do not edit `*.sql.go` files directly**.

1. Edit SQL in `internal/repository/sqlite/queries/` (or `schema.sql` for schema changes)
2. Run `make sqlc` to regenerate
3. Update the corresponding `internal/repository/sqlite/<resource>_repository.go` if method signatures changed

---

## Deployment (Fly.io)

The app runs on Fly.io as a single shared-CPU VM (`shared-cpu-1x`, 256MB RAM) with a persistent 1GB volume for SQLite. Configuration lives in `fly.toml`.

### Prerequisites

```bash
# Install flyctl
brew install flyctl

# Authenticate
fly auth login
```

### First-time setup

```bash
fly launch --no-deploy   # provisions the app + volume matching fly.toml (skip if already run)
fly deploy                # builds and deploys
```

Deploys after that happen automatically on every push to `main` via `.github/workflows/fly-deploy.yml`, once the `FLY_API_TOKEN` repo secret is set (see [TEMPLATE.md](./TEMPLATE.md)).

### Deploy a specific branch

Fly deploys whatever is in your **current working directory** — it does not care about git branches.

```bash
git checkout <branch-name>
fly deploy
```

There is only one live deployment at a time; each `fly deploy` replaces it.

### Rollback to a previous release

```bash
fly releases                      # list past releases with version numbers
fly deploy --image <image-ref>    # re-deploy a specific release image
```

### Check status and logs

```bash
fly status                  # machine health, current image
fly logs                    # tail live logs
```

### SSH into the running VM

```bash
fly ssh console
```

Useful for inspecting the SQLite file directly:

```bash
# Inside the VM
sqlite3 /data/__PROJECT_NAME__.db
.tables
SELECT * FROM items;
```

### Volume and data notes

- The volume persists across deploys — your data survives redeployments.
- `min_machines_running = 0` means Fly scales the VM to zero when idle. The first request after sleep has a cold-start delay (~1–2s). Acceptable for personal/low-traffic use.
- If you ever delete the app, the volume is deleted too. Back up your data first:

```bash
fly ssh console -C "sqlite3 /data/__PROJECT_NAME__.db .dump" > backup.sql
```

### Environment variables

Non-secret config is managed in `fly.toml` under `[env]`. Secrets — `DASHBOARD_PASSWORD` and anything a real resource needs (API keys, webhooks) — go through:

```bash
fly secrets set DASHBOARD_PASSWORD=value
```

| Variable | Value in production |
|---|---|
| `PORT` | `8080` |
| `DATABASE_PATH` | `/data/__PROJECT_NAME__.db` |
| `ENV` | `production` |
| `DASHBOARD_PASSWORD` | set via `fly secrets set`, not `[env]` |
