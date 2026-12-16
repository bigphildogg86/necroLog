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
  (SFTP/FTP)                        └──> deaths ──> obituary-generate ──> LLM
                                                          │
                                    notifications (outbox) ──> drain ──> Discord
```

Five background jobs, all visible and manually triggerable on the System page:

| Job | Default | What it does |
|---|---|---|
| `rcon-poll` | 60s | Live player list, uptime timeseries, server up/down alerts |
| `log-sync` | 5m | Tails log files past a byte checkpoint; sessions, deaths, skills |
| `log-archive` | 6h | Mirrors raw log files locally before the game server rotates them |
| `obituary-generate` | 30s | Writes up settled deaths and queues the announcement |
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
- **Local logs** — set `PZ_LOG_SOURCE=local` and the absolute
  `PZ_LOCAL_LOG_ROOT` on the machine running necroLog, or use the Debian
  Compose override for a read-only bind mount.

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
| `DATABASE_PATH` | Must be absolute and on the mounted volume in production (`/data/necrolog.db`). A relative path lands on ephemeral container storage and is destroyed by every deploy; startup rejects one when `ENV=production`. |
| `PZ_WORLD_ID` / `PZ_WORLD_NAME` | Stable identity and label for the active save. Existing rows are assigned to this identity on the first world-aware startup; later changes create a separate world without relabelling history. |
| `OBITUARY_MAX_DEATH_AGE` | Deaths older than this are marked skipped, never announced. Keeps a fresh or restored database from replaying its whole death history into Discord. |
| `PZ_LOG_TZ` | Log lines carry no UTC offset. A wrong value shifts the whole timeline with no parse error. `UTC` is right for IndifferentBroccoli. |
| `FTP_PROTOCOL` / `FTP_PORT` | An sftp host left on the ftp default gets dialled on port 21 and fails slowly. |
| `PZ_LOG_SOURCE` / `PZ_LOCAL_LOG_ROOT` | Set `local` and an absolute log directory to opt in. The default `remote` uses the existing FTP/SFTP settings. |
| `PZ_ARCHIVE_IMPORT_ROOT` / `PZ_ARCHIVE_IMPORT_INTERVAL` | Import a world-organized archive separately from live ingestion. Leave the root empty to disable it. The default interval is manual only. |
| `NOTIFY_ENABLED_KINDS` | Allowlist of alerts to deliver. Empty means all of them. |
| `PUBLIC_BASE_URL` | Without it, Discord embeds drop their links rather than shipping broken ones. |
| `OBITUARY_PROVIDER` | `anthropic`, `xai`, or keyless local `ollama`. Cloud providers read their own key. |
| `OLLAMA_BASE_URL` | Ollama's private native API URL. Defaults to `http://localhost:11434`; containers normally need an internal service or host-gateway address. |
| `OLLAMA_THINK` / `OLLAMA_KEEP_ALIVE` | Local generation defaults to no reasoning trace and keeps the model resident for 10 minutes to reduce obituary latency. |
| `OLLAMA_REQUEST_TIMEOUT` | Maximum wait for a local generation; defaults to 3 minutes for consumer GPUs. |
| `DISCORD_TEST_WEBHOOK_URL` | A dev channel for the test harness. Not a second sink — live traffic is never mirrored to it. |

## Notifications

Alerts go through a database-backed outbox before any network call. Producers
enqueue inside the same transaction as the fact that produced them, so a crash
or a deploy between "death recorded" and "death announced" loses nothing and
never double-posts.

Event kinds: `player.death`, `player.obituary`, `player.join`, `player.leave`,
`server.up`, `server.down`, `ingest.failed`. Adding a channel means
implementing `notify.Sink`; enabling an alert is a config change.

Set `DISCORD_WEBHOOK_URL` to turn on delivery. With it unset, events are still
recorded — you just get no messages.

## Obituaries

A death can be announced as a short written obituary in a persona you configure
on the System page, posted under that persona's own name and avatar.

Set `ANTHROPIC_API_KEY` or `XAI_API_KEY` (matching `OBITUARY_PROVIDER`) to use a
cloud provider. For local generation, set `OBITUARY_PROVIDER=ollama`, point
`OLLAMA_BASE_URL` at the private Ollama service, and optionally override the
default `qwen3.5:9b` model with `OBITUARY_MODEL`. The `obituary-generate` job gathers what the server knows about the
player — playtime, sessions, best skills, how this death compares to their
previous ones — asks the model for a headline and a few sentences, and queues
the result. The persona's avatar shows inside the embed as well as beside the
message.

The headline is written per death, so the channel does not read as a wall of
"X has died". When no model wrote one, a static pool supplies it instead.

Ollama uses the native non-streaming `/api/chat` endpoint. Do not publish port
11434 to the internet; necroLog only needs outbound access to it on loopback or
the private Docker network. On the System page, **Ollama provider** can persist
runtime overrides for the model name, output-token limit, timeout, keep-alive,
and thinking mode. These take effect on the next preview or scheduled obituary;
**Reset to environment defaults** removes the overrides. The base URL remains
environment-only. A model name is free text but must already exist in Ollama —
necroLog never pulls models automatically.

The System page's preview can select Ollama and exercise the same persona and
fact-grounded prompt without writing a death, obituary, event, or notification
row.

Everything degrades to the plain embed:

- Missing cloud API key, or no persona configured → the terse embed, exactly as before.
- The model refuses, errors repeatedly, or returns nothing → the terse embed.

A death is announced once, as one or the other. It is never silently dropped.

Two details worth knowing:

- Generation waits ~10s after a death before running, because the same death is
  logged twice by two different files and only the merged record carries both
  the PvP flag and the hours survived.
- Player names are attacker-controlled — a player picks their own — so they
  reach the model inside a delimited block marked as data, with the delimiter
  and control characters stripped, and Discord mentions disabled regardless.

### Testing it

The System page has a harness: pick a player, optionally override the death
details, and either **Preview** (generate and show the prompt, the prose, and
the exact Discord payload, posting nothing) or **Send to dev channel**. You can
also override the provider per run, to compare provider voices.

Nothing the harness does is recorded — no death, no obituary, and nothing in
the outbox. That last one matters: a test event written to the outbox would
claim that death's dedupe key and silently swallow the real alert later.

Posting to the live channel is possible but requires an explicit confirmation.

## API

All under `/api`, behind `RequireAuth` (a pass-through when
`DASHBOARD_PASSWORD` is unset) except the first row:

| Route | Returns |
|---|---|
| `GET /auth/me`, `POST /login`, `POST /logout` | Session handling |
| `GET /stats` | Dashboard summary counts |
| `GET /worlds` | Configured world identities and the active ingest world |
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

Dashboard read endpoints accept an optional `world=<id>` query parameter. If
it is omitted they read the active configured world. The filter is read-only:
it never changes which world background jobs ingest into, and an unknown ID
returns `404`.

Use the dashboard’s **World** picker to browse imported worlds. The selected
world stays in links and across reloads. The picker defaults to the active
ingest world and labels historical views. System jobs and live server status
still use the configured active world.

## Deploying on Debian with Docker

The self-hosted deployment keeps SQLite on a persistent volume, connects to a
host Ollama service over the private Docker bridge, binds the dashboard to
loopback, and supports an optional read-only mount of the live Logs directory. See
[`docs/DEPLOY-DEBIAN.md`](docs/DEPLOY-DEBIAN.md).

## Deploying to Fly.io

```bash
fly launch --no-deploy          # first time only
fly volumes create necrolog_data --size 1 --region lax
fly secrets set \
  RCON_HOST=... RCON_PASSWORD=... \
  FTP_HOST=... FTP_USER=... FTP_PASS=... \
  DASHBOARD_PASSWORD=... DISCORD_WEBHOOK_URL=... \
  ANTHROPIC_API_KEY=...          # or XAI_API_KEY, matching OBITUARY_PROVIDER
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
- **The reverse also holds: a secret shadows the same name in `fly.toml [env]`,
  silently. Never bulk-import `.env` into `fly secrets`.** Nothing is logged and
  nothing appears on screen to say the file's value was ignored, so uploading
  local defaults overwrites production config invisibly. This happened here:
  `DATABASE_PATH=necrolog.db` went up as a secret and every deploy destroyed the
  database. Non-secret settings belong in `fly.toml [env]` and nowhere else.
- The SQLite file lives on the volume at `/data`. Destroying the volume
  destroys all history; the game server's logs only go back to its last
  restart, so there is nothing to re-ingest from.
- If data seems to reset, check the resolved path first: `fly logs | grep
  "opening database"` prints the absolute path the server actually opened.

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
