# Normal-mode vehicle hit observer

Private test for the Build 42.23 dedicated server. The Java 25 agent adds a
read-only observation after the game processes a validated vehicle-versus-zombie
packet. It checks that the packet's player is driving the vehicle at that point.
It reads the account, zombie network ID, and vehicle ID and writes them through
Zomboid's existing necroLog logger.

The observer fingerprints the tested packet class. For a different game build
it logs that the packet was skipped and allows the game to start normally.
The test launcher loads the agent with global debug mode off and
`DoLuaChecksum=true`. Clients use the existing checksum-verified Lua mod.

Build and verify the observer on Java 25 with the test server's installed game
JAR available to `ObserverTest`.

```sh
mkdir -p agent-classes test-classes
javac -d agent-classes Observer.java
javac -cp agent-classes -d test-classes ObserverTest.java
java -cp agent-classes:test-classes necrolog.vehicle.ObserverTest /path/to/projectzomboid.jar
jar cfm vehicle-observer.jar MANIFEST.MF -C agent-classes .
java -javaagent:vehicle-observer.jar -version
```

Mount the JAR where the private game can read it and add
`-javaagent:/path/to/vehicle-observer.jar` to its JVM arguments. Keep the
driver-seat sampler enabled on the same private server. To roll back, remove
the agent startup argument and restart. The game JAR stays on disk in its
original form.

In a live test, sit in the driver's seat, hit a zombie, then exit. Check the
`v1|vehicle_zombie_hit` row and the two driver boundary rows in
`*_necrolog.txt`. Log Sync consumes this telemetry from the existing file
family. The hit record is evidence of contact. Recaps still calculate likely
roadkills from independent kill-tally changes.
