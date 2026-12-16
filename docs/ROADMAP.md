# necroLog extension roadmap

## Purpose

This roadmap extends necroLog without replacing its Go service, React dashboard,
SQLite database, scheduler, or database-backed notification outbox. Work is
split into reviewable pull requests. Only the native Ollama provider milestone
is in scope for the first implementation pass; every later milestone remains
blocked until that provider has been tested and reviewed.

Target deployment assumptions:

- Debian Docker host running Project Zomboid Build 42.23.
- Interchangeable worlds under `~/docker/zomboid-server-docker/`.
- Historical logs under `~/docker/zomboid-log-archive/`, grouped by world and
  server startup.
- Prometheus on host port 9095 (`pz-prometheus`), with the active world carried
  as a metric label.
- Zomboid native metrics on 9105, the existing exporter on 9401, and RCON on
  the internal-only port 27015.
- Ollama is the only model service required by this deployment, initially with
  `qwen3.5:9b`.

## Existing architecture and extension seams

The current application already has most of the seams needed for incremental
extension:

- `cmd/server` composes configuration, scheduled jobs, API handlers, data
  sources, the obituary generator, and notification sinks.
- `internal/config` loads environment configuration and treats missing optional
  integrations as disabled rather than fatal.
- `internal/ingest/files.Source` is a read-only log source abstraction currently
  implemented by FTP and SFTP. `LogSyncer` checkpoints complete lines by file
  name and byte offset.
- `internal/ingest/logs` parses the Build 42 `_user.txt` and `_PerkLog.txt`
  families. Raw events use `(source, source_ref)` as an idempotency key, and the
  death merge window reconciles the same death reported by both families.
- `internal/repository` embeds ordered SQLite migrations. The checked-in sqlc
  query implementations and models are part of the repository and must be
  regenerated or updated in the same pull request as schema/query changes.
- `internal/llm.Provider` isolates model vendors from obituary prompt building.
  Anthropic uses its SDK; xAI uses a small HTTP adapter. The admin test handler
  can select a provider for a one-off, write-free preview.
- `internal/obituary` builds a fact-only profile and frames log/player strings
  as untrusted data. Generated text is stored with provider/model provenance.
- `internal/notify` persists notifications to an outbox with a unique
  `dedupe_key`; the dispatcher retries transient sink failures. The admin
  preview deliberately bypasses the outbox so a test cannot consume a real
  occurrence's dedupe key.
- Tests use Go's standard test package, temporary SQLite databases, fake
  providers/sinks, and `httptest` servers. CI runs `go test -race ./...` and the
  frontend production build.

## Cross-cutting rules

Every milestone must preserve these constraints:

1. Game saves and live game files are never written. All game-data mounts are
   read-only and RCON remains constrained to its existing read-only allowlist.
2. RCON, Prometheus, exporter, and Ollama endpoints stay on the Docker network
   or host loopback. The public HTTP router never proxies them.
3. New features default off unless they preserve an existing default. Existing
   FTP/SFTP, cloud LLM, Discord, and single-world deployments remain valid.
4. A world is a stable configured identity, not a directory basename guessed
   at query time. Every imported fact records its world before multi-world
   features are enabled.
5. Historical imports may populate facts and projections but never enqueue
   real-time notifications. Repeating an import must be a no-op.
6. Player names, chat, log lines, and server-provided strings are untrusted.
   They remain data-delimited, sanitized, and separate from system
   instructions. Discord mentions remain suppressed.
7. AI prose must be traceable to a stored fact snapshot and provider/model.
   Unknown facts are omitted, not inferred. Reports should expose their time
   range and source coverage.
8. Each pull request includes focused automated tests, migration/rollback
   considerations, configuration examples, and deployment notes.

## Milestones and pull-request plan

### PR 1 — Native Ollama obituary provider

Status: first implementation milestone.

Add `ollama` to the existing `llm.Provider` registry using Ollama's local
non-streaming `/api/chat` endpoint. Send the existing persona as the system
message and the existing fact-framed obituary prompt as the user message. The
provider is keyless, defaults to `qwen3.5:9b`, accepts a configurable base URL,
honors the existing token ceiling through `options.num_predict`, records the
model returned by Ollama, and maps transport/429/5xx failures into the existing
retry protocol.

Wire the same provider into scheduled obituary generation and the admin
preview/provider override. Update the sample configuration and operator docs.
No schema or frontend-specific change is required: the existing provider list
feeds the dropdown and obituary rows already store provider/model provenance.

Acceptance checks:

- Request-shape, response, refusal/empty response, retry classification, base
  URL, provider registry, default model, and keyless construction tests.
- Configuration tests proving Ollama enables generation without an API key and
  existing providers still require their keys.
- Existing obituary generation and admin preview tests continue to pass.
- `go test -race ./...`, `go vet ./...`, and the React production build pass.
- Deployment smoke test against a real `qwen3.5:9b` instance remains a review
  gate before any later milestone begins.

### PR 2 — World identity foundation

Add an explicit `worlds` table and world foreign keys to events, players,
sessions, deaths, skill snapshots, ingest checkpoints/runs, and report records.
For backward compatibility, migrate existing rows to one configured/default
world. Change identity and dedupe constraints so the same Steam ID, filename,
offset, or timestamp can safely exist in different worlds.

Expose an active-world selector/filter in APIs without removing existing
response fields. Add migration tests starting from each prior schema version,
same-player-in-two-world tests, and query tests proving no cross-world joins.

### PR 3 — Read-only local filesystem ingestion

Implement `internal/ingest/files.Source` for a local directory using only
open/stat/read operations. Add configuration for source type and root, preserve
FTP/SFTP defaults, reject traversal and symlink escapes, and document a Docker
read-only bind mount from `~/docker/zomboid-server-docker/`.

Keep current complete-line checkpoint behavior and Build 42 parsers. Test file
growth, truncation/restart, rotation, permissions, traversal, and read-only
operation with fixtures.

### PR 4 — Historical archive backfill

Add a separately configured manual/scheduled import job for
`~/docker/zomboid-log-archive/<world>/<startup>/...`. Give each archive file a
stable world-relative identity plus content metadata, store import progress,
and feed lines through the same parsers/projection transactions as live ingest.

Introduce an explicit ingest mode (`live` versus `historical`) at the producer
boundary. Historical mode must never enqueue notification rows, even when it
discovers a death. Existing event uniqueness plus world/file/offset identity
provides replay dedupe. Test repeated and interrupted imports, overlapping live
and archive data, changed files, two worlds with identical filenames, and zero
notification side effects.

### Dashboard world picker

Ship a small dashboard follow-up before Prometheus integration. Default to the
active ingest world and show its name. Let users select an imported world from
`/api/worlds` and carry that selection through dashboard summaries, Players,
player details, Activity, and Obituaries using the existing `world` filters.
Keep the selected world in the URL so links, reloads, and browser navigation
preserve the view. Label historical views and keep live server status tied to
the active world.

Selecting a world changes the displayed records only. Verify that two worlds
with the same player ID stay separate and that browsing an imported world
leaves the configured ingest target in place.

### PR 5 — Prometheus integration

Show live and historical player count, loaded zombies, server memory, and CPU
for the selected world using a read-only Prometheus HTTP client. Query fixed
PromQL templates with exact `world` and scrape-job labels. Use bounded ranges
and keep Prometheus as the history store for this dashboard. Revisit scheduled
caching when recurring reports need persisted samples.

Configure the internal URL (for example, `http://pz-prometheus:9090`). Cover
range limits, timeouts, missing series, label isolation, counter resets, and
disabled or unreachable Prometheus. Use the existing world-labeled native
scrape target.

### PR 6 — Historical/live dashboards and movement maps

Add a world-aware movement API and React map using native Prometheus X/Y samples
and coordinate-bearing activity logs. Start with a game tile coordinate grid.
Add a separately provisioned, versioned basemap when appropriate assets are
available. Keep the dashboard independent of live map/save files. Downsample
paths server-side and bound time ranges and point counts. Show gaps and
distinguish sampled trails from individual log observations.

Test coordinate transforms, world filtering, downsampling, paging, empty
ranges, and frontend rendering at desktop/mobile sizes.

### PR 7 — Grounded AI report framework

Generalize the obituary generator into typed report jobs for session recaps,
survivor journals, newspapers, and weekly reports. Build a deterministic fact
bundle first, persist that bundle (or its canonical hash and referenced rows),
then ask the configured provider to narrate only those facts. Give each report
type an independent enable flag, schedule, persona, model/token limit, and
lookback window.

Keep untrusted chat/log text in delimited data sections, cap and redact it, and
never interpolate it into system instructions. Validate generated output size
and required structure, record provider/model/prompt version/source window,
and provide a fact-only fallback. Tests must prove world/time isolation,
unknown-fact omission, hostile-text containment, deterministic source
selection, retry behavior, and idempotent regeneration.

### PR 8 — Discord report delivery

Represent reports as new notification kinds and enqueue them through the
existing outbox only after their database transaction commits. Use stable
dedupe keys based on world, report type, and canonical period. Add per-kind
Discord routing/configuration while preserving the current single-webhook
behavior as the default.

Test duplicate scheduler runs, retry after partial failure, historical report
generation with delivery disabled, mention suppression, payload limits, and
preview delivery that cannot reserve production dedupe keys.

### PR 9 — Optional world time and weather telemetry

Prefer existing metrics when they expose trustworthy world clock/weather data.
If they do not, define a separate, opt-in companion-mod file format written by
the game and mounted read-only into necroLog. Do not parse saves and do not add
mutating RCON commands. Version and timestamp telemetry records and mark stale
values in APIs/reports.

Test format versioning, malformed/partial writes, stale samples, world switches,
disabled telemetry, and report behavior when telemetry is absent.

## Deployment shape

The intended Docker deployment uses an internal network for necroLog, Ollama,
Prometheus, exporters, and the game server. Only the necroLog dashboard/HTTP
port and Discord's outbound HTTPS traffic require external access. Suggested
mounts are:

- application database/data volume: read-write;
- active Zomboid log root: read-only;
- historical archive root: read-only;
- optional static map assets: read-only.

Do not publish 27015, 9095, 9105, 9401, or Ollama's 11434 to the public
interface. When necroLog runs in a container and Ollama runs on the host, use a
host-gateway/internal address in `OLLAMA_BASE_URL`; `localhost` inside the
container refers to the container itself.

## Review gate

After PR 1, stop. Review its request format, timeout/retry behavior, prompt
separation, configuration compatibility, and real-model output against local
`qwen3.5:9b`. Merge or revise that milestone before starting world schema,
ingestion, Prometheus, map, report, Discord, or telemetry work.
