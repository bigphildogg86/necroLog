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
