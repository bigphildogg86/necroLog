package obituary

import (
	"fmt"
	"hash/fnv"
	"strconv"
)

// The headline pools used when no model wrote one.
//
// A death reaches these on every path where generation could not happen: no
// API key, no persona, a model refusal, or attempts exhausted. That is the
// same guarantee the plain embed makes -- a death is never silently
// unannounced -- so the channel should not visibly degrade to one repeated
// string when it fires.
//
// Each entry takes the survivor's name exactly once.
var deathTitlePool = []string{
	"%s has died",
	"%s has croaked",
	"%s is pushing up daisies",
	"%s didn't make it",
	"%s has shuffled off",
	"%s is sleeping with the fishes",
	"%s has bought the farm",
	"%s kicked the bucket",
	"%s has joined the horde",
	"%s ran out of road",
	"%s is worm food",
	"%s has gone the way of all flesh",
	"%s clocked out for good",
	"%s met the inevitable",
	"%s has been written off",
	"%s is no longer with us",
	"%s has stopped surviving",
	"%s took the long nap",
	"%s got got",
	"%s has cashed in",
	"%s is dearly departed",
	"%s made a corpse of themselves",
	"%s has left the apocalypse",
	"%s is past tense",
}

// The PvP pool is separate because "who did it" is the point of the headline
// when another player was involved -- collapsing the two would lose the one
// fact that makes a PvP death worth reading twice.
var pvpDeathTitlePool = []string{
	"%s was killed by another player",
	"%s was put down by another survivor",
	"%s lost the argument",
	"%s was helped along by a neighbour",
	"%s got what the living had coming",
	"%s was murdered, plainly",
	"%s came second in a disagreement",
	"%s was retired by a fellow survivor",
	"%s trusted the wrong person",
	"%s learned who the real threat was",
}

// fallbackTitle picks a headline for a death no model wrote up.
//
// The pick is derived from the death's identity rather than a random source,
// which buys three things: the test harness preview shows exactly what would
// post, re-rendering a death never disagrees with the message already sitting
// in Discord, and there is no shared RNG state for -race to trip over. The
// hash inputs are the same pair the dedupe key names -- this player, this
// instant of death.
func fallbackTitle(d Death) string {
	name := d.DisplayName
	if name == "" {
		name = d.PlayerID
	}

	pool := deathTitlePool
	if d.IsPvP {
		pool = pvpDeathTitlePool
	}

	h := fnv.New32a()
	h.Write([]byte(d.PlayerID))
	h.Write([]byte(strconv.FormatInt(d.DiedAt.UnixMilli(), 10)))

	return fmt.Sprintf(pool[int(h.Sum32()%uint32(len(pool)))], name)
}
