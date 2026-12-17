package logs

import (
	"testing"
	"time"
)

func TestParseNecroLogKillCount(t *testing.T) {
	family, ok := FamilyForFile("2026-12-17_06-29_necrolog.txt")
	if !ok {
		t.Fatal("custom log family not recognized")
	}
	const stamp = "[17-12-26 06:29:19.794] "
	event, ok := ParseLine(family, stamp+"v1|player_death|testkiller|6.", time.UTC)
	if !ok || event.Kind != KindPlayerDied || event.Name != "testkiller" || event.Fields["zombie_kills"] != "6" {
		t.Fatalf("unexpected death event %#v", event)
	}
	for _, bad := range []string{"v1|ready.", "v1|player_death|testkiller|-1.", "v1|player_death|testkiller|2147483648.", "v1|player_death|test|killer|6."} {
		if _, ok := ParseLine(family, stamp+bad, time.UTC); ok {
			t.Errorf("accepted invalid telemetry %q", bad)
		}
	}
}

func TestNecroLogKillSnapshotIsNotADeath(t *testing.T) {
	event, ok := ParseLine(FamilyNecroLog, "[17-12-26 07:16:21.324] v1|player_kills|testkiller|7.", time.UTC)
	if !ok || event.Kind != KindZombieKillSnapshot || event.Name != "testkiller" || event.Fields["zombie_kills"] != "7" {
		t.Fatalf("unexpected snapshot parse: %+v, ok=%t", event, ok)
	}
}

func TestNecroLogKeepsAccountAndCharacterNamesSeparate(t *testing.T) {
	for _, action := range []string{"player_kills", "player_death"} {
		event, ok := ParseLine(FamilyNecroLog, "[17-12-26 07:16:21.324] v1|"+action+"|testkiller|7|Élroy Shelley.", time.UTC)
		if !ok || event.Name != "testkiller" || event.Fields["character_name"] != "Élroy Shelley" || event.Fields["zombie_kills"] != "7" {
			t.Fatalf("unexpected named observation: %+v, ok=%t", event, ok)
		}
	}
}

func TestDriverKillBoundaryAndVehicleHit(t *testing.T) {
	boundary := "[17-12-26 15:21:11.685] v1|driver_enter|testkiller|3|Marcellus Stovall."
	event, ok := ParseLine(FamilyNecroLog, boundary, time.UTC)
	if !ok || event.Kind != KindZombieKillSnapshot || event.Fields["driver_sample"] != "driver_enter" ||
		event.Fields["zombie_kills"] != "3" || event.Fields["character_name"] != "Marcellus Stovall" {
		t.Fatalf("boundary: %+v, ok=%v", event, ok)
	}
	hit := `[17-12-26 15:21:14.086] DEBUG: Packet.VehicleHitZombie f:778 st:3,596,343,249 at PacketTypes$PacketType.logPacket    > guid="1234" ip="192.0.2.1" steam-id="0" role="user" username="testkiller" connection-type="UDPRakNet" { "VehicleHitZombiePacket": {} }.`
	event, ok = ParseLine(FamilyDebugServer, hit, time.UTC)
	if !ok || event.Kind != KindVehicleZombieHit || event.Name != "testkiller" || event.Line != "" || len(event.Fields) != 0 {
		t.Fatalf("hit: %+v, ok=%v", event, ok)
	}
	if _, ok := ParseLine(FamilyDebugServer, "[17-12-26 15:21:14.086] LOG : General > player says "+hit, time.UTC); ok {
		t.Fatal("accepted diagnostic text embedded in another log message")
	}
}

func TestNormalModeVehicleHit(t *testing.T) {
	line := "[17-12-26 15:21:14.086] v1|vehicle_zombie_hit|testkiller|152|-28."
	event, ok := ParseLine(FamilyNecroLog, line, time.UTC)
	if !ok || event.Kind != KindVehicleZombieHit || event.Name != "testkiller" ||
		event.Fields["zombie_id"] != "152" || event.Fields["vehicle_id"] != "-28" {
		t.Fatalf("normal mode hit: %+v, ok=%v", event, ok)
	}
	if _, ok := ParseLine(FamilyNecroLog, "[17-12-26 15:21:14.086] v1|vehicle_zombie_hit|testkiller|99999|0.", time.UTC); ok {
		t.Fatal("out-of-range zombie ID accepted")
	}
}
