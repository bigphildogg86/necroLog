package logs

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Match the connection header of the stock Build 42 packet logger. Retain
// only the account and timestamp; the debug log also contains connection PII.
var vehicleZombieHitHeader = regexp.MustCompile(`^DEBUG: Packet[.]VehicleHitZombie [^>]* at PacketTypes[$]PacketType[.]logPacket\s+> guid="[^"]*" ip="[^"]*" steam-id="[^"]*" role="[^"]*" username="([^"\x00-\x1f\x7f]{1,64})" connection-type="[^"]*" \{ "VehicleHitZombiePacket":`)

func parseVehicleZombieHit(line string, loc *time.Location) (Event, bool) {
	if !strings.Contains(line, "DEBUG: Packet.VehicleHitZombie ") {
		return Event{}, false
	}
	at, body, ok := parseTimestamp(line, loc)
	if !ok {
		return Event{}, false
	}
	match := vehicleZombieHitHeader.FindStringSubmatch(body)
	if match == nil {
		return Event{}, false
	}
	return Event{Kind: KindVehicleZombieHit, At: at, Name: match[1]}, true
}

var observedVehicleHit = regexp.MustCompile(`^v1\|vehicle_zombie_hit\|([^|\x00-\x1f\x7f]{1,64})\|(-?[0-9]{1,5})\|(-?[0-9]{1,5})\.$`)

func parseObservedVehicleHit(body, line string, at time.Time) (Event, bool) {
	match := observedVehicleHit.FindStringSubmatch(body)
	if match == nil {
		return Event{}, false
	}
	for _, id := range match[2:] {
		if _, err := strconv.ParseInt(id, 10, 16); err != nil {
			return Event{}, false
		}
	}
	return Event{
		Kind: KindVehicleZombieHit, At: at, Name: match[1], Line: line,
		Fields: map[string]string{"zombie_id": match[2], "vehicle_id": match[3]},
	}, true
}
