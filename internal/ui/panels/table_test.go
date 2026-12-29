package panels

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/ronaudinho/drt/internal/game"
	"github.com/ronaudinho/drt/internal/heroes"
	"github.com/ronaudinho/drt/internal/theme"
)

func demoAt(t *testing.T, tm float64) game.Snapshot {
	t.Helper()
	s, ok := game.Demo().At(tm)
	if !ok {
		t.Fatal("no demo snapshot")
	}
	return s
}

// checkSize fails unless out is exactly w by h cells.
func checkSize(t *testing.T, what, out string, w, h int) {
	t.Helper()
	if w <= 0 || h <= 0 {
		if out != "" {
			t.Fatalf("%s %dx%d: want empty, got %q", what, w, h, out)
		}
		return
	}
	lines := strings.Split(out, "\n")
	if len(lines) != h {
		t.Fatalf("%s %dx%d: %d lines", what, w, h, len(lines))
	}
	for i, l := range lines {
		if lipgloss.Width(l) != w {
			t.Fatalf("%s %dx%d: line %d is %d cells: %q", what, w, h, i, lipgloss.Width(l), l)
		}
	}
}

// hostile has everything a data source might get wrong.
func hostile() game.Snapshot {
	return game.Snapshot{Players: []game.Player{
		{Slot: 0, Name: "\x1b[31mred\x1b]0;title\x07\nx\u202e", HeroID: 1, Alive: true, Level: 30, NetWorth: 123456, Items: []string{"no_such_item\x1b[2J", "bfury"}},
		{Slot: 1, Name: "選手選手選手選手選手選手", HeroID: 99999, Kills: 100, Deaths: 100, Assists: 100, Level: 1, Respawn: 100},
		{Slot: 7, Team: game.Dire},
		{Slot: 42, Team: game.Dire, HeroID: -3, HP: 9, MaxHP: 5, MaxMP: 2, MP: -4, NetWorth: -5000, Gold: 1234567},
	}}
}

func TestTableSizes(t *testing.T) {
	for name, s := range map[string]game.Snapshot{"demo": demoAt(t, 1205), "hostile": hostile(), "empty": {}} {
		for w := -1; w <= 130; w++ {
			for h := -1; h <= 18; h++ {
				o := TableOptions{Width: w, Height: h, Sort: Column((w + 1) % int(NumColumns)), Reverse: h%2 == 0, Selected: w % 10, Limited: h%5 == 0}
				checkSize(t, name, Table(s, o), w, h)
			}
		}
	}
	checkSize(t, "bad column", Table(demoAt(t, 5), TableOptions{Width: 40, Height: 12, Sort: 99}), 40, 12)
}

func TestSortedSlots(t *testing.T) {
	s := game.Snapshot{Players: []game.Player{
		{Slot: 0, Kills: 2, Deaths: 3, Assists: 9, NetWorth: 10},
		{Slot: 1, Kills: 2, Deaths: 1, Assists: 1, NetWorth: 10},
		{Slot: 2, Kills: 5, Deaths: 9, NetWorth: 30},
		{Slot: 3, Kills: 2, Deaths: 1, Assists: 4, NetWorth: 10},
	}}
	for _, c := range []struct {
		col     Column
		reverse bool
		want    []int
	}{
		{KDA, false, []int{2, 3, 1, 0}},
		{KDA, true, []int{0, 1, 3, 2}},
		{NetWorth, false, []int{2, 0, 1, 3}},
		{NetWorth, true, []int{0, 1, 3, 2}}, // ties stay in slot order
		{Items, false, []int{2, 0, 1, 3}},
		{Gold, true, []int{0, 1, 2, 3}},
	} {
		if got := SortedSlots(s, c.col, c.reverse); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v reverse=%v: got %v, want %v", c.col, c.reverse, got, c.want)
		}
	}
	if s.Players[0].Slot != 0 {
		t.Error("the snapshot must not be reordered")
	}
}

func TestTableOrderAndHeading(t *testing.T) {
	s := demoAt(t, 1230)
	for c := Column(0); c < NumColumns; c++ {
		for _, rev := range []bool{false, true} {
			for _, w := range []int{24, 36, 48, 70, 110} {
				lines := strings.Split(ansi.Strip(Table(s, TableOptions{Width: w, Height: 11, Sort: c, Reverse: rev, Selected: -1})), "\n")
				arrow := "▼"
				if rev {
					arrow = "▲"
				}
				if !strings.HasPrefix(strings.TrimSpace(lines[0]), arrow+c.String()) {
					t.Errorf("w=%d %v: heading %q", w, c, lines[0])
				}
				for i, slot := range SortedSlots(s, c, rev) {
					h := heroes.ByID(s.Players[slot].HeroID)
					if l := lines[i+1]; !strings.Contains(l, "● "+h.Name[:min(3, len(h.Name))]) && !strings.Contains(l, "● "+h.Abbr+" ") {
						t.Errorf("w=%d %v row %d: want %s in %q", w, c, i, h.Name, l)
					}
				}
			}
		}
	}
}

func TestTableKeepsSelectedVisible(t *testing.T) {
	s := demoAt(t, 900)
	for _, limited := range []bool{false, true} {
		for h := 1; h <= 12; h++ {
			for slot := 0; slot < 10; slot++ {
				out := Table(s, TableOptions{Width: 40, Height: h, Selected: slot, Limited: limited})
				if strings.Count(out, "▸") != 1 {
					t.Errorf("limited=%v h=%d slot=%d: selection not shown", limited, h, slot)
				}
			}
		}
	}
}

func TestTableDeadAndTotals(t *testing.T) {
	s := game.Snapshot{Players: []game.Player{
		{Slot: 0, HeroID: 1, Alive: true, Level: 5, NetWorth: 8240},
		{Slot: 1, HeroID: 5, Level: 5, NetWorth: 1000, Respawn: 27},
		{Slot: 2, HeroID: 2, Level: 5, NetWorth: 900},
	}}
	out := ansi.Strip(Table(s, TableOptions{Width: 48, Height: 16, Selected: -1}))
	for _, want := range []string{"8.2k", "27s", "dead", "10.1k", "Radiant"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

func TestTableLimited(t *testing.T) {
	s := demoAt(t, 0)
	for i := range s.Players {
		p := s.Players[i]
		s.Players[i] = game.Player{Slot: p.Slot, Team: p.Team, HeroID: p.HeroID, Name: p.Name}
	}
	out := ansi.Strip(Table(s, TableOptions{Width: 48, Height: 14, Selected: -1, Limited: true}))
	for _, want := range []string{"Radiant", "Dire", "Anti-Mage", "playerA"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.ContainsAny(out, "0▼") {
		t.Errorf("limited table shows stats:\n%s", out)
	}
}

func TestUnknownRates(t *testing.T) {
	if got := rateText(game.Player{}); got != "–" {
		t.Errorf("unknown rates = %q", got)
	}
	if got := rateText(game.Player{GPM: 500, XPM: 600}); got != "500/600" {
		t.Errorf("rates = %q", got)
	}
}

// The stats column of a 120x40 window is 56 cells wide.
func TestTableKeepsFullNames(t *testing.T) {
	s := game.Snapshot{}
	for i, id := range []int{99, 41, 21} { // Bristleback, Faceless Void, Windranger
		s.Players = append(s.Players, game.Player{Slot: i, HeroID: id, Alive: true, NetWorth: 5000})
	}
	out := ansi.Strip(Table(s, TableOptions{Width: 56, Height: 14, Selected: -1}))
	for _, want := range []string{"Bristleback", "Faceless Void", "Windranger", "GPM/XPM"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

func TestTableColour(t *testing.T) {
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(old)
	for _, w := range []int{10, 24, 110} {
		out := Table(demoAt(t, 1205), TableOptions{Width: w, Height: 14, Selected: 3})
		checkSize(t, "colour", out, w, 14)
		if !strings.Contains(out, "\x1b[38;2;") {
			t.Error("no colour in output")
		}
	}
}

func TestStatClean(t *testing.T) {
	if got := statClean("\x1b[31mre\x07d\x1b]0;title\x07\n\u202e "); got != "red" {
		t.Errorf("got %q", got)
	}
}

// TestPrintStats prints frames to look at: DRT_PRINT=1 go test -v -run PrintStats
func TestPrintStats(t *testing.T) {
	if os.Getenv("DRT_PRINT") == "" {
		t.Skip("set DRT_PRINT to see frames")
	}
	show := func(what, out string) {
		fmt.Println(what)
		for _, l := range strings.Split(ansi.Strip(out), "\n") {
			fmt.Println("|" + l + "|")
		}
	}
	s := demoAt(t, 1682)
	for _, w := range []int{24, 36, 48, 70, 110} {
		for c := Column(0); c < NumColumns; c++ {
			h := 11
			if c == NetWorth || c == KDA {
				h = 15
			}
			show(fmt.Sprint(w, " ", c), Table(s, TableOptions{Width: w, Height: h, Sort: c, Selected: 3}))
		}
	}
	show("limited", Table(s, TableOptions{Width: 48, Height: 14, Selected: 3, Limited: true}))
	dead := s.Players[SortedSlots(s, KDA, false)[0]]
	for _, p := range s.Players {
		if !p.Alive {
			dead = p
		}
	}
	p := s.Players[0]
	p.NeutralItem = "trusty_shovel"
	for _, d := range [][2]int{{40, 12}, {110, 12}, {40, 8}, {40, 5}, {28, 14}, {24, 6}, {70, 1}, {40, 1}} {
		show(fmt.Sprint("detail ", d), Detail(p, d[0], d[1]))
	}
	show("dead", Detail(dead, 40, 12))
}

// The match screen gives the table 56 cells on a 120 column terminal. There,
// full hero names matter more than Gold, which needs a few cells more.
func TestTableUsesItsRoom(t *testing.T) {
	s := demoAt(t, 1230)
	for w := 56; w <= 130; w++ {
		for c := Column(0); c < Items; c++ {
			out := ansi.Strip(Table(s, TableOptions{Width: w, Height: 11, Sort: c, Selected: -1}))
			head, _, _ := strings.Cut(out, "\n")
			for _, want := range []string{"Lvl", "K/D/A", "LH/DN", "GPM/XPM", "Gold"} {
				if want == "Gold" && c != Gold && w < 64 {
					continue
				}
				if !strings.Contains(head, want) && !(c == Level && want == "Lvl") {
					t.Errorf("w=%d %v: no %s in %q", w, c, want, head)
				}
			}
		}
	}
}

func TestDeadRowLooksDead(t *testing.T) {
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(old)
	s := game.Snapshot{Players: []game.Player{{Slot: 1, HeroID: 5, Level: 5, NetWorth: 1000, Respawn: 27}}}
	for _, w := range []int{24, 36, 56, 110} {
		out := Table(s, TableOptions{Width: w, Height: 1, Selected: -1})
		if plain := ansi.Strip(out); !strings.Contains(plain, "×") || strings.Contains(plain, "●") || !strings.Contains(plain, "27s") {
			t.Errorf("w=%d: %q", w, plain)
		}
		if strings.Contains(out, statStyle(theme.Player(1)).Render("×")) {
			t.Errorf("w=%d: still in the player's bright colour", w)
		}
	}
}

func TestLongTeamTotals(t *testing.T) {
	if got := cellText(game.Player{LastHits: 1500, Denies: 120}, LastHits, 7); got != "1500" {
		t.Errorf("got %q", got)
	}
}
