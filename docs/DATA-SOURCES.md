# Data sources

What the Project Zomboid Build 42 dedicated server exposes, what necroLog v1
consumes, and what is deliberately left on the table.

Everything here was captured from the live server on 2026-08-01 with
`go run ./cmd/discover`, not transcribed from documentation. B42's log layout
differs from B41's in ways that matter — `connections.txt` is new and
structured, `PerkLog.txt` carries deaths as well as skills, and several B41
files (`_map.txt`, `_item.txt`, `_admin.txt`) do not exist. Anything written
from memory would have silently matched nothing.

Fixtures live in `internal/ingest/logs/testdata/` and `internal/rcon/testdata/`.
They are real lines with IP addresses redacted to the `203.0.113.0/24`
documentation range.

**Re-run discovery after any game update:**

```bash
go run ./cmd/discover                                    # list only
go run ./cmd/discover -out /tmp/pzlogs                   # sample to disk
```

---

## Conventions

**Filenames.** `YYYY-MM-DD_HH-MM_<family>.txt`, where the timestamp is the
server's start time. A restart produces a whole new set of files sharing a new
prefix. This is why the ingest checkpoint is keyed on the full filename: a new
name is simply a new file starting at offset 0, so rotation needs no inode
tracking or content heuristics.

**Line timestamps.** `[DD-MM-YY HH:MM:SS.mmm]` — **day first**. Parsing it
month-first works for the first twelve days of every month and then produces
impossible dates, so `internal/ingest/logs` has an explicit test for this.

**Timezone.** Log timestamps were UTC on this host (a line written at
`[01-08-26 05:41:11]` corresponded to an SFTP mtime of 00:41 CDT). This is a
property of the host's configuration, not the game, so the parser takes a
`*time.Location` rather than assuming.

**Log directory.** `server-data/Logs` on IndifferentBroccoli — not the vanilla
`Zomboid/Logs`. Configured via `PZ_LOG_DIR`.

---

## Files

| File | Size (observed) | v1 | What it holds |
|---|---:|:--:|---|
| `_user.txt` | 6 KB | ✅ | Connects, disconnects, deaths, access denials |
| `_PerkLog.txt` | 6 KB | ✅ | Deaths with hours survived, skill snapshots, character creation |
| `_connections.txt` | 15 KB | ⬜ | Structured connection lifecycle with Steam IDs, IPs, roles |
| `_pvp.txt` | 7 KB | ✅ (zombie hits only) | Combat log with recorded zombie attacks on survivors |
| `_ClientActionLog.txt` | 4 KB | ⬜ | Vehicle enter/exit |
| `_chat.txt` | 7 KB | ⬜ | Chat server lifecycle; message contents |
| `_cmd.txt` | 6 KB | ⬜ | `ISLogSystem.writeLog` call spam |
| `_DebugLog-server.txt` | 512 KB | ⬜ | Everything. Noisy, and 80× larger than the rest combined |

The `v1` column is about *parsing*. The `log-archive` job mirrors every family
in this table except `DebugLog-server`, consumed or not, so a parser added
later still has bytes to run against — see
[No historical data](#no-historical-data-before-the-current-log-set).

### `_user.txt` — consumed

The primary session and death source.

```
[31-07-26 03:08:56.759] 76561198010785339 "dmetrikx" fully connected (10770,10271,0).
[31-07-26 05:30:12.537] 76561197989630727 "Garou" disconnected player (10719,10567,0).
[31-07-26 05:06:44.952] user LvlXLugia died at (10763,10322,0) (non pvp).
[31-07-26 04:07:01.099] access denied: user "LvlXLugia" reason "UserPasswordRequired".
```

**`fully connected` is the session start, not `allowed to join`.** A player
can be allowed and then sit in the login queue — two observed sessions never
got past it. Using the wrong line inflates session counts with connections
that never happened.

**The death line has no Steam ID**, only a display name. It is the only place
that classifies a death as `(pvp)` or `(non pvp)`. `PerkLog.txt` logs the same
death *with* the Steam ID and hours survived, so the two are correlated
downstream by name and timestamp.

Present but deliberately ignored: `attempting to join`, `allowed to join`,
`attempting to join used queue`, `Connection add/disconnect/remove`,
`player X loading time was: N ms`, and
`Player X just ate spoiled food <item> with poison power <n>`.

That last one is a genuinely fun future alert.

### `_PerkLog.txt` — consumed

One shape, four payloads:

```
[ts] [<steamid>][<name>][<x,y,z>][<payload>][Hours Survived: <n>].
```

| Payload | Meaning |
|---|---|
| `Login` | Session start (redundant with `user.txt`, but carries hours survived) |
| `Died` | The death, with hours survived |
| `Created Player 1` | A fresh survivor after dying |
| `Cooking=0, Fitness=6, …` | Full skill snapshot, all 35 perks |

**This is the only source of hours survived** — the thing that makes an
obituary say something more interesting than "someone died" — and the only
place skills appear at all.

Skill payloads are recognised by containing `=`, not by matching a list of
perk names. B42 added seven perks (Tracking, FlintKnapping, Masonry, Pottery,
Carving, Butchering, Glassmaking) and will add more; a hardcoded list would
silently stop recognising snapshots after a patch.

**Snapshots are logged at login and character creation, not on level-up.**
Progression between those points has to be derived by diffing consecutive
snapshots, which means a skill gained and the session ended without a
re-login is not visible until the next login.

### `_connections.txt` — not consumed in v1

B42's new structured log. Every line is `key="value"` pairs:

```
event="receive-packet" message="client-connect" guid="477381614908427100" ip="203.0.113.7" steam-id="76561197988709747" role="user" username="Choopatroopa" connection-type="UDPRakNet".
```

Observed `message` values: `new-incoming-connection`, `login`,
`client-connect`, `connection-details`, `player-connect`,
`login-queue-request`, `login-queue-done`, `receive-disconnect`,
`disconnection-notification`, `access-denied-unauthorized`.

Skipped for v1 because `user.txt` already carries every fact the dashboard
shows, from fewer and simpler line shapes. Worth revisiting for:

- **Reliable Steam IDs on death** — would remove the name/timestamp
  correlation between `user.txt` and `PerkLog.txt`.
- **Admin/moderator roles** — the `role` field distinguishes `user` from
  elevated accounts.
- **Login queue analytics** — how long people wait to get in.
- **Ban/kick auditing** — `access-denied-unauthorized` and forced disconnects.

⚠️ **Contains player IP addresses.** If this is ever ingested, IPs must not
reach the events table or any API response.

Note that `log-archive` does mirror this file, so IPs are stored at rest in
`LOG_ARCHIVE_DIR` (on the Fly volume in production). That is deliberate —
redacting at archive time would destroy the ban/kick auditing the file is
worth keeping for — but it means the archive directory is more sensitive than
the database, and nothing should ever serve it over HTTP. Redaction belongs at
the parser, not here. Add `connections` to `LOG_ARCHIVE_EXCLUDE` if that
tradeoff is not wanted.

### `_pvp.txt` — zombie attacks

```
[31-07-26 03:08:56.758][LOG] Safety: "dmetrikx" (10770,10271,0) restore true.
[31-07-26 03:13:55.952][INFO] Combat: "dmetrikx" (10751,10283,0) hit "dmetrikx" (10751,10283,0) weapon="zombie" damage=-1.000000.
```

Misleadingly named: it logs **all** combat, not just player-versus-player.
Every observed `Combat:` line has the same name on both sides with
`weapon="zombie"` — that is a zombie hitting a player, attributed to the
victim. necroLog consumes that form and the newer `wielder=` / `target=`
form with the same victim on both sides. It retains no damage values or kill
counts and deduplicates copies of a hit within a world.

`damage=-1.000000` appears throughout, so damage numbers are not currently
trustworthy.

Future: a PvP kill feed, weapon usage stats, damage-taken leaderboards. The
`(pvp)` flag on `user.txt` death lines already covers the PvP-death case
without this file.

### `_ClientActionLog.txt` — not consumed in v1

```
[31-07-26 03:15:51.450] [76561198010785339][ISEnterVehicle][dmetrikx][10758,10292,0][CarTaxi].
```

Vehicle enter/exit with the vehicle type. Future: a vehicle registry, "who
took the Taxi", distance-driven stats.

### `_chat.txt` — not consumed in v1

The captured sample is entirely chat-server startup
(`General chat has id = 0.`). Message contents were not observed in the
sample window, so the format is unconfirmed — **re-capture before building
anything on it.**

Future: in-dashboard chat history, a Discord chat bridge. Note that chat is
player-authored free text; anything rendered from it needs escaping, and
anything forwarded to Discord needs the same `allowed_mentions` suppression
the notifier already applies.

### `_cmd.txt` / `_DebugLog-server.txt` — not consumed

`_cmd.txt` is `ISLogSystem.writeLog` repeated with coordinates; no clear
value. `_DebugLog-server.txt` is 512 KB against ~50 KB for everything else
combined — ingesting it would dominate both transfer time and storage for
mostly-operational noise. If server diagnostics become interesting, tail only
the last N KB rather than checkpointing the whole file.

---

## RCON

Port 27091 on this host (not the 27015 default). Round-trip latency ~275 ms.

### `players` — consumed

```
Players connected (1): 
-Choopatroopa
```

Note the trailing space after the colon. The parser reads only dash-prefixed
lines as data and uses the header count purely as a cross-check — if a future
build stops dash-prefixing names, the dashboard would otherwise confidently
report "0 online" forever.

### `showoptions` — captured, not consumed

3591 bytes of server configuration. Future: surface sandbox settings
(zombie population, XP multipliers, day length) on the dashboard so players
can see what ruleset they're playing.

The same configuration is also readable as `server-data/options.ini` (3431
bytes) over the existing SFTP connection, so this feature needs no new access
of any kind through either route.

### `help` — captured, not consumed

5866 bytes listing every RCON command. Captured specifically as evidence for
the safety invariant: the server exposes `banid`, `banip`, `banuser`, `kick`,
`quit`, `removezombies`, `godmod`, `additem`, `changeoption`, `reloadlua`, and
more.

**`internal/rcon` enforces an allowlist of `players`, `showoptions`, and
`help`.** `Query` rejects everything else and the raw `exec` is unexported, so
no caller — including a future one written in a hurry — can mutate the game
server through this package. There is a test asserting each destructive
command above is rejected.

---

## Not available

### No historical data before the current log set

Logs start at the server's last restart. The open question — whether
IndifferentBroccoli retains rotated logs — was checked on 2026-08-01 and the
answer is **no**:

- `server-data/Logs` held exactly one file set (`2026-07-31_02-52_*`). No
  zips, no rotated copies, no `.1` suffixes.
- `server-data/server-console.txt` looked promising: 437 KB, and its mtime
  range spans further back than the log set. It is **not** usable. Pulled in
  full it is 3380 lines of engine noise (2355 of them `WARN : Animation`
  / `SpriteConfig`), with **no wall-clock timestamps on its own lines** — only
  frame counters (`f:162410 st:318,576,442>`). The only player-adjacent lines
  are eight `Steam client <id> is initiating a connection`, which is the
  "attempting to join" equivalent we already ignore, and they carry no time.
  It is `DebugLog-server` content, not `user.txt` content.

So there is **no backfill path**. History that was not captured before a
restart is gone permanently.

What that leaves is prevention, which is what the **`log-archive` job** does
(`internal/ingest/archive.go`, `LOG_ARCHIVE_DIR`). It mirrors whole log files
to local storage, resuming from the local file's own size, and covers every
family including the ones no parser consumes. That last part is the point: it
is the same bet the append-only `events` table makes, one layer earlier. A
`connections.txt` parser written next month can be run against
`connections.txt` bytes written today, but only if something kept them.

It does not recover anything from before it was switched on.

### No player inventory, health, or position, and no zombie/world state

B42 exposes no RCON query for live player state beyond names, and the log
families carry only what the game chooses to write. The only extension point
is a **server-side companion mod**, which is a real option but a different
risk posture — it means running code inside the game server, which the
current safety invariant does not contemplate.

What a mod could subscribe to (all documented B42 server events):

| Event | Gives us |
|---|---|
| `EveryTenMinutes` / `EveryHours` | Snapshot `getOnlinePlayers()`: `getBodyDamage()`, position, inventory |
| `OnCharacterDeath(character)` | A death with the Steam ID *and* the pvp flag in one record |
| `OnLevelPerk(character, perk, level, increased)` | The actual level-up moment |
| `OnZombieDead`, `OnPlayerGetDamage` | Kill feed and damage stats `_pvp.txt` cannot give (every observed `damage=-1.000000`) |

`OnLevelPerk` is the most valuable of these: it closes the gap documented
above where skills are only snapshotted at login and character creation, so a
level gained in a session that never re-logs in is invisible.

Transport would be a file drop, not a socket — Lua has no general network API.
`getFileWriter` is restricted to `.ini/.cfg/.txt/.log` as of 42.20, which is
fine for a `.txt`, and `getModFileWriter` is unrestricted. necroLog would then
ingest it over the existing SFTP path with the existing checkpoint machinery,
and because we would design the format, it would be one line shape with a
stable key — none of the dual-logging pain the vanilla files cause.

**Zombie/world state stays mostly unavailable even with a mod.** There is no
cheap global zombie population: `getCell():getZombieList()` is per-cell and
covers only loaded chunks, so any "zombies alive" number would be both wrong
and expensive. Honest scope is kills, weather (`getClimateManager()`), and the
world clock (`getGameTime()`) — not world state.

### No save parsing

Deliberate, and the mod route makes it strictly worse value: an undocumented
binary format that moves between builds, read live over SFTP with torn-read
risk, to obtain data a mod would hand over in a format we control. B42 logs
everything v1 needs in plain text, and save parsing was the most fragile part
of the predecessor project.
