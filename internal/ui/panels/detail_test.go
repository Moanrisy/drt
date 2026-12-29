package panels

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/ronaudinho/drt/internal/game"
)

func TestDetailSizes(t *testing.T) {
	ps := append(demoAt(t, 1205).Players, hostile().Players...)
	ps = append(ps, game.Player{})
	for _, p := range ps {
		for w := -1; w <= 80; w++ {
			for h := -1; h <= 16; h++ {
				checkSize(t, "detail", Detail(p, w, h), w, h)
			}
		}
	}
}

func TestDetailContent(t *testing.T) {
	p := game.Player{HeroID: 1, Name: "someone", Alive: true, Level: 14, HP: 812, MaxHP: 1200, MP: 90, MaxMP: 400,
		Kills: 3, Deaths: 2, Assists: 5, LastHits: 120, Denies: 6, Gold: 1234, NetWorth: 8240, GPM: 501, XPM: 602,
		Items: []string{"power_treads", "", "black_king_bar"}, NeutralItem: "trusty_shovel"}
	has := func(p game.Player, w, h int, wants ...string) {
		t.Helper()
		out := ansi.Strip(Detail(p, w, h))
		for _, s := range wants {
			if !strings.Contains(out, s) {
				t.Errorf("%dx%d: missing %q in\n%s", w, h, s, out)
			}
		}
	}
	lacks := func(p game.Player, w, h int, bad string) {
		t.Helper()
		if out := ansi.Strip(Detail(p, w, h)); strings.Contains(out, bad) {
			t.Errorf("%dx%d: unwanted %q in\n%s", w, h, bad, out)
		}
	}
	has(p, 40, 12, "Anti-Mage", "someone", "Level 14", "812/1200", "90/400", "3/2/5", "8.2k", "1234", "120/6",
		"501/602", "Power Treads", "Black King Bar", "Trusty Shovel")
	has(p, 40, 5, "Anti-Mage", "812/1200", "3/2/5", "Treads")
	has(p, 60, 1, "Anti-Mage", "812/1200", "3/2/5", "8.2k")

	unknown := p
	unknown.MaxHP = 0
	lacks(unknown, 40, 12, "HP")

	dead := p
	dead.Alive, dead.HP, dead.Respawn = false, 0, 33
	has(dead, 40, 12, "DEAD", "33s")
	has(dead, 60, 1, "DEAD", "33s")
	lacks(dead, 40, 12, "0/1200")

	has(game.Player{Slot: 2}, 40, 12, "not picked")
	has(game.Player{Slot: 2}, 40, 1, "not picked")
	lacks(game.Player{HeroID: 1}, 40, 12, "DEAD") // no stats is not dead
}
