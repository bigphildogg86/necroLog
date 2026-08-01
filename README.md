# necroLog

A dashboard for a **Project Zomboid Build 42** dedicated server: who's online,
who's been playing, and — the reason for the name — who died, when, and how
long they lasted.

**necroLog never writes to your game server.** It reads RCON query commands
and log files, nothing else. The RCON client keeps raw command execution
unexported and gates queries behind an allowlist of `players`, `showoptions`,
and `help`; the file client's interface has no write method. Both invariants
are structural, not conventions — see `docs/DATA-SOURCES.md`.

## Stack

| Layer | Choice |
|---|---|
| Backend | Go 1.25, [chi](https://github.com/go-chi/chi) router |
| Database | SQLite via [modernc/sqlite](https://pkg.go.dev/modernc.org/sqlite) (CGO-free), [sqlc](https://sqlc.dev) for typed queries |
| Frontend | React 18 + TypeScript + Vite, embedded in the binary |
| Hosting | [Fly.io](https://fly.io), single machine with a persistent volume |

## How it works

```
RCON ──────────┐
               ├──> ingest ──> events (append-only) ──> projections ──> API ──> React SPA
log files ─────┘                    │
  (SFTP/FTP)                        └──> notifications (outbox) ──> drain ──> Discord
```

Four background jobs, all visible and manually triggerable on the System page:

| Job | Default | What it does |
|---|---|---|
| `rcon-poll` | 60s | Live player list, uptime timeseries, server up/down alerts |
| `log-sync` | 5m | Tails log files past a byte checkpoint; sessions, deaths, skills |
| `log-archive` | 6h | Mirrors raw log files locally before the game server rotates them |
| `notify-drain` | 30s | Delivers queued notifications to Discord |

Everything ingested lands in an append-only `events` table first, keyed on
`(source, source_ref)`. Re-running a sync inserts nothing new, and every
projection — players, sessions, deaths, skills — is rebuildable from it.

## Getting started

```bash
git clone https://github.com/Dmetrikx/necroLog.git && cd necroLog
cp .env.example .env          # then fill in your server's details
cd web && npm install && cd ..
make dev                      # backend :8080, frontend :5173
```

Then open http://localhost:5173 and hit **Run now** on `log-sync` from the
System page to backfill history.

### What you need from your host

- **RCON** — enable it in the server's `.ini` (`RCONPort`, `RCONPassword`),
  then set `RCON_HOST`, `RCON_PORT`, `RCON_PASSWORD`.
- **SFTP or FTP** — set `FTP_PROTOCOL`, `FTP_HOST`, `FTP_USER`, `FTP_PASS`,
  and `PZ_LOG_DIR`.

`PZ_LOG_DIR` is the directory holding the timestamped log files. It is
`Zomboid/Logs` on a vanilla install and `server-data/Logs` on
IndifferentBroccoli — check with `make discover`, which lists what it finds.

**Set `LOG_ARCHIVE_DIR` early.** Project Zomboid keeps only the log files
written since its last restart, and hosts generally keep no rotated copies —
so anything a parser had not yet extracted is gone at the next restart, with
no way to get it back. The `log-archive` job mirrors the raw bytes of every
log family, including the ones necroLog does not parse yet, so a feature built
later can still be applied to today's logs. It only protects data written
after you turn it on.

Either source can be left unset. The corresponding job then shows up as
manual-only on the System page rather than disappearing, so a missing data
source stays visible instead of silent.

## Configuration

Every variable is documented in `.env.example`. Config is validated at
startup: an unparseable duration, an out-of-range port, or a host set without
its credential is a hard failure with all problems reported at once, not a
silent fallback to a default.

The ones most likely to bite:

| Variable | Why it matters |
|---|---|
| `DASHBOARD_PASSWORD` | **Empty means no auth.** The dashboard is publicly readable. |
| `PZ_LOG_TZ` | Log lines carry no UTC offset. A wrong value shifts the whole timeline with no parse error. `UTC` is right for IndifferentBroccoli. |
| `FTP_PROTOCOL` / `FTP_PORT` | An sftp host left on the ftp default gets dialled on port 21 and fails slowly. |
| `NOTIFY_ENABLED_KINDS` | Allowlist of alerts to deliver. Empty means all of them. |
| `PUBLIC_BASE_URL` | Without it, Discord embeds drop their links rather than shipping broken ones. |

## Notifications

Alerts go through a database-backed outbox before any network call. Producers
enqueue inside the same transaction as the ingest that produced them, so a
crash or a deploy between "death recorded" and "death announced" loses nothing
and never double-posts.

Event kinds: `player.death`, `player.join`, `player.leave`, `server.up`,
`server.down`, `ingest.failed`. Adding a channel means implementing
`notify.Sink`; enabling an alert is a config change.

Set `DISCORD_WEBHOOK_URL` to turn on delivery. With it unset, events are still
recorded — you just get no messages.

## API

All under `/api`, behind `RequireAuth` (a pass-through when
`DASHBOARD_PASSWORD` is unset) except the first row:

| Route | Returns |
|---|---|
| `GET /auth/me`, `POST /login`, `POST /logout` | Session handling |
| `GET /stats` | Dashboard summary counts |
| `GET /server/status` | Up / down / unknown, plus the current roster |
| `GET /server/history?hours=24` | Uptime timeseries |
| `GET /players?limit&offset` | Roster, paginated |
| `GET /players/{id}` | Player with sessions, skills, deaths |
| `GET /deaths?limit&offset` | Obituaries, paginated |
| `GET /events?limit&offset&kind` | Raw event feed, paginated |
| `GET /jobs`, `POST /jobs/{name}/run` | Job status and manual trigger |
| `GET /ingest/runs` | Ingest history |
| `GET /version` | Running build |
| `GET /health` | `200 "ok"` (unauthenticated, outside `/api`) |

## Deploying to Fly.io

```bash
fly launch --no-deploy          # first time only
fly volumes create necrolog_data --size 1 --region lax
fly secrets set \
  RCON_HOST=... RCON_PASSWORD=... \
  FTP_HOST=... FTP_USER=... FTP_PASS=... \
  DASHBOARD_PASSWORD=... DISCORD_WEBHOOK_URL=...
gh secret set FLY_API_TOKEN --body "$(fly tokens create deploy -x 999999h)"
```

After that, **pushing to `main` deploys**. There is deliberately no
`make deploy` — two paths to production that can disagree about what's running
is worse than one slow one. Run `make deploy-check` first to verify tests,
vet, the frontend build, and a clean tree.

Gotchas worth knowing:

- **`min_machines_running = 1` must stay.** Everything necroLog does runs on
  timers. A scaled-to-zero machine doesn't tick, so you get no ingest and no
  alerts while the dashboard still loads fine for anyone who opens it.
- Credentials go through `fly secrets set`, never `fly.toml [env]` — that ends
  up in plain text in the deployed image config.
- The SQLite file lives on the volume at `/data`. Destroying the volume
  destroys all history; the game server's logs only go back to its last
  restart, so there is nothing to re-ingest from.

## Development

```bash
make test            # go test -race ./...
make kill-stale      # free port 8080 if a previous dev server is stuck
make sqlc            # regenerate query code after editing SQL
make discover        # list the live server's log files
make fixtures        # re-capture test fixtures after a game update
```

**Seeing data flicker in and out, or no backend logs?** You're probably
talking to a leftover server from a previous run that never released port
8080, while Vite keeps the frontend looking healthy. `make dev-backend` now
refuses to start when the port is taken; `make kill-stale` clears it.

Schema changes are new numbered files in `internal/repository/migrations/`.
Editing an already-applied migration is a startup error by design — the
checksum won't match.

Log parsers are tested against real captured lines in
`internal/ingest/logs/testdata/`. After a Project Zomboid update, run
`make fixtures`, diff against what's committed, and fix the parsers before
something silently stops matching.

## Documentation

- `docs/diagrams/ARCHITECTURE.md` — **start here.** Four diagrams: the whole
  data flow, why `log-archive` exists, the one-death-logged-twice trap, and
  what each source can and cannot tell us.
- `docs/DATA-SOURCES.md` — every log file and RCON command, with real sample
  lines, what v1 consumes, and what's deliberately left for later. Read this
  before building a feature that needs new server data.
- `CLAUDE.md` — architecture and the invariants that keep it correct.
