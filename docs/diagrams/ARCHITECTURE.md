# How necroLog works

Diagrams render on GitHub and in any Mermaid-aware viewer. If you only read
one, read the first.

---

## 1. The whole system

Two read-only sources on the left, a browser on the right, and one rule in the
middle: **nothing skips the `events` table.**

```mermaid
flowchart LR
    subgraph GAME["🎮 Project Zomboid server (read-only, never written to)"]
        RCON["RCON port 27091<br/><i>who is online right now</i>"]
        LOGS["Log files over SFTP<br/><i>what happened</i>"]
    end

    subgraph JOBS["⏱️ Background jobs — every timer lives in internal/scheduler"]
        POLL["rcon-poll<br/>every 60s"]
        SYNC["log-sync<br/>every 5m"]
        ARCH["log-archive<br/>every 6h"]
        OBIT["obituary-generate<br/>every 30s"]
        DRAIN["notify-drain<br/>every 30s"]
    end

    EVENTS[("events<br/><b>append-only</b><br/>the spine")]
    PROJ[("players · sessions · deaths<br/>skill_levels · server_pings<br/><i>rebuildable from events</i>")]
    OBITS[("obituaries<br/><i>projection over deaths</i>")]
    OUTBOX[("notifications<br/><b>outbox</b>")]
    FILES["📁 LOG_ARCHIVE_DIR<br/><i>raw bytes on disk</i>"]

    LLM["Anthropic / xAI<br/><i>writes the obituary</i>"]
    API["HTTP API<br/><code>/api/*</code>"]
    SPA["React dashboard"]
    DISCORD["Discord webhook"]

    RCON --> POLL
    LOGS --> SYNC
    LOGS --> ARCH

    POLL --> EVENTS
    SYNC --> EVENTS
    ARCH --> FILES

    EVENTS --> PROJ
    POLL -.->|"same transaction"| OUTBOX
    SYNC -.->|"same transaction"| OUTBOX

    PROJ -->|"settled deaths<br/>are the queue"| OBIT
    OBIT <-->|"the only network<br/>call in ingest"| LLM
    OBIT -.->|"same transaction"| OBITS
    OBIT -.->|"same transaction"| OUTBOX

    PROJ --> API --> SPA
    OBITS --> API
    OUTBOX --> DRAIN --> DISCORD

    FILES -.->|"a parser written<br/>next month"| SYNC

    classDef store fill:#1f2937,stroke:#60a5fa,stroke-width:2px,color:#f9fafb
    classDef job fill:#312e81,stroke:#a5b4fc,color:#f9fafb
    classDef out fill:#064e3b,stroke:#6ee7b7,color:#f9fafb
    class EVENTS,PROJ,OUTBOX,OBITS,FILES store
    class POLL,SYNC,ARCH,OBIT,DRAIN job
    class API,SPA,DISCORD,LLM out
```

**Why the arrows go this way**

| Rule | What it prevents |
|---|---|
| Everything ingested lands in `events` first | A parser bug is fixable retroactively — replay `events`, rebuild the projections |
| Projections are derived, never authoritative | You can delete `players` and regenerate it |
| Alerts are written to `notifications` inside the ingest transaction | A crash between "recorded a death" and "posted it" loses neither |
| `notify-drain` is the only thing that talks to Discord | One slow webhook can't wedge ingest — enqueueing is a local insert |
| Deaths are announced by `obituary-generate`, not by `log-sync` | An LLM call never runs on the ingest goroutine, and the obituary sees the *merged* death rather than whichever log file arrived first |
| `obituaries` is a projection, not a source | Improve the prompt, delete the rows, regenerate — the same bet `events` makes one layer down |
| Both source arrows point *inward* only | necroLog cannot modify a live game server. No kick, no ban, no save |

Note the two dotted lines out of `obituary-generate`: the obituary row and the
notification are written in **one transaction**. Committing either alone would
mean an announced death with nothing recorded, or a recorded one nobody hears
about.

The test harness on the System page runs the same `LLM` and Discord arrows but
**none** of the store ones. It writes nothing at all — an event queued through
the outbox would take that death's dedupe key and silently swallow the real
alert when the player actually dies.

---

## 2. Why `log-archive` exists

The short version: **Project Zomboid throws away its own history, and nobody
keeps a copy.**

```mermaid
flowchart TB
    START["Server restarts"] --> NEW["Game writes a brand-new file set<br/><code>2026-07-31_02-52_*.txt</code>"]
    NEW --> Q{"What happened to<br/>the previous set?"}
    Q -->|"On the game server"| GONE["❌ Gone.<br/>No rotation, no zips, no backups.<br/><i>verified 2026-08-01</i>"]
    Q -->|"Parsed by log-sync"| KEPT["✅ Kept — but only the facts<br/>today's parsers understand,<br/>from 2 of 8 file families"]
    Q -->|"Copied by log-archive"| SAVED["✅ Kept — every raw byte,<br/>all 8 families"]

    GONE --> LOSS["Anything not already extracted<br/>is unrecoverable"]
    KEPT --> LOSS2["A parser added later has<br/><b>nothing to run against</b>"]
    SAVED --> WIN["A connections.txt parser written<br/>next month can be run against<br/>connections.txt bytes from today"]

    classDef bad fill:#7f1d1d,stroke:#fca5a5,color:#fff
    classDef good fill:#064e3b,stroke:#6ee7b7,color:#fff
    class GONE,LOSS,LOSS2 bad
    class KEPT,SAVED,WIN good
```

This is the same bet the append-only `events` table makes, applied one layer
earlier — `events` keeps parsed facts replayable, the archive keeps *unparsed
bytes* replayable.

⚠️ It only protects data written **after** it is switched on. It cannot
recover anything from before that.

---

## 3. One death, logged twice

The single most bug-prone thing in this codebase, and worth understanding
before touching the parsers. **The game logs the same real-world fact in two
different files, seconds apart, with different details in each.**

```mermaid
sequenceDiagram
    participant P as Player
    participant U as _user.txt
    participant K as _PerkLog.txt
    participant N as necroLog

    P->>U: dies
    Note over U: 05:06:44 "LvlXLugia died at (10763,10322,0) (non pvp)"<br/>has: pvp flag ✅ · Steam ID ❌
    P->>K: (same death)
    Note over K: 05:06:47 [76561...][LvlXLugia][Died][Hours Survived: 41.2]<br/>has: Steam ID ✅ · hours survived ✅ · pvp flag ❌

    U->>N: parsed first → INSERT a death row
    K->>N: parsed 3s later
    N->>N: FindDeathNear (±10s window) → row already exists
    N->>N: enrich it — now the row has BOTH halves
    Note over N: ingest stops here. It records deaths; it does not announce them.
    N->>N: ~10s later, obituary-generate picks up the settled row
    N->>N: ONE announcement, from the whole record
```

A plain `UNIQUE(player_id, died_at)` does **not** catch this — the two
timestamps genuinely differ. They are merged by *proximity*
(`DeathMergeWindow`, 10s).

**This is why announcement moved out of ingest.** Alerting at the moment a
death row is inserted means alerting from whichever file arrived first: the
PvP flag without the hours survived, or the reverse. Waiting out the merge
window costs ~30s of latency on a Discord message and buys a complete record —
which matters far more once the announcement is a written obituary that draws
on those details.

The same double-logging trap shows up twice more:

- **Connects.** `user.txt` "fully connected" *and* `PerkLog.txt` `[Login]`.
  Only the first opens a session; `KindPlayerLogin` exists purely so the
  second one can't. Mapping both to `player.connected` double-opened every
  session and inflated all playtime.
- **Session starts.** `rcon-poll` may open a session *now* while a log
  disconnect from *yesterday* is still being ingested. `GetOpenSessionBefore`
  stops yesterday's line closing today's session and recording a negative
  duration.

---

## 4. What each source can and cannot tell us

```mermaid
flowchart LR
    subgraph HAVE["✅ Available today"]
        H1["Who's online now — RCON"]
        H2["Sessions & playtime — user.txt"]
        H3["Deaths, cause, pvp flag — user.txt"]
        H4["Hours survived, skills — PerkLog.txt"]
        H5["Uptime history — RCON dial results"]
    end

    subgraph LATER["🔓 Available, just not built yet"]
        L1["Steam IDs on death, roles,<br/>login queue — connections.txt"]
        L2["Vehicle use — ClientActionLog.txt"]
        L3["Chat — chat.txt <i>(format unconfirmed)</i>"]
        L4["Sandbox settings — showoptions / options.ini"]
    end

    subgraph MOD["🔧 Needs a server-side companion mod"]
        M1["Inventory · health · position"]
        M2["Level-ups as they happen<br/><i>OnLevelPerk</i>"]
        M3["Kill feed, damage taken"]
    end

    subgraph NEVER["🚫 Not obtainable"]
        N1["Live zombie population<br/><i>only loaded chunks exist</i>"]
        N2["History from before<br/>archiving was enabled"]
    end

    classDef have fill:#064e3b,stroke:#6ee7b7,color:#fff
    classDef later fill:#78350f,stroke:#fcd34d,color:#fff
    classDef mod fill:#312e81,stroke:#a5b4fc,color:#fff
    classDef never fill:#7f1d1d,stroke:#fca5a5,color:#fff
    class H1,H2,H3,H4,H5 have
    class L1,L2,L3,L4 later
    class M1,M2,M3 mod
    class N1,N2 never
```

The **🔓 later** group needs no new access of any kind — those files are
already being downloaded and archived. The **🔧 mod** group is a genuinely
different decision: it means running code inside the live game server, which
the current read-only safety invariant does not contemplate.

Full detail, including the exact Lua events a mod would hook, is in
[`../DATA-SOURCES.md`](../DATA-SOURCES.md).
