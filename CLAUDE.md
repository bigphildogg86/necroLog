# CLAUDE.md

Guidance for Claude Code (claude.ai/code) when working in this repository.

## What this is

necroLog is a dashboard for a **Project Zomboid Build 42** dedicated server
hosted on IndifferentBroccoli. It reads two sources and never writes to
either:

- **RCON** — live state. Who's online right now, is the server up.
- **Server log files over FTP/SFTP** — history. Sessions, deaths, skill gains.

**Safety invariant: necroLog is strictly read-only against the game server.**
The RCON client must never expose a mutating command (no kick, ban, save,
quit). The file client must never grow a write method. Both invariants are
stated in their package doc comments; keep them there. A dashboard that can
brick a live server is not worth the convenience.

There is no save-file parsing. That was palTracker's approach and it is not
needed here — Project Zomboid logs everything we want in plain text.

## Quick Start Commands

```bash
make dev              # Backend + frontend concurrently (8080 + 5173)
make dev-backend      # Go API server only
make dev-frontend     # Vite dev server only
make test             # go test -race ./...
make sqlc             # Regenerate sqlc query code after modifying SQL
make build            # Production build (frontend compiled into the binary)
```

## Architecture

```
RCON ──────────┐
               ├──> ingest ──> events (append-only) ──> projections ──> API ──> React SPA
FTP/SFTP logs ─┘                    │
                                    └──> notifications (outbox) ──> drain job ──> Discord
```

Everything on a timer is a registered job in `internal/scheduler`. Everything
ingested lands in `events` first. Everything sent lands in `notifications`
first. Those three sentences describe the whole system.

### Invariants

Each of these exists because the alternative caused a concrete problem in
palTracker, the predecessor project (`~/GolandProjects/palTracker`).

**Timestamps are INTEGER epoch milliseconds. Never DATETIME or TEXT.**
SQLite drops column type affinity through aggregates like `MAX()`, which
forced palTracker's `Stats()` to type-switch on `any` and try three different
time layouts. Integers survive aggregates intact.

**`events` is append-only and `(source, source_ref)` is its idempotency key.**
Re-reading a log file, re-running a sync, or replaying a range must insert
nothing new. Use `INSERT OR IGNORE`. Every projection table
(`players`, `sessions`, `deaths`, `skill_levels`) is derivable from `events`;
keep it that way so a parser fix can be applied retroactively.

**Notifications go through the outbox, never straight to a sink.** Write the
row inside the same transaction as the ingest that produced it, then let the
`notify-drain` job deliver it. palTracker held alert state in memory, so a
deploy during an outage re-posted the outage alert and a crash between
"recorded" and "posted" lost it silently.

**`dedupe_key` identifies the real-world occurrence, not the moment we
noticed it.** `server.down:<outage-start-ms>` is correct.
`server.down:<now>` re-alerts on every single poll.

**Never do I/O on the ingest goroutine's critical path.** palTracker's notify
callbacks ran inline while the sync lock was held; one slow webhook wedged
syncing permanently and every subsequent manual sync returned 409. The outbox
is what keeps this honest — enqueueing is a local insert.

**Connection pragmas belong in the DSN, never in `db.Exec`.** `foreign_keys`
and `busy_timeout` are per-connection, and `database/sql` pools connections —
running them as a statement configures exactly one connection and leaves the
rest at SQLite's defaults. This shipped: measured on a pool of 8, one
connection had foreign keys on. `journal_mode` is database-level so it
survived either way, which is what made it hard to notice. There is a
regression test that forces the pool open concurrently.

**Migrations are immutable.** Editing an already-applied file is a startup
error (checksum mismatch), by design. Add a new numbered file instead.

**Raw log bytes are archived, not just parsed facts.** Project Zomboid keeps
only the file set written since its last restart, and the host keeps no
rotated copies — verified 2026-08-01, and `server-console.txt` is not a
fallback (it has no wall-clock timestamps and no player events). So there is
no backfill path: whatever a parser had not extracted before a restart is gone
permanently. The `log-archive` job mirrors every family including the unparsed
ones, which is the same bet append-only `events` makes, one layer earlier — a
`connections.txt` parser written later needs `connections.txt` bytes from
today to be worth anything. Its checkpoint is the local file's own size, so
the bytes on disk and the offset to resume from cannot disagree.

**The same real-world fact is logged twice, by two different files, seconds
apart.** This has now caused three separate bugs, so treat it as the default
assumption when adding a source:

- A death appears in `user.txt` (with the pvp flag, no Steam ID) and in
  `PerkLog.txt` (with hours survived and the Steam ID). They are merged by
  proximity into one obituary (`deathMergeWindow`), because no equality-based
  dedupe catches records whose timestamps genuinely differ.
- A connect appears as `user.txt` "fully connected" and `PerkLog.txt`
  `[Login]`. Only the former starts a session; `KindPlayerLogin` exists
  specifically so the latter cannot. Mapping both to `player.connected`
  double-opened every session and inflated all playtime.
- A session opened by `rcon-poll` at *now* must not be closed by a log
  disconnect from *yesterday*. `GetOpenSessionBefore` enforces that; without
  it, durations go negative.

**Session start is "fully connected", never "allowed to join".** A player can
be allowed and then sit in the login queue indefinitely; two observed players
never got out of it.

**The `/*` SPA route stays outside the `RequireAuth` group.** It serves the
login page; gating it makes logging in impossible. It also rewrites misses to
`/`, not `/index.html` — `http.FileServer` redirects `/index.html` to `./`,
which loops forever on a nested route like `/players/abc`.

### Code generation

- sqlc is the source of truth for queries. **Never edit
  `internal/repository/sqlite/*.sql.go`.**
- The schema source of truth is `internal/repository/migrations/`, which both
  `Migrate()` and `sqlc.yaml` read. Add a migration, add queries in
  `internal/repository/sqlite/queries/`, then `make sqlc`.
- Keep query comments ASCII. sqlc miscomputes edit offsets when a comment
  contains multi-byte runes and silently corrupts the generated SQL.
- **Do not use `BETWEEN sqlc.arg(a) AND sqlc.arg(b)`.** sqlc v1.30 emits three
  placeholders and binds only one, producing a query that compiles fine and
  fails at runtime. Use explicit `>=` / `<=`.
- Aggregates lose column affinity, so `COALESCE(MAX(x), 0)` generates as
  `interface{}`. Wrap it in `CAST(... AS INTEGER)`.
- Reusing one `?` twice in a statement generates two params. Use
  `sqlc.arg(name)` when a value appears more than once.

## Project structure

```
cmd/server/main.go              # All wiring: config → db → jobs → handlers → server

internal/
  config/       Grouped config with hard-fail validation. Load() returns an error.
  repository/
    db.go       Open() + versioned migration runner (checksummed, transactional)
    migrations/ Numbered .sql files — the schema source of truth
    sqlite/     sqlc-generated code + hand-written repository implementations
  scheduler/
    scheduler.go  Job: one overlap-safe unit of work (TryLock, Status)
    registry.go   Registry: many named jobs, per-job interval, startup jitter
  api/          Thin HTTP handlers. writeJSON/writeError are unexported, so
                every handler must live in package api.
  server/       chi router + http.Server with graceful shutdown
  version/      Build version, injected via -ldflags

web/            React 18 + TS + Vite SPA, embedded via //go:embed dist
  src/styles/shared.module.css   The design system: .page .card .statGrid
                                 .statTile .table .badge .button
  src/hooks/useFetch.ts          Shared loader: loading/error/unauthorized/reload
```

## Database

Schema lives in `internal/repository/migrations/`. Tables:

| Table | Purpose |
|---|---|
| `events` | Append-only spine. Everything ingested lands here first. |
| `players` | Roster projection: playtime, session count, death count, online |
| `sessions` | One row per connect; `ended_at IS NULL` means still connected |
| `deaths` | The necroLog proper: cause, killer, location, time survived |
| `skill_levels` / `skill_events` | Current perk levels + the timeline behind them |
| `server_pings` | Uptime timeseries. A failed dial is a row, not just a log line. |
| `ingest_files` | Per-file byte-offset checkpoint for log tailing |
| `ingest_runs` | Operational history shown on the admin page |
| `notifications` | Delivery outbox with a unique `dedupe_key` |

## API routes

Under `/api`. Everything except `GET /auth/me` and `POST /login` sits behind
`RequireAuth`, which is a pass-through when `DASHBOARD_PASSWORD` is unset.

- `GET /auth/me` → `{auth_required, authenticated}`
- `POST /login` / `POST /logout`
- `GET /version` → `{version}`
- `GET /jobs` → job statuses
- `POST /jobs/{name}/run` → trigger a job (404 unknown, 409 already running)
- `GET /health` → `200 "ok"` (unauthenticated, outside `/api`)

`POST /jobs/{name}/run` runs on the application's background context, not the
request's. A manual sync must not be torn down mid-transaction because the
browser tab closed.

## Testing

Standard library `testing` only, no frameworks. `-race` is on by default in
`make test` and in CI.

- Log parsers are table-driven against real fixtures in
  `internal/ingest/logs/testdata/`. This is the layer most likely to break on
  a game patch, so it gets the most coverage.
- `internal/repository/db_test.go` covers migration idempotency, checksum
  rejection, foreign-key enforcement, and event dedupe.
- Notification tests use a fake `Sink` — never a real webhook.

## Local development

`make dev` runs the Go server and Vite in one terminal.

**If the dashboard shows data that appears and disappears, or you see no
backend logs, you are almost certainly talking to a stale server.** The
failure mode, which has bitten this project already:

1. Ctrl-C on `make dev`. With `go run`, the compiled child survives and keeps
   holding :8080. `dev-backend` now builds and `exec`s instead, so Ctrl-C
   reaches the real process — but a server started some other way can still
   linger.
2. The next `make dev` can't bind, logs "address already in use", and exits.
3. Vite keeps running, so the frontend still serves and everything looks fine.
4. The browser is served by the old binary, with its own older database state.

`make dev-backend` now refuses to start if the port is taken, and
`make kill-stale` clears it. Vite has `clearScreen: false` so the backend's
logs and errors are no longer wiped from the terminal.

## Discovery

`cmd/discover` connects to the live server, lists its log directory, samples
files, and captures RCON output. Run `make fixtures` after any Project Zomboid
update, diff against `internal/ingest/logs/testdata/`, and fix parsers before
something silently stops matching.

**Redact IP addresses before committing anything from `connections.txt`.**
Committed fixtures use the `203.0.113.0/24` documentation range.

## Configuration

See `.env.example`; every knob is documented there. The shape:
`RCON_*` (live state), `FTP_*` + `PZ_LOG_DIR` + `LOG_ARCHIVE_*` (history),
`NOTIFY_*` + `DISCORD_*` (alerting), and the HTTP/storage basics.

Empty `RCON_HOST` disables live polling; empty `FTP_HOST` disables log ingest.
Disabled sources still appear as manual-only jobs on the admin page rather
than vanishing — a missing data source should be visible, not invisible.

## Deployment (Fly.io)

`min_machines_running = 1`. Scale-to-zero stops the machine and with it every
background job, so nothing gets ingested and no alert ever fires.

Secrets (`RCON_PASSWORD`, `FTP_PASS`, `DISCORD_WEBHOOK_URL`,
`DASHBOARD_PASSWORD`) go through `fly secrets set`, never `fly.toml [env]`.
The SQLite file lives on the mounted volume at `/data`, and so does
`LOG_ARCHIVE_DIR` — an archive on ephemeral disk is wiped by the deploys it
exists to survive, and looks healthy the whole time.

## Frontend patterns

- Typed API wrappers in `src/api/`, base client in `src/api/client.ts`.
- `useFetch(fetcher, deps)` for loading/error/unauthorized/reload.
- Pages in `src/pages/` map to routes; shared styles come from
  `src/styles/shared.module.css` rather than per-page CSS where possible.
- Status is communicated with color **and** text, never color alone.
- Paginate any list endpoint that grows with time. A year of event history is
  not a `SELECT *`.

## Related

- `README.md` — overview, setup, config table, deployment
- `docs/diagrams/ARCHITECTURE.md` — Mermaid diagrams of the data flow, the
  archive rationale, the double-logging trap, and source coverage. The fastest
  way to orient before touching ingest.
- `docs/DATA-SOURCES.md` — every log file and RCON command, what v1 consumes,
  and what is deliberately left for later. Read this before adding a feature
  that needs new server data.
- `~/GolandProjects/palTracker` — the predecessor. Useful as a reference for
  the FTP/SFTP client and the Discord embed builders, both of which were
  ported here. Its architecture is otherwise the thing this project is
  deliberately not repeating.
