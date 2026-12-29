package panels

import (
	"math"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ronaudinho/drt/internal/game"
	"github.com/ronaudinho/drt/internal/heroes"
	"github.com/ronaudinho/drt/internal/theme"
)

func chromeTrueColor(t testing.TB) {
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(old) })
}

func chromeCheckSize(t *testing.T, out string, w, h int) {
	t.Helper()
	if w <= 0 || h <= 0 {
		require.Empty(t, out)
		return
	}
	lines := strings.Split(out, "\n")
	require.Len(t, lines, h)
	for _, l := range lines {
		require.Equal(t, w, lipgloss.Width(l), "w=%d %q", w, l)
	}
}

var chromeInfo = game.Info{RadiantName: "Legends Gaming", DireName: "Zero Tenacity"}

func TestChromeSizes(t *testing.T) {
	chromeTrueColor(t)
	snap, _ := game.Demo().At(1500)
	events := append(game.Demo().Events(),
		game.Event{Time: 1900, Kind: game.EventOther, Text: "日本語\x1b[31m\n\tlong text \u202e that goes on and on"},
		game.Event{Time: 1901, Kind: game.EventKill, Killer: 42, Victim: -1})
	infos := []game.Info{{}, chromeInfo, {RadiantName: "液体液体液体液体\x1b[2J", DireName: "a\nb"}}
	times := [][3]float64{{-30, 1800, 500}, {-90, 7300, 9999}, {0, 0, 0}, {5, 1, 3},
		{math.NaN(), math.NaN(), math.NaN()}, {0, math.Inf(1), 5}, {0, 1800, -500}, {0, 1800, math.NaN()}}
	for w := -1; w <= 160; w++ {
		for _, info := range infos {
			for _, s := range []game.Snapshot{{}, snap, {Time: -45, GoldLead: -123456, RadiantScore: 101, DireScore: 99}} {
				for _, status := range []string{"", "2x ▶", "\x1b[31mpaused, 2 minutes behind live\x1b[0m"} {
					chromeCheckSize(t, Header(s, info, status, w), w, 1)
				}
			}
		}
		for _, r := range times {
			chromeCheckSize(t, Bar(r[0], r[1], r[2], events, w), w, 1)
			BarTime(r[0], r[1], w/2, w)
		}
		for h := -1; h <= 50; h += 3 {
			chromeCheckSize(t, Log(events, snap, 2000, w, h), w, h)
			chromeCheckSize(t, Log(nil, game.Snapshot{}, 0, w, h), w, h)
		}
	}
}

func TestChromeClock(t *testing.T) {
	for tm, want := range map[float64]string{-45: "-0:45", -90: "-1:30", 0: "0:00", 9.9: "0:09", 754: "12:34", 4330: "72:10"} {
		assert.Equal(t, want, chromeClock(tm))
	}
}

func TestHeader(t *testing.T) {
	chromeTrueColor(t)
	s := game.Snapshot{Time: 754, RadiantScore: 14, DireScore: 9, GoldLead: 3249}
	plain := func(w int) string { return ansi.Strip(Header(s, chromeInfo, "2x ▶", w)) }

	assert.Equal(t, " 12:34  Legends Gaming 14 - 9 Zero Tenacity  +3.2k     2x ▶ ", plain(60))
	assert.Equal(t, " 12:34  14 - 9  2x ▶ ", plain(21))
	assert.Contains(t, ansi.Strip(Header(s, game.Info{}, "", 80)), "Radiant 14 - 9 Dire")
	for w := 10; w <= 160; w++ {
		out := plain(w)
		assert.Contains(t, out, "12:34")
		assert.Contains(t, strings.ReplaceAll(out, " ", ""), "14-9")
		if strings.Contains(out, "Leg") {
			assert.Contains(t, out, "+3.2k")
			assert.Contains(t, out, "2x ▶")
		}
	}
	assert.Contains(t, plain(40), "Leg")

	assert.Contains(t, Header(s, chromeInfo, "", 80), chromeColor(theme.Radiant, "+3.2k"))
	s.GoldLead = -12345
	assert.Contains(t, Header(s, chromeInfo, "", 80), chromeColor(theme.Dire, "+12.3k"))
}

func TestBarTimeRoundTrip(t *testing.T) {
	for _, r := range [][2]float64{{-30, 1800}, {-90, 4330}, {0, 1}, {-1.5, 7201.25}} {
		for w := 1; w <= 200; w++ {
			hits := 0
			for x := -1; x <= w; x++ {
				tm, ok := BarTime(r[0], r[1], x, w)
				if !ok {
					continue
				}
				hits++
				line := []rune(ansi.Strip(Bar(r[0], r[1], tm, nil, w)))
				require.Equal(t, "●", string(line[x]), "x=%d w=%d", x, w)
			}
			track := strings.Count(ansi.Strip(Bar(r[0], r[1], r[0], nil, w)), "─") + 1
			require.Equal(t, track, hits, "every track cell is clickable, w=%d", w)
		}
	}
	_, ok := BarTime(5, 5, 3, 80)
	assert.False(t, ok)
}

func TestBar(t *testing.T) {
	chromeTrueColor(t)
	events := []game.Event{
		{Time: 10, Kind: game.EventKill, Team: game.Dire},
		{Time: 60, Kind: game.EventBuilding, Team: game.Radiant},
		{Time: 60, Kind: game.EventKill, Team: game.Dire},
		{Time: 80, Kind: game.EventKill, Team: game.Radiant},
		{Time: 90, Kind: game.EventRoshan, Team: game.Dire},
		{Time: 95, Kind: game.EventOther},
		{Time: 500, Kind: game.EventKill},
	}
	out := Bar(0, 100, 50, events, 11) // one cell per 10 seconds, no labels
	assert.Equal(t, "━┻━━━●■─┴◆─", ansi.Strip(out))
	assert.Contains(t, out, chromeColor(theme.Dire, "┻"))
	assert.Contains(t, out, chromeColor(theme.Radiant, "┴"))

	wide := ansi.Strip(Bar(-30, 1800, 9999, nil, 60))
	assert.True(t, strings.HasPrefix(wide, " 30:00 ━"), wide)
	assert.True(t, strings.HasSuffix(wide, "● 30:00 "), wide)
}

func TestLog(t *testing.T) {
	chromeTrueColor(t)
	s := game.Snapshot{Players: []game.Player{{Slot: 0, HeroID: 11}, {Slot: 5, HeroID: 5}, {Slot: 6}}}
	a, b := heroes.ByID(11).Abbr, heroes.ByID(5).Abbr
	events := []game.Event{
		{Time: 5, Killer: 0, Victim: 5},
		{Time: 60, Killer: -1, Victim: 5},
		{Time: 70, Killer: 6, Victim: 9},
		{Time: 751, Kind: game.EventRoshan, Team: game.Dire, Killer: -1, Victim: -1, Text: "Roshan\x1b[2J killed"},
		{Time: 800, Killer: 5, Victim: 0},
	}
	out := Log(events, s, 751, 24, 5)
	var got []string
	for _, l := range strings.Split(ansi.Strip(out), "\n") {
		got = append(got, strings.TrimRight(l, " "))
	}
	assert.Equal(t, []string{" 0:05 " + a + " killed " + b, " 1:00 " + b + " died", " 1:10 ? killed ?", "12:31 Roshan killed", ""}, got)
	assert.Contains(t, out, chromeColor(theme.Player(0), a))
	assert.Contains(t, out, chromeColor(theme.Dire, "Roshan killed"))

	assert.Contains(t, ansi.Strip(Log(events, s, 751, 24, 1)), "Roshan", "newest is kept")
}

func TestChromeSamples(t *testing.T) {
	d := game.Demo()
	events := append(d.Events(), game.Event{Time: 1800, Kind: game.EventRoshan, Team: game.Dire, Text: "Dire killed Roshan"})
	for _, w := range []int{10, 20, 40, 80, 140} {
		s, _ := d.At(754)
		s.GoldLead = 3249
		t.Logf("w=%d\n%s|\n%s|", w, Header(s, chromeInfo, "2x ▶", w), Bar(-30, 1800, 754, events, w))
		t.Logf("\n%s|", strings.ReplaceAll(Log(events, s, 1800, w, 4), "\n", "|\n"))
	}
}

func BenchmarkBar(b *testing.B) {
	chromeTrueColor(b)
	events := make([]game.Event, 5000)
	for i := range events {
		events[i] = game.Event{Time: float64(i), Team: game.Team(i / 7 % 2)}
	}
	for b.Loop() {
		Bar(0, 5000, 2500, events, 140)
	}
}
