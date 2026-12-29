package replay

import (
	"testing"

	"github.com/dotabuff/manta/dota"

	"github.com/ronaudinho/drt/internal/game"
)

func heroKill(tick, victim, first int) chat {
	return chat{kind: dota.DOTA_CHAT_MESSAGE_CHAT_MESSAGE_HERO_KILL, tick: tick, p1: victim, p2: first}
}

// The announcement of a death to creeps or a tower lists the assisting
// players only, so the first one is a killer only if the scoreboard agrees.
func TestKillCredit(t *testing.T) {
	c := collector{tickRate: 30}
	for i := range c.slots {
		c.slots[i].index = i
	}
	c.deaths = []score{{tick: 100, slot: 1}, {tick: 110, slot: 2}, {tick: 110, slot: 3}, {tick: 500, slot: 6}, {tick: 900, slot: 4}}
	c.kills = []score{{tick: 110, slot: 7}, {tick: 110, slot: 7}, {tick: 500, slot: 0}}
	c.chats = []chat{
		heroKill(100, 1, 7), // a creep; 7 helped, and kills two a moment later
		heroKill(110, 2, 7),
		heroKill(110, 3, 7),
		heroKill(500, 6, 0),
		heroKill(900, 4, 3), // a deny
	}
	got := map[int]int{}
	for _, e := range c.allEvents() {
		if e.Kind != game.EventKill {
			t.Errorf("unexpected %+v", e)
		}
		got[e.Victim] = e.Killer
	}
	for victim, want := range map[int]int{1: -1, 2: 7, 3: 7, 6: 0, 4: -1} {
		if k, ok := got[victim]; !ok || k != want {
			t.Errorf("victim %d: killer %d, want %d", victim, k, want)
		}
	}
}

// When a team concedes, its ancient falls about two seconds after the end.
func TestAwaitAncient(t *testing.T) {
	up := &building{Building: game.Building{Kind: game.Ancient, Alive: true}}
	down := &building{Building: game.Building{Kind: game.Ancient}}
	for name, c := range map[string]struct {
		c    collector
		want bool
	}{
		"just ended":      {collector{tick: 1000, buildings: []*building{up, up}}, true},
		"two seconds":     {collector{tick: 1060, buildings: []*building{up, up}}, true},
		"fallen":          {collector{tick: 1060, buildings: []*building{up, down}}, false},
		"never falls":     {collector{tick: 1200, buildings: []*building{up, up}}, false},
		"end of the file": {collector{tick: 1010, eof: true, buildings: []*building{up, up}}, false},
	} {
		c.c.tickRate, c.c.endTick = 30, 1000
		if got := c.c.awaitAncient(); got != c.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}
