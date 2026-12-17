package logs

import (
	"regexp"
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
