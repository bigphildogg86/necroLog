# necroLog Telemetry for Project Zomboid Build 42

The mod records each survivor's observed character kill count at death in the
dedicated server's `*_necrolog.txt` log. It uses the game's log writer and
leaves the save untouched. necroLog merges the reading with the native death
logs in the same world and includes it in obituary facts, the website, and
daily digests. A recorded zero is shown. Missing readings are omitted.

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
