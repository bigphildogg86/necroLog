# necroLog Telemetry for Project Zomboid Build 42

The mod samples each online character's zombie kill tally every 30 seconds
and writes the first observed value and subsequent changes to the dedicated
server's `*_necrolog.txt` log. The dashboard adds the latest tally for the
current character to completed lives in the selected world. At death, the
final tally replaces the live sample and is merged with the native death
logs. The final count also feeds obituary facts and daily digests. A true
zero is preserved. Historical deaths with no tally are omitted from the
kill totals. The mod reads game state and uses the game's log writer.

The Build 42.23 reading hook records increases in the game's per-character
page counter for paginated books. Survivor profiles show recorded pages,
completions, and the latest observed progress by book. Recaps use the
selected world's observations within the requested time range.

VHS exposure is an estimate in game time. The mod samples awake survivors
every five real seconds and counts an interval when both samples find the
same audible, playing VHS television in the same room within three tiles.
Broadcast TV and confirmed attention are outside this metric.

On the private server, read part of a paginated skill book and check for
`v1|book_pages` rows. Start a VHS near the test character and wait for
`v1|tv_exposure` rows, then leave the room and confirm they stop. Check the
survivor profile and a recap covering the readings. Both kinds of telemetry
arrive through the same read-only log sync.

The world collector writes an in-game clock and global outdoor weather sample
every real minute while the server ticks. With Log Sync configured, set
`PZ_WORLD_TELEMETRY_FROM_LOGS=true` in necroLog to show the latest fresh
reading on the dashboard and the last recorded sample within a recap window.
Rain, fog, and snow are intensity values in the range 0–1. The world is
assigned by the existing log ingestion world configuration.

Kill snapshots carry the character's in-game name when the server reports
one. necroLog links it to the account in the selected world, shows the
current character on the survivor page, and uses the final named observation
for each death. Older observations without a character name remain valid.

For a private test, copy `Contents/mods/NecroLogTelemetry` into the
`Zomboid/mods` directory on the game server and on the test client. On
Windows this is normally `%USERPROFILE%\Zomboid\mods`. Enable the
`NecroLogTelemetry` mod ID for that dedicated server, leaving
`DoLuaChecksum=true`. Remove any loose diagnostic probe from the test game
installation before restarting the server. Restart the client to rescan the
local package, then connect to the test server. For Steam distribution, use
the same mod folder as the contents of a Workshop item and configure the
server with its published Workshop ID and the mod ID.

Point a test necroLog Log Sync at the test server's read-only Logs directory.
After a death, compare the kill count on the game screen with the
`v1|player_death` reading in the log and with the saved obituary. The
`v1|ready` start marker is only a diagnostic.

### Likely roadkills

To enable driver-seat kill sampling, create
`necrolog-roadkills.txt` in the dedicated server's Zomboid cache directory
with `enabled=true` on its first line. Restart after installing the same mod
build on the server and client. Keep `DoLuaChecksum=true`.

For the Build 42 test profile, enable `Packet.VehicleHitZombie` at debug
level using the game's server debug configuration. Enable
`PZ_VEHICLE_HIT_LOGS=true` on the necroLog instance reading those server
logs. The default skips debug log ingestion. The raw game debug files can
contain IP addresses and account identifiers. Keep access to those files
private. necroLog keeps the account and timestamp for matching.

A recap credits a likely roadkill only when driver entry and exit samples
both fall in the selected window, and only for tally increases bracketed
by samples with a direct vehicle-zombie packet between them. The estimate is part of the regular character kill total.
Repeated impact packets do not add to the estimate. A death, a reconnect,
or a missing boundary can leave an incomplete drive with no estimate.
