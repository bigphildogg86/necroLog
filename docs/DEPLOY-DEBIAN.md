# Debian Docker deployment

This deployment runs necroLog in Docker while Ollama runs directly on the
Debian host. It keeps SQLite on a persistent Docker volume, binds the dashboard
to host loopback, and can optionally mount the live Zomboid Logs directory
read-only.

It does not expose Ollama, RCON, Prometheus, the native metrics endpoint, or
the existing exporter publicly.

## 1. Prepare Ollama for private Docker access

Ollama commonly listens on `127.0.0.1`, which a bridged container cannot
reach. Bind it only to the Docker bridge address rather than `0.0.0.0`.

Find that address:

```bash
ip -4 addr show docker0
```

It is commonly `172.17.0.1`. Create a systemd override, replacing the example
address with the address shown on your host:

```bash
sudo systemctl edit ollama
```

```ini
[Service]
Environment="OLLAMA_HOST=172.17.0.1:11434"
```

Restart Ollama and confirm that it is not listening on the public interface:

```bash
sudo systemctl daemon-reload
sudo systemctl restart ollama
ss -ltnp | grep 11434
curl http://172.17.0.1:11434/api/tags
```

The `ss` output should name only the Docker bridge address. Do not add a public
firewall rule or Docker port publication for 11434.

Confirm that `qwen3.5:9b` appears in the `/api/tags` response. If it is missing,
pull it through the bridge listener (substitute the address found above):

```bash
OLLAMA_HOST=http://172.17.0.1:11434 ollama pull qwen3.5:9b
```

Confirm access through the same host-gateway name necroLog will use:

```bash
docker run --rm \
  --add-host host.docker.internal=host-gateway \
  curlimages/curl:8.11.1 \
  http://host.docker.internal:11434/api/tags
```

## 2. Install necroLog

After the reviewed Ollama branch is pushed to a repository you control, clone
that branch explicitly (or omit `--branch` after it has been merged to the
default branch):

```bash
mkdir -p ~/docker
cd ~/docker
git clone --branch YOUR_OLLAMA_BRANCH YOUR_REPOSITORY_URL necrolog
cd necrolog
umask 077
cp deploy/debian.env.example .env
chmod 600 .env
```

Edit `.env`:

```bash
nano .env
```

At minimum, set a strong dashboard password:

```env
DASHBOARD_PASSWORD=YOUR_LONG_RANDOM_PASSWORD
```

The Ollama settings are already arranged for the host service:

```env
OBITUARY_PROVIDER=ollama
OBITUARY_MODEL=qwen3.5:9b
OLLAMA_BASE_URL=http://host.docker.internal:11434
OLLAMA_THINK=false
OLLAMA_KEEP_ALIVE=10m
OLLAMA_REQUEST_TIMEOUT=3m
OBITUARY_MAX_TOKENS=512
```

If you already have an SFTP or FTP endpoint for the Zomboid logs, configure
the corresponding `FTP_*`, `PZ_LOG_DIR`, and `PZ_LOG_TZ` values. Leave
`FTP_HOST` empty to run without remote ingestion.

### Read live logs from the Docker host

Add the path and world identity to necroLog's `.env`. Use the Zomboid server's
actual log time zone.

```dotenv
PZ_LOG_HOST_DIR=/home/phil/docker/zomboid-server-docker/zomboid-data/Logs
PZ_WORLD_ID=rosewood-42
PZ_WORLD_NAME=Rosewood Build 42
PZ_LOG_TZ=America/New_York
LOG_ARCHIVE_DIR=
```

Use both Compose files when starting or updating necroLog.

```bash
docker compose -f compose.debian.yml -f compose.debian.local-logs.yml config --quiet
docker compose -f compose.debian.yml -f compose.debian.local-logs.yml up -d --build
```

The override enables local input and mounts only the specified log directory
at `/pz-logs` with a read-only bind. The directory must already exist and be
readable by the container. Without Compose, set `PZ_LOG_SOURCE=local` and
`PZ_LOCAL_LOG_ROOT` to the absolute path visible to the necroLog process.
Use the base Compose file by itself for FTP/SFTP. With local logs enabled,
include both `-f` arguments in the remaining Compose commands in this guide.

On **System**, run **log-sync** and check that it reports newly ingested events.
Run it again on the same unchanged files to verify that it reports zero new
events. The existing filename and byte-offset checkpoint is reused. Project
Zomboid's timestamped log filenames distinguish server startups. Reusing a
filename for unrelated content can cause records at already-seen offsets to
be skipped. When changing saves, select the corresponding `PZ_WORLD_ID` and
ensure the mounted directory contains that save's logs before restarting
necroLog. Leave `LOG_ARCHIVE_DIR` empty in local mode.

### Import the historical archive

Back up SQLite before starting an image with migration 0006 or importing logs
into an existing database. To roll back to an older image, restore that
pre-upgrade backup before starting it. This also rolls back the archive data
and any other records added after the backup.

Set the archive host path in necroLog's `.env`. This example also sets the
time zone used by the game server that generated the archived logs.

```dotenv
PZ_ARCHIVE_HOST_DIR=/home/phil/docker/zomboid-log-archive
PZ_ARCHIVE_IMPORT_INTERVAL=0s
PZ_LOG_TZ=Europe/Berlin
```

Include the archive override alongside the base file. Add
`-f compose.debian.local-logs.yml` as well if you also use live local logs.

```bash
docker compose -f compose.debian.yml -f compose.debian.archive-import.yml config --quiet
docker compose -f compose.debian.yml -f compose.debian.archive-import.yml up -d --build
```

The override mounts the archive read-only. Without Compose, set the absolute
`PZ_ARCHIVE_IMPORT_ROOT` visible to necroLog. The importer reads
`*_user.txt` and `*_PerkLog.txt` files directly inside `<world>/<startup>/`.
It skips nested folders such as `logs_*` because rotated logs can carry over
from another world. To import a rotated file whose world and startup you can
verify, copy it into that world's startup folder in a separate import tree.
World folder names are case-sensitive IDs such as `FirstLive` and `servertest`.
Set the live `PZ_WORLD_ID` to the matching folder name so overlapping live
records can be deduplicated. Existing records keep their stored world IDs,
so use a fresh test database to verify corrected attribution after an earlier
backfill.

On **System**, run **archive-import** and check **Ingest history** for the
batch's event count. A second run on the same unchanged archive reports zero
new events. Historical deaths never trigger an obituary or Discord delivery.
To inspect a world other than the active one, use the existing read API, for
example `/api/players?world=servertest`.

Progress commits with each batch. An incomplete final line stays pending
until it is completed. If previously imported bytes were edited or truncated,
the job reports the affected file and preserves its checkpoint. Restore the
original archived copy before rerunning. If a file conflicts with the live
event at the same filename and byte offset, first check that the log belongs
to the correct world and that both sources use the same `PZ_LOG_TZ`.

### Recover previously skipped skill changes

Log Sync applies each `[Level Changed][perk][level]` record to the survivor's
life using the log timestamp and selected world. To recover changes that an
older version skipped, stage a separate archive tree with paths such as
`<world>/skill-backfill-<startup>/*_PerkLog.txt`. Use a new startup directory
name because checkpoints are keyed by world and relative path. Copy only
complete lines containing `[Level Changed][` from perk logs with verified
world ownership. Keep each original log line intact, including its timestamp.

Point a test instance at the staged archive with the same `PZ_LOG_TZ` as its
live Log Sync and run **archive-import**. Use an instance that already has the
world's snapshots and death history, so recovered changes have the right
life boundaries. The importer deduplicates a skill change across live and
archive copies within the same world. Check the survivor's current and past
lives and rerun the import to confirm it adds zero new records.

World telemetry reports the in-game calendar date and whole days elapsed
since the apocalypse when the matching Build 42 companion mod is installed.
The game uses completed world-age days plus 30 days per sandbox month of
`TimeSinceApo`. The first day therefore shows zero elapsed days on a
standard start. Older world readings still show their recorded clock and
weather fields.

### Exclude administrative characters

Set `PZ_EXCLUDED_PLAYERS=admin` for a deployment whose Zomboid administrator
uses the account name `admin`. Use a comma-separated list for multiple
accounts. Matching uses the exact account username, ignoring case. This setting
applies to every world. Existing history is hidden from necroLog views and
reports, and Log Sync, archive import, and RCON skip new player records for
those accounts. Clearing the setting makes stored history visible again.
Prometheus may still include administrators in counts supplied by the game.

### Optional survivor collector for Build 42

Stage the modified companion mod on a dedicated test world before changing a
Workshop item. Keep Lua verification on and install the same local mod files on
each test client. To opt in, put `necrolog-survivor-telemetry.txt` in the game
server's Zomboid cache directory. Add one setting per line from `injuries=true`,
`travel=true`, `xp=true`, `recipes=true`, `occupation=true`, and `media=true`.
Omit a setting to leave that collector off. Restart only the test game server
after changing the file. Use a read-only log mount for necroLog.

Samples are checked every 15 seconds. XP and recipes require two observations
of the same online character. An initial observation supplies the baseline.
Travel modes are sampled presence. A media training record requires the
game's media handler to mark the line known and award XP or learn a recipe.
This signal can come from TV, VHS, or another device, so it does not identify
a television program. Media XP can also be included in a sampled perk XP gain.

Log Sync stores these observations with the active world and uses the existing
life boundaries for survivor views. Injury counts require a signed-in admin
and stay outside public activity, stored report evidence, and Ollama prompts.
Use the private panel to compare the server sample with the in-game health
screen before relying on the readings. Native skill changes and combat
clusters work without the optional mod. Combat clusters use recorded hits on
the same player within 24 tiles, up to five minutes apart overall, with no
gap longer than 90 seconds. The highlight is a cluster of observations rather
than a count of kills or attackers.

### Enable world metrics

Add these variables to the test instance's environment:

```dotenv
PROMETHEUS_URL=http://pz-prometheus:9090
PROMETHEUS_JOB=pzserver
```

Attach the test container to the private Docker network shared with
`pz-prometheus`. For example, add an external network to a test Compose
override alongside the existing default network:

```yaml
services:
  necrolog:
    networks:
      - default
      - pz-metrics
networks:
  pz-metrics:
    external: true
    name: zomboid-server-docker_pz-internal
```

Use the Prometheus container port `9090` on that network. The dashboard can
keep its normal loopback binding. The scrape job must attach a case-sensitive
`world` label matching the necroLog world ID. The Build 42 native metrics job
scrapes port `9105`. Keep the exporter and metrics ports private.

Open the dashboard and select a world. The **World metrics** section updates
live values every 30 seconds and offers one-hour, 24-hour, and seven-day
history. Older worlds show empty periods where Prometheus collected no labeled
samples. CPU shows CPU cores used on average over five minutes. Memory is
resident process memory in GiB. Clearing `PROMETHEUS_URL` disables the section.

### Enable the movement map

Set `PZ_MOVEMENT_MAP_ENABLED=true` on the test instance. Open **Movement**,
select a world and survivor, and choose a one-hour, 24-hour, or seven-day
window. **Through** lets you inspect a window ending on an earlier date.
Drag to pan, use the zoom or **Fit** controls, and scrub the observation
timeline to inspect recorded locations. The map uses an X/Y tile grid
with X increasing right and Y increasing down.

The native scrape job provides `player_x` and `player_y`. necroLog pairs
coordinates from the same scrape and breaks trails when successive samples
are more than 60 seconds apart. The map matches the native player name to
the survivor's stored display name and requires the selected world's label.
Log observations are individual markers. Worlds with no Prometheus position
history can still show points from imported logs. RCON and game-save mounts
are unnecessary for the map.

Keep the test dashboard loopback-bound or authenticated. Player coordinates
are visible to anyone who can open the dashboard.

Open **Survivors** and check individual names, or choose **All survivors** to
display the selected world's full roster. Trails and log markers use the
colors shown in the survivor legend.
**Fog of war** reveals an estimated 42-tile radius around the displayed paths
and log observations through the current replay time. The fog breaks across
the same gaps as the trails. The radius represents coverage estimated from
position samples. The dashboard has no per-tile line-of-sight observations.

#### Enable the installed game tiles

For automatic terrain, mount a read-only copy of the installed game's
`media/maps/Muldraugh, KY/pyramid.zip`. Set `PZ_BASEMAP_PYRAMID` to its
container path and `PZ_BASEMAP_WORLDS` to the comma-separated IDs of the
worlds that use that base map. The package contains the game tile bounds,
so no manual calibration is needed. Keep the asset outside Git and serve it
only from your private dashboard. A mod that changes terrain may require
a different basemap.

An operator-provided tile archive can optionally include a root-level
`labels.json`. The `scripts/export-map-labels.py` utility takes the installed
map directory, its language's `MapLabel.json`, and an output path. Add the
output to a copy of the tile archive. The movement map shows the **Labels**
toggle for worlds assigned that archive. Street names appear as you zoom in.

### Check player presence with RCON

On the test instance, join the game server's private Docker network and set
`RCON_HOST=pz-server`, `RCON_PORT=27015`, and the existing server password
through your local secret configuration. Set `RCON_POLL_INTERVAL=30s` for
testing. Keep the RCON port on the private network.

Run **rcon-poll** from **System** for an immediate check. The Dashboard roster
and the active world's Survivors and survivor detail pages refresh their
presence data every 15 seconds. Historical worlds keep their historical view.

### Preview a session recap with Ollama

On the test instance, set `PZ_SESSION_RECAP_PREVIEW_ENABLED=true` and configure
the private `OLLAMA_BASE_URL`. The preview uses the model, thinking, token, and
timeout settings on **System**. In **Session recap**, choose a world from the
**World** menu and pick a date in your browser's time zone. Add a **Through**
date to include more than one day, up to 31 calendar days. The last day is
included in full, including on daylight saving time changes.

The preview selects up to three deaths, three skill snapshots, and two character
creations from the entire window. It favors different survivors and deaths
with recorded details. The fact bundle also includes window-wide totals for
deaths, character creations, and recorded zombie hits. Deaths use the merged records and include coordinates, recorded
survival time, and confirmed PvP when available. Skills are the highest four
positive levels in each survivor's latest in-range snapshot. Zombie attacks
are recorded hits on survivors, aggregated by survivor. Connections and
disconnections appear as brief totals. The preview displays the exact JSON supplied to
Ollama alongside its recap. Chat and raw log payloads are excluded. An empty
range skips inference. If generation fails, the preview still shows a recap
of recorded gameplay highlights and the fact bundle. A preview saves no report
and creates no Discord notification.

Set `PZ_REPORT_MOVEMENT_ENABLED=true` to add movement highlights to session
recaps using the configured Prometheus player positions. NecroLog ranks up
to three routes from at most 12 candidates in the selected world. Distances
are estimates in game tiles along paired scrapes. They exclude gaps longer
than 60 seconds, overlapping segments, and jumps faster than 45 tiles per
second. A route includes its first and last counted tiles. If some queries
fail or the candidate list is capped, the bundle marks the coverage partial.
Sparse log markers do not contribute to travel distances.

### Schedule reports and route delivery

For optional zombie kill totals at death, use the [Build 42 telemetry
mod](../deploy/zomboid-necrolog-mod/README.md). It writes to the same Logs
directory that necroLog already reads. Install the matching mod package on
the game server and clients with Lua verification enabled.

Choose **Daily obituaries** in the report preview and pick a calendar day
to see the full saved obituaries and recorded details when no obituary is
available. Discord fits the write-ups into its embed and links to each full
obituary when `PUBLIC_BASE_URL` is configured. It needs no Ollama call. Historical
deaths are available in the preview.

Set `PZ_DAILY_OBITUARIES_ENABLED=true` to save one digest for the previous
calendar day of the active ingest world, starting 15 minutes after midnight
in `PZ_DAILY_OBITUARIES_TIME_ZONE` (UTC by default). Empty days and imported
deaths do not produce scheduled posts. Enable Discord separately with
`PZ_DAILY_OBITUARIES_DISCORD=true` and optionally provide a specific destination
through `PZ_DAILY_OBITUARIES_WEBHOOK_URL`. Without a digest-specific URL, the
default Discord destination is used. If notification kinds are explicitly
allowlisted, include `report.daily-obituaries`.

To use an existing Discord bot account as the default destination, leave
`DISCORD_WEBHOOK_URL` empty, set `DISCORD_BOT_CHANNEL_ID` to the destination's
numeric ID, and set `DISCORD_BOT_TOKEN_FILE` to a private file mounted read-only.
The bot needs **View Channel**, **Send Messages**, and **Embed Links** there.
The token file contains only the bot token. It is read on startup, so recreate
the service after replacing it. Existing per-report webhook overrides still
take priority. Use `NOTIFY_ENABLED_KINDS` to limit bot delivery to obituary and
report events if the channel is dedicated to news.

The preview supports session recaps, survivor journals, newspapers, and weekly
reports. Scheduled reports use the active ingest world and appear under
**Saved reports** for that world. Each type has its own configuration prefix:
`PZ_REPORT_SESSION_RECAP`, `PZ_REPORT_SURVIVOR_JOURNAL`,
`PZ_REPORT_NEWSPAPER`, or `PZ_REPORT_WEEKLY_REPORT`.

Set `PZ_REPORT_SCHEDULE_TIME_ZONE` to an IANA time zone such as
`America/New_York` to schedule by local calendar days. With this setting,
`24h` reports cover the last completed day by default and `168h` reports
cover the last Monday-through-Sunday week. Calendar lookbacks must be whole
days. Set a delay after midnight to spread generation across the morning.

Append the following suffixes to a prefix to configure that report:

| Suffix | Example | Behavior |
| --- | --- | --- |
| `_INTERVAL` | `24h` | Set to a positive duration to schedule the report. Defaults to zero (disabled). Without a schedule time zone, reports use the last completed UTC period. |
| `_LOOKBACK` | `24h` | Amount of evidence before the period end. Defaults to 24 hours, or 168 hours for a weekly report. |
| `_SCHEDULE_DELAY` | `30m` | With a schedule time zone, wait this long after the local period ends before generating the report. |
| `_FIRST_PERIOD_END` | `2026-12-18` | With a schedule time zone, ignore periods ending before this local date. For a daily report this example first covers December 17. |
| `_PERSONA` | `Plainspoken local reporter` | Optional editorial voice. |
| `_MODEL` | `qwen3.5:9b` | Optional override of the dashboard Ollama model. |
| `_MAX_TOKENS` | `384` | Optional override of the dashboard output token limit. |
| `_DISCORD` | `false` | Set to true to queue successful scheduled reports for delivery. Defaults to false. |
| `_WEBHOOK_URL` | | Optional private destination for this type. If empty, delivery uses the existing default webhook. |

With a notification kind allowlist, include the relevant kind, for example
`report.session-recap`. A scheduled report captures its evidence and prompt
before asking Ollama. Failed generations retry against that evidence and fall
back to recorded counts after three failures. Previews, empty periods, and
facts-only results do not enqueue Discord messages.

### Read optional world time and weather

Set `PZ_WORLD_TELEMETRY_ROOT` to an absolute directory mounted read-only into
necroLog. Leave it empty until a telemetry producer is available. The reader
accepts one file per world, named `WORLD_ID.json`, and marks readings stale
after `PZ_WORLD_TELEMETRY_MAX_AGE` (default `5m`). The dashboard shows the
selected world's latest sample and its timestamp. A report includes a sample
only if its timestamp falls within the selected window and is fresh at the
window end.

A companion producer should write to a temporary file and atomically rename it
to the final filename. Each sample must use schema version 1, identify the
same world as its filename, and have an RFC 3339 observation timestamp.
Game time uses a 24-hour `HH:MM` clock. Temperature is Celsius. Rain, fog,
and snow intensities are fractions from 0 to 1. Omit unavailable readings.

```json
{"version":1,"world":"FirstLive","observed_at":"2026-12-16T18:00:00Z","game_time":"09:30","temperature_c":12.2,"rain":0}
```

necroLog reads the companion output only. No game mod or telemetry producer is
installed by this configuration.

## 3. Validate and start

Ask Compose to render and validate the complete configuration before creating
anything:

```bash
docker compose -f compose.debian.yml config --quiet
```

Then build and start:

```bash
docker compose -f compose.debian.yml up -d --build
docker compose -f compose.debian.yml ps
docker compose -f compose.debian.yml logs -f necrolog
```

Expected startup logging includes:

```text
obituary generation enabled provider=ollama model=qwen3.5:9b
server listening addr=:8080
```

Check the health endpoint on the server:

```bash
curl http://127.0.0.1:8080/health
```

It should return `ok`.

## 4. Open the dashboard safely

The Compose file binds necroLog to server loopback. From your workstation,
open an SSH tunnel:

```bash
ssh -L 8080:127.0.0.1:8080 YOUR_USER@YOUR_SERVER
```

Then visit `http://127.0.0.1:8080`. For permanent remote access, put an HTTPS
reverse proxy in front of the loopback listener and set `PUBLIC_BASE_URL` to
that HTTPS origin. Keep `DASHBOARD_PASSWORD` configured.

Set `DASHBOARD_GUEST_VIEW=true` to let visitors browse the dashboard,
survivors, obituaries, Activity, movement, and saved reports without signing in.
System, report generation, obituary regeneration, raw event payloads, and
administrative APIs require the dashboard password. Guests can see player
names and any available movement paths and death locations. Steam IDs,
internal polling errors, and saved report fact bundles are omitted for guests.
The setting defaults to `false` and requires a nonempty `DASHBOARD_PASSWORD`.
Test guest and admin access over the existing tunnel before adding a public
HTTPS proxy.

## 5. Test Ollama through necroLog

Once player data exists, open the System page, choose an obituary persona and
player, select `ollama`, and use **Preview**. Before previewing, the **Ollama
provider** panel can change the model name, maximum output tokens, request
timeout, keep-alive, and thinking mode. Saved values are stored in necroLog's
SQLite database and apply to both previews and scheduled obituaries immediately.
Use **Reset to environment defaults** to remove them. The model is a free-text
name and must already appear in `ollama list`; necroLog does not pull models.
`OLLAMA_BASE_URL` remains environment-only.

A preview calls the same provider as the scheduled obituary job but writes no
death, obituary, event, or notification row.

If generation fails, test from inside the running container:

```bash
docker compose -f compose.debian.yml exec necrolog \
  wget -qO- http://host.docker.internal:11434/api/tags
```

## Operations

View status and logs:

```bash
docker compose -f compose.debian.yml ps
docker compose -f compose.debian.yml logs --tail=200 necrolog
```

Update after pulling a reviewed revision:

```bash
git pull --ff-only
docker compose -f compose.debian.yml up -d --build
```

### First world-aware upgrade

Migration 0005 rebuilds the history tables to add world-scoped keys. Before
the first upgrade containing that migration, set the final `PZ_WORLD_ID` and
`PZ_WORLD_NAME`, stop necroLog, and make an offline copy of SQLite. Restoring
that copy is the rollback path; an older image must not run against the new
schema.

```bash
docker compose -f compose.debian.yml build necrolog
docker compose -f compose.debian.yml stop -t 30 necrolog
mkdir -p backups
chmod 700 backups
NECROLOG_VOLUME=necrolog_necrolog-data
NECROLOG_VOLUME_PATH=$(docker volume inspect "$NECROLOG_VOLUME" --format '{{.Mountpoint}}')
BACKUP_NAME="necrolog-pre-world-$(date -u +%Y%m%dT%H%M%SZ).db"
sudo cp "$NECROLOG_VOLUME_PATH/necrolog.db" "backups/$BACKUP_NAME"
sudo chown "$(id -u):$(id -g)" "backups/$BACKUP_NAME"
chmod 600 "backups/$BACKUP_NAME"
sqlite3 "backups/$BACKUP_NAME" 'PRAGMA integrity_check; PRAGMA foreign_key_check;'
docker compose -f compose.debian.yml up -d necrolog
```

After startup, verify that migration 5 is recorded, every reference resolves,
and the active identity matches the configured world:

```bash
sudo sqlite3 "$NECROLOG_VOLUME_PATH/necrolog.db" '
SELECT version, name FROM schema_migrations WHERE version = 5;
SELECT id, name, legacy_seed FROM worlds ORDER BY id;
SELECT singleton, world_id FROM active_world;
PRAGMA foreign_key_check;
'
curl --fail http://127.0.0.1:8080/health
```

`PRAGMA foreign_key_check` must return no rows. Compare row counts for
`events`, `players`, `sessions`, `deaths`, `skill_levels`, `skill_events`,
`server_pings`, `ingest_files`, `ingest_runs`, `notifications`, and
`obituaries` with the backup before accepting the rollout.

To roll back, stop necroLog, restore the offline database copy, remove the WAL
sidecars, and start the previously tested image:

```bash
docker compose -f compose.debian.yml stop -t 30 necrolog
sudo cp "backups/$BACKUP_NAME" "$NECROLOG_VOLUME_PATH/necrolog.db"
sudo rm -f "$NECROLOG_VOLUME_PATH/necrolog.db-wal" "$NECROLOG_VOLUME_PATH/necrolog.db-shm"
sqlite3 "$NECROLOG_VOLUME_PATH/necrolog.db" 'PRAGMA integrity_check; PRAGMA foreign_key_check;'
```

Stop without deleting SQLite data:

```bash
docker compose -f compose.debian.yml down
```

Do not add `--volumes` unless you intentionally want to delete the necroLog
database.
