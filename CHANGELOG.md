# Changelog

All notable changes to this project are documented here.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- **Core dashboard.** Server status with a 24h uptime strip, live player
  roster, survivor list with playtime and session counts, per-player detail
  (skill meters, death history, session timeline), obituaries, a raw activity
  feed, and a System page for background jobs and ingest history.
- **RCON ingest** (`rcon-poll`, 60s). Live player list, uptime timeseries, and
  server up/down detection. Read-only by construction: raw command execution
  is unexported and queries are gated behind an allowlist of `players`,
  `showoptions`, `help`.
- **Log ingest** (`log-sync`, 5m). Tails Project Zomboid B42 `user.txt` and
  `PerkLog.txt` over SFTP/FTP/FTPS using byte-offset checkpoints, producing
  sessions, deaths with hours survived, and skill levels.
- **Notification layer** with a database-backed outbox, a channel-agnostic
  `Event`/`Sink` split, and a Discord webhook sink. Ships with
  `player.death`, `player.join`, `server.up`, `server.down`, and
  `ingest.failed`; `NOTIFY_ENABLED_KINDS` selects which are delivered.
- **Versioned migrations** with checksums — editing an applied migration is a
  startup error.
- **Job registry** supporting many named background jobs with per-job
  intervals, startup jitter, status reporting, and manual triggering.
- `cmd/discover` for capturing log and RCON fixtures from a live server, and
  `docs/DATA-SOURCES.md` documenting every file and command with real sample
  lines plus what is deliberately not yet consumed.

### Notes

- Project Zomboid Build 42 changed the server log layout from B41:
  `connections.txt` is new and structured, `PerkLog.txt` carries deaths as
  well as skills, and `_map.txt` / `_item.txt` / `_admin.txt` no longer exist.
  Parsers were written against captured bytes rather than documentation.
- Log line timestamps are `DD-MM-YY` (day first) and carry no UTC offset.
  `PZ_LOG_TZ` controls interpretation; a wrong value shifts the whole timeline
  with no parse error.
- Players are keyed by display name, because RCON's `players` reports names
  only. Steam IDs are stored alongside. A rename currently splits a player's
  history; `connections.txt` is the intended path to fixing this.

[Unreleased]: https://github.com/Dmetrikx/necroLog/commits/main
