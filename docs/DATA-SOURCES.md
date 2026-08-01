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
| `_pvp.txt` | 7 KB | ⬜ | Every combat hit, including PvE |
| `_ClientActionLog.txt` | 4 KB | ⬜ | Vehicle enter/exit |
| `_chat.txt` | 7 KB | ⬜ | Chat server lifecycle; message contents |
| `_cmd.txt` | 6 KB | ⬜ | `ISLogSystem.writeLog` call spam |
| `_DebugLog-server.txt` | 512 KB | ⬜ | Everything. Noisy, and 80× larger than the rest combined |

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

### `_pvp.txt` — not consumed in v1

```
[31-07-26 03:08:56.758][LOG] Safety: "dmetrikx" (10770,10271,0) restore true.
[31-07-26 03:13:55.952][INFO] Combat: "dmetrikx" (10751,10283,0) hit "dmetrikx" (10751,10283,0) weapon="zombie" damage=-1.000000.
```

Misleadingly named: it logs **all** combat, not just player-versus-player.
Every observed `Combat:` line has the same name on both sides with
`weapon="zombie"` — that is a zombie hitting a player, attributed to the
victim. Real PvP would show two different names.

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

- **No player inventory, health, or position outside log lines.** B42 exposes
  no RCON query for live player state beyond names.
- **No zombie/world state.**
- **No historical data before the current log set.** Logs start at the server's
  last restart. Anything older is gone unless the host archives it — worth
  checking whether IndifferentBroccoli retains rotated logs, since that would
  let necroLog backfill.
- **No save parsing.** Deliberate: B42 logs everything v1 needs in plain text,
  and save parsing was the most fragile part of the predecessor project.
