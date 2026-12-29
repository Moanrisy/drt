package viewer

import (
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ronaudinho/drt/internal/game"
	"github.com/ronaudinho/drt/internal/ui/mapview"
	"github.com/ronaudinho/drt/internal/ui/panels"
)

// Colour is off without a terminal, which would leave the drawing untested.
func TestMain(m *testing.M) {
	lipgloss.SetColorProfile(termenv.TrueColor)
	os.Exit(m.Run())
}

// rig drives a Model with a fake clock.
type rig struct {
	m   Model
	t   *testing.T
	now time.Time
}

func newRig(t *testing.T, tl *game.Timeline) *rig {
	r := &rig{t: t, now: time.Unix(1000, 0)}
	r.m = newWithClock(tl, 120, 40, func() time.Time { return r.now })
	return r
}

func (r *rig) send(msg tea.Msg) tea.Cmd {
	m, cmd := r.m.Update(msg)
	r.m = m
	return cmd
}

func (r *rig) press(keys ...string) tea.Cmd {
	var cmd tea.Cmd
	for _, k := range keys {
		cmd = r.send(keyMsg(k))
	}
	return cmd
}

// run plays d of real time in frames.
func (r *rig) run(d time.Duration) {
	for ; d > 0; d -= frame {
		r.now = r.now.Add(frame)
		if r.m.play.tickID != 0 {
			r.send(tickMsg{r.m.play.tickID})
		}
	}
}

func (r *rig) footer() string {
	lines := strings.Split(ansi.Strip(r.m.View()), "\n")
	return lines[len(lines)-1]
}

func (r *rig) at(want float64) {
	r.t.Helper()
	assert.InDelta(r.t, want, r.m.play.pos, 0.01)
}

func keyMsg(k string) tea.KeyMsg {
	types := map[string]tea.KeyType{
		" ": tea.KeySpace, "left": tea.KeyLeft, "right": tea.KeyRight, "shift+left": tea.KeyShiftLeft,
		"shift+right": tea.KeyShiftRight, "home": tea.KeyHome, "end": tea.KeyEnd, "up": tea.KeyUp,
		"down": tea.KeyDown, "esc": tea.KeyEsc, "backspace": tea.KeyBackspace,
	}
	if ty, ok := types[k]; ok {
		msg := tea.KeyMsg{Type: ty}
		if k == " " {
			msg.Runes = []rune{' '}
		}
		return msg
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
}

func snap(tm float64) game.Snapshot {
	s := game.Snapshot{Time: tm}
	for i := 0; i < 10; i++ {
		s.Players = append(s.Players, game.Player{Slot: i, Team: game.Team(i / 5), HeroID: i + 1, Alive: true, HasPos: true,
			X: 0.5, Y: 0.5, NetWorth: 1000 * (i + 1)})
	}
	return s
}

func liveTimeline(times ...float64) *game.Timeline {
	tl := game.NewTimeline(game.Info{Live: true})
	for _, tm := range times {
		tl.Append(snap(tm))
	}
	return tl
}

func checkSize(t *testing.T, m Model, w, h int, what string) {
	t.Helper()
	v := m.View()
	if w <= 0 || h <= 0 {
		require.Empty(t, v, what)
		return
	}
	lines := strings.Split(v, "\n")
	require.Len(t, lines, h, "%s %dx%d", what, w, h)
	for i, l := range lines {
		require.Equal(t, w, lipgloss.Width(l), "%s %dx%d line %d %q", what, w, h, i, l)
	}
}

func TestViewIsExactlyTheTerminalSize(t *testing.T) {
	demo := game.Demo()
	limited := game.Demo()
	info := limited.Info()
	info.Limited, info.Live = true, true
	limited.SetInfo(info)
	bare := game.NewTimeline(game.Info{})
	bare.Append(game.Snapshot{})

	widths := []int{-1, 0, 1, 2, 5, 39, 40, 41, 59, 60, 79, 80, 99, 100, 121, 200}
	heights := []int{-1, 0, 1, 2, 11, 12, 13, 24, 25, 26, 30, 40, 70}
	cases := []struct {
		name string
		tl   *game.Timeline
		keys []string
	}{
		{"plain", demo, nil},
		{"selected", demo, []string{"end", "down", "f"}},
		{"no log", demo, []string{"end", "l"}},
		{"map", demo, []string{"m"}},
		{"stats", demo, []string{"t", "down"}},
		{"help", demo, []string{"?"}},
		{"limited", limited, []string{"end"}},
		{"empty", game.NewTimeline(game.Info{}), nil},
		{"waiting", liveTimeline(), nil},
		{"no players", bare, []string{"down"}},
	}
	for _, c := range cases {
		r := newRig(t, c.tl)
		r.press(c.keys...)
		for _, w := range widths {
			for _, h := range heights {
				r.send(tea.WindowSizeMsg{Width: w, Height: h})
				checkSize(t, r.m, w, h, c.name)
			}
		}
	}
}

func TestMessagesOnScreen(t *testing.T) {
	r := newRig(t, liveTimeline())
	assert.Contains(t, r.m.View(), "waiting for the first update")
	r.send(tea.WindowSizeMsg{Width: 30, Height: 10})
	assert.Contains(t, r.m.View(), "terminal too small")

	tl := liveTimeline(0, 5)
	tl.SetInfo(game.Info{Live: true, Limited: true})
	assert.Contains(t, newRig(t, tl).m.View(), "Positions and stats need a free Steam key.")
}

func TestPortraitBesideDetail(t *testing.T) {
	r := newRig(t, game.Demo())
	r.press("down")
	s, _ := r.m.tl.At(r.m.play.pos)
	p, _ := playerAt(s, r.m.selected)
	face := strings.Split(mapview.Portrait(p.HeroID, portraitW, portraitH), "\n")
	require.Len(t, face, portraitH)
	shown := func(w, h int) bool {
		view := r.m.stats(s, r.m.tl.Info(), nil, w, h, true)
		n := 0
		for _, l := range strings.Split(view, "\n") {
			for _, f := range face {
				if strings.HasPrefix(l, f) && strings.TrimSpace(f) != "" {
					n++
					break
				}
			}
		}
		return n >= portraitH/2
	}
	assert.False(t, shown(56, 30), "faces are off")
	r.press("f")
	assert.True(t, shown(56, 30))
	assert.True(t, shown(48, 20), "just enough room")
	assert.False(t, shown(47, 30), "too narrow")
	assert.False(t, shown(56, 19), "too low")
}

func TestReplayPlaysInRealTime(t *testing.T) {
	r := newRig(t, game.Demo())
	require.NotNil(t, r.m.Init())
	r.at(-30)
	r.run(5 * time.Second)
	r.at(-25)
	r.press("+") // 2x
	r.run(5 * time.Second)
	r.at(-15)
	r.press("-", "-", "-") // stops at 0.5x
	r.run(4 * time.Second)
	r.at(-13)
	r.press("+", "+", "+", "+", "+", "+", "+") // stops at 16x
	r.run(time.Second)
	r.at(3)
}

func TestSpeedDoesNotDependOnFrameCount(t *testing.T) {
	r := newRig(t, game.Demo())
	r.now = r.now.Add(700 * time.Millisecond) // one slow frame
	r.send(tickMsg{r.m.play.tickID})
	r.at(-29.3)
	r.now = r.now.Add(3 * time.Hour) // suspended laptop
	r.send(tickMsg{r.m.play.tickID})
	r.at(-28.3)
	r.now = r.now.Add(-time.Hour) // clock set back
	r.send(tickMsg{r.m.play.tickID})
	r.at(-28.3)
}

func TestPauseSkipsNoTime(t *testing.T) {
	r := newRig(t, game.Demo())
	r.press(" ")
	assert.Zero(t, r.m.play.tickID, "no frames while paused")
	r.now = r.now.Add(time.Minute)
	assert.NotNil(t, r.press(" "))
	r.run(time.Second)
	r.at(-29)
}

func TestReplayStopsAtEndAndCanContinue(t *testing.T) {
	r := newRig(t, game.Demo())
	r.press("end", "left")
	r.run(20 * time.Second)
	r.at(1800)
	assert.Zero(t, r.m.play.tickID)
	assert.Equal(t, "end", r.m.status())

	assert.NotNil(t, r.press("left"), "seeking back plays on")
	r.run(time.Second)
	r.at(1791)
	r.press("end")
	r.press(" ")
	r.at(-30)
	assert.NotZero(t, r.m.play.tickID)
}

func TestSeeking(t *testing.T) {
	r := newRig(t, game.Demo())
	r.press("left")
	r.at(-30)
	r.press("shift+right", "right")
	r.at(40)
	r.press("shift+left")
	r.at(-20)
	r.press("end")
	r.at(1800)
	r.press("home")
	r.at(-30)
	r.send(tea.MouseMsg{Button: tea.MouseButtonWheelUp})
	r.at(-20)
	r.send(tea.MouseMsg{Button: tea.MouseButtonWheelDown})
	r.at(-30)
}

func TestMouseOnTimeline(t *testing.T) {
	r := newRig(t, game.Demo())
	r.press(" ")
	w1, ok1 := panels.BarTime(-30, 1800, 50, 120)
	w2, ok2 := panels.BarTime(-30, 1800, 70, 120)
	require.True(t, ok1 && ok2)
	mouse := func(x, y int, a tea.MouseAction) {
		r.send(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: a})
	}
	mouse(50, 10, tea.MouseActionPress) // on the map
	mouse(50, 38, tea.MouseActionMotion)
	r.at(-30)
	mouse(50, 38, tea.MouseActionPress)
	r.at(w1)
	mouse(70, 36, tea.MouseActionMotion) // wandering off the row is fine
	r.at(w2)
	mouse(70, 36, tea.MouseActionRelease)
	mouse(50, 38, tea.MouseActionMotion)
	r.at(w2)
}

func TestKillJumps(t *testing.T) {
	r := newRig(t, game.Demo()) // a kill every 60 s
	for _, want := range []float64{55, 115, 175} {
		r.press("]")
		r.at(want)
		r.run(300 * time.Millisecond)
	}
	for _, want := range []float64{115, 55} {
		r.press("[")
		r.at(want)
		r.run(300 * time.Millisecond)
	}
	r.press("[")
	assert.Contains(t, r.footer(), "no earlier kill")
	assert.Equal(t, "playing 1x", r.m.status())

	// Having watched the kill, [ shows it again.
	r.press("]")
	r.run(8 * time.Second)
	r.press("[")
	r.at(115)

	// At 16x the kill has passed before a second press.
	r.press("end", "+", "+", "+", "+")
	r.run(3 * time.Second)
	for _, want := range []float64{1735, 1675, 1615} {
		r.press("[")
		r.at(want)
		r.run(500 * time.Millisecond)
	}
}

func TestOneTickChain(t *testing.T) {
	r := newRig(t, game.Demo())
	old := r.m.play.tickID
	assert.Nil(t, r.press("right"), "a tick is already pending")
	r.press(" ")
	r.press(" ")
	require.NotEqual(t, old, r.m.play.tickID)
	r.now = r.now.Add(frame)
	before := r.m.play.pos
	assert.Nil(t, r.send(tickMsg{old}), "the chain from before the pause is dead")
	r.at(before)

	cur := r.m.play.tickID
	assert.NotNil(t, r.send(tickMsg{cur}))
	assert.Nil(t, r.send(tickMsg{cur}), "a duplicate tick does not fork the chain")

	again := newRig(t, game.Demo())
	assert.Nil(t, again.send(tickMsg{r.m.play.tickID}), "ticks of the closed match are ignored")
	again.at(-30)
}

func TestSelectionStaysOnHero(t *testing.T) {
	tl := game.NewTimeline(game.Info{})
	tl.Append(snap(0))
	s := snap(10)
	for i := range s.Players {
		s.Players[i].NetWorth = 1000 * (10 - i)
	}
	tl.Append(s)
	r := newRig(t, tl)
	order := func() []int {
		s, _ := tl.At(r.m.play.pos)
		if o := panels.SortedSlots(s, r.m.sort, r.m.reverse); len(o) > 0 {
			return o
		}
		return []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	}
	r.press("down", "j", "down", "k")
	sel := order()[1]
	assert.Equal(t, sel, r.m.selected)
	r.press("end", "r", "s")
	assert.Equal(t, sel, r.m.selected)
	for range 12 {
		r.press("up")
	}
	assert.Equal(t, order()[0], r.m.selected)

	r.press("esc")
	assert.Equal(t, -1, r.m.selected)
	assert.Equal(t, BackMsg{}, r.m.key("esc")())
}

func TestViewKeys(t *testing.T) {
	r := newRig(t, game.Demo())
	r.press(" ", "3")
	assert.Equal(t, panels.Gold, r.m.sort)
	r.press("r")
	assert.True(t, r.m.reverse)
	r.press("7", "s")
	assert.Equal(t, panels.NetWorth, r.m.sort)
	r.press("m")
	assert.Equal(t, screenMap, r.m.screen)
	r.press("t")
	assert.Equal(t, screenStats, r.m.screen)
	r.press("t")
	assert.Equal(t, screenBoth, r.m.screen)
	assert.False(t, r.m.faces)
	r.press("?")
	assert.Contains(t, r.m.View(), "previous / next kill")
	r.press("q")
	assert.False(t, r.m.help)
	assert.Equal(t, BackMsg{}, r.press("q")())
	assert.Equal(t, BackMsg{}, r.press("backspace")())
	assert.Nil(t, r.press("b"))
}

func TestLiveFollowsSmoothly(t *testing.T) {
	tl := liveTimeline(100)
	r := newRig(t, tl)
	assert.Equal(t, "LIVE", r.m.status())
	prev, still := r.m.play.pos, 0
	for sec := 1; sec <= 90; sec++ {
		// Every 3 s, but one update is 2 s late.
		if sec%3 == 0 && sec != 45 || sec == 47 {
			tl.Append(snap(100 + float64(sec)))
		}
		for range 10 {
			r.run(frame)
			step := r.m.play.pos - prev
			prev = r.m.play.pos
			assert.GreaterOrEqual(t, step, 0.0, "never backwards")
			assert.LessOrEqual(t, step, 0.41, "never jumps")
			if sec > 15 && step < 0.01 {
				still++
			}
		}
	}
	assert.Less(t, still, 25, "only the late update may stop the heroes")
	behind := 190 - r.m.play.pos
	assert.InDelta(t, 3.6, behind, 1.2)
	assert.Equal(t, "LIVE", r.m.status())
}

func TestLiveSeekBackAndReturn(t *testing.T) {
	var times []float64
	for i := 0; i <= 100; i++ {
		times = append(times, float64(i*3))
	}
	r := newRig(t, liveTimeline(times...))
	start := r.m.play.pos
	assert.InDelta(t, 300, start, 5, "starts at the newest data")
	r.press("left", "left", "left")
	r.at(start - 30)
	assert.Equal(t, "-0:30 1x", r.m.status())
	r.press("G")
	assert.Equal(t, "LIVE", r.m.status())

	r.press("left", "+", "+")
	r.run(5 * time.Second)
	assert.Equal(t, "LIVE", r.m.status(), "catching up returns to live")
	assert.Equal(t, normalSpeed, r.m.play.speed)

	r.press(" ")
	assert.Contains(t, r.m.status(), "paused")
	r.press("end")
	assert.Equal(t, "LIVE", r.m.status(), "end resumes too")
	r.press("left", "-")
	r.run(time.Second)
	assert.Contains(t, r.m.status(), "0.5x")
}

func TestLiveStartsWhenDataArrives(t *testing.T) {
	tl := liveTimeline()
	r := newRig(t, tl)
	r.press(" ", "left", "]", "down", "end")
	r.run(time.Second)
	tl.Append(snap(500))
	r.run(frame)
	r.at(500)
	assert.NotContains(t, r.m.View(), "waiting")
}

func TestLiveStallThenBigGap(t *testing.T) {
	tl := liveTimeline(0, 3, 6)
	r := newRig(t, tl)
	r.run(2 * time.Minute)
	r.at(6)
	assert.Contains(t, r.m.status(), "LIVE, updated 2m ago")
	tl.Append(snap(600))
	r.run(time.Second)
	assert.Greater(t, r.m.play.pos, 570.0, "too far behind to ease")
}

func TestLiveEnds(t *testing.T) {
	tl := liveTimeline(0, 3, 6)
	r := newRig(t, tl)
	tl.End()
	r.run(10 * time.Second)
	r.at(6)
	assert.Equal(t, "ended", r.m.status())
	assert.Zero(t, r.m.play.tickID)

	empty := liveTimeline()
	empty.End()
	r = newRig(t, empty)
	assert.Nil(t, r.m.Init())
	assert.Contains(t, r.m.View(), "nothing was recorded")
}

func TestEventsAreFetchedSparingly(t *testing.T) {
	tl := liveTimeline(0, 100)
	r := newRig(t, tl)
	tl.AddEvent(game.Event{Time: 50, Kind: game.EventKill})
	r.run(500 * time.Millisecond)
	assert.Empty(t, r.m.play.events)
	r.run(600 * time.Millisecond)
	assert.Len(t, r.m.play.events, 1)

	tl.AddEvent(game.Event{Time: 60, Kind: game.EventKill})
	tl.End()
	r.run(1100 * time.Millisecond)
	assert.Len(t, r.m.play.events, 2, "the last events are not missed")
	tl.AddEvent(game.Event{Time: 70})
	r.now = r.now.Add(time.Minute)
	r.press("left")
	assert.Len(t, r.m.play.events, 2, "an ended timeline is not read again")
}

func TestFeedErrorShowsBriefly(t *testing.T) {
	r := newRig(t, liveTimeline(0, 3))
	r.send(StatusMsg{errors.New("feed\x1b[31m down\nnow")})
	assert.Contains(t, r.footer(), "feed down now")
	id := r.m.noticeID
	r.send(StatusMsg{errors.New("feed\x1b[31m down\nnow")})
	r.send(noticeExpired{id - 1})
	assert.Contains(t, r.footer(), "feed down now")
	r.send(noticeExpired{id})
	assert.NotContains(t, r.footer(), "feed")
	assert.Equal(t, "LIVE (retrying)", r.m.status())
	assert.NotContains(t, r.m.View(), "waiting", "keeps the last state")
	r.send(StatusMsg{})
	assert.Equal(t, "LIVE", r.m.status())
}

func TestLimitedShowsNewestAtOnce(t *testing.T) {
	tl := liveTimeline(0, 30)
	tl.SetInfo(game.Info{Live: true, Limited: true})
	r := newRig(t, tl)
	tl.Append(snap(60))
	r.run(frame)
	r.at(60)
	r.press("m")
	assert.Equal(t, screenBoth, r.m.screen)
}

func TestRepeatedKillJumpsVisitEveryKill(t *testing.T) {
	tl := game.NewTimeline(game.Info{})
	for i := 0; i <= 200; i++ {
		tl.Append(snap(float64(i)))
	}
	for _, tm := range []float64{2, 50, 50, 52, 120} {
		tl.AddEvent(game.Event{Time: tm, Kind: game.EventKill})
	}
	tl.End()
	r := newRig(t, tl)
	r.press(" ")
	var got []float64
	for last := math.Inf(-1); r.m.play.pos > last; {
		last = r.m.play.pos
		r.press("]")
		got = append(got, r.m.play.pos)
	}
	assert.Equal(t, "[45 47 115 115]", fmt.Sprint(got))
	r.press("[")
	r.at(47)
	r.press("[")
	r.at(0)
}

func TestHiddenReplayStandsStill(t *testing.T) {
	r := newRig(t, game.Demo())
	hide := func(h bool) tea.Cmd {
		m, cmd := r.m.SetHidden(h)
		r.m = m
		return cmd
	}
	r.press("+", "+", "+", "+")
	for _, paused := range []bool{false, true} {
		if paused {
			r.press(" ")
		}
		pos, stale := r.m.play.pos, r.m.play.tickID
		hide(true)
		r.now = r.now.Add(time.Minute)
		r.send(tickMsg{stale})
		assert.Nil(t, r.send(tea.WindowSizeMsg{Width: 100, Height: 30}), "nothing may restart it while hidden")
		r.at(pos)
		assert.Equal(t, paused, hide(false) == nil)
		r.at(pos)
		r.run(frame)
		if paused {
			r.at(pos)
		} else {
			r.at(pos + 1.6)
		}
	}
}

func TestHiddenLive(t *testing.T) {
	var times []float64
	for i := 0; i <= 100; i++ {
		times = append(times, float64(i*3))
	}
	tl := liveTimeline(times...)
	r := newRig(t, tl)
	r.m, _ = r.m.SetHidden(true)
	assert.NotZero(t, r.m.play.tickID, "keeps following")
	r.m, _ = r.m.SetHidden(false)
	r.press("left", "left", "left")
	pos := r.m.play.pos
	r.m, _ = r.m.SetHidden(true)
	tl.End()
	r.run(time.Minute)
	r.at(pos) // rewound: keeps the place, even if the match ends meanwhile
	r.m, _ = r.m.SetHidden(false)
	r.run(time.Second)
	r.at(pos + 1)

	waiting := newRig(t, liveTimeline())
	waiting.m, _ = waiting.m.SetHidden(true)
	assert.NotZero(t, waiting.m.play.tickID, "keeps waiting for data")
}

func TestKillJumpAfterSeekStartsThere(t *testing.T) {
	r := newRig(t, game.Demo())
	r.press("]", "shift+right", "shift+right", "[") // 55, then 175
	r.at(115)
}

func TestLimitedSelectionFollowsRows(t *testing.T) {
	tl := game.NewTimeline(game.Info{Limited: true})
	tl.Append(snap(0)) // has worth, as if stats stopped in mid-match
	r := newRig(t, tl)
	r.press("down")
	assert.Equal(t, 0, r.m.selected)
	r.press("down")
	assert.Equal(t, 1, r.m.selected)
}

func TestCleanLine(t *testing.T) {
	assert.Equal(t, "ab c", cleanLine("a\u202eb\x9b31m\n\x1b]0;x\x07 c"))
}

func limitedRig(t *testing.T) (*rig, *game.Timeline) {
	tl := liveTimeline(0, 30)
	tl.SetInfo(game.Info{Live: true, Limited: true})
	return newRig(t, tl), tl
}

func TestLimitedSaysWhy(t *testing.T) {
	r, _ := limitedRig(t)
	for state, want := range map[KeyStateMsg]string{
		KeyNone:     "Positions and stats need a free Steam key.",
		KeyRejected: "Steam rejected your key. Leave the match and press k to change it.",
		KeySet:      "Steam has no detailed data for this match; showing scores only.",
	} {
		r.send(state)
		r.send(StatusMsg{}) // a good update from the other source changes nothing
		assert.Contains(t, r.m.View(), want)
	}
}

func TestHints(t *testing.T) {
	limited, _ := limitedRig(t)
	for w := minWidth; w <= 200; w++ {
		for _, r := range []*rig{newRig(t, game.Demo()), newRig(t, liveTimeline(0, 3)), limited} {
			line := ansi.Strip(r.m.hints(w))
			assert.Contains(t, line, "b hide")
			assert.LessOrEqual(t, lipgloss.Width(line), w)
		}
	}
	line := ansi.Strip(limited.m.hints(200))
	for _, no := range []string{"kills", "sort", "reverse", "faces", "map", "stats", "log"} {
		assert.NotContains(t, line, no)
	}
	assert.Contains(t, line, "select")
	limited.press("3")
	assert.Equal(t, panels.NetWorth, limited.m.sort)
	assert.Contains(t, limited.footer(), "needs positions and stats")
}

func TestLimitedShowsAgeOfData(t *testing.T) {
	r, tl := limitedRig(t)
	r.run(15 * time.Second)
	assert.Equal(t, "LIVE", r.m.status())
	r.run(10 * time.Second)
	assert.Equal(t, "LIVE, updated 25s ago", r.m.status())
	assert.NotZero(t, r.m.play.tickID, "the age must keep counting")
	r.run(50 * time.Second)
	assert.Equal(t, "LIVE, updated 1m ago", r.m.status())
	tl.Append(snap(90))
	r.run(frame)
	assert.Equal(t, "LIVE", r.m.status())
}

func TestDetailUsesFreeRows(t *testing.T) {
	r := newRig(t, game.Demo())
	r.press("down")
	assert.Contains(t, ansi.Strip(r.m.View()), "MP ")
	s, _ := r.m.tl.At(0)
	ev := []game.Event{{Time: -1, Kind: game.EventOther, Text: "marker"}}
	r.m.play.pos = 0
	for h := 12; h < 45; h++ {
		out := r.m.stats(s, r.m.tl.Info(), ev, 56, h, true)
		require.Equal(t, h, lipgloss.Height(out))
		if h >= 25 {
			assert.Contains(t, out, "marker", "h=%d: the log keeps its place", h)
		}
	}
}

func TestKeysThatCannotWorkSaySo(t *testing.T) {
	r := newRig(t, game.Demo())
	r.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	r.press("f")
	assert.Contains(t, r.footer(), "faces need a bigger window")
	assert.False(t, r.m.faces)
	r.press("l", "l")
	if r.m.hideLog {
		t.Error("two presses must bring the log back")
	}
	r.send(tea.WindowSizeMsg{Width: 45, Height: 13})
	r.press("l")
	assert.Contains(t, r.footer(), "log needs a bigger window")
	assert.Contains(t, r.footer(), "b hide")
	assert.False(t, r.m.hideLog)

	r.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	r.press("f", "l") // works even before anything was logged
	assert.True(t, r.m.faces)
	assert.True(t, r.m.hideLog)
	assert.Empty(t, r.m.notice)
}

func TestNextKeyClearsNotice(t *testing.T) {
	r := newRig(t, game.Demo())
	r.press("[")
	assert.Contains(t, r.m.status(), "playing 1x")
	assert.Contains(t, r.footer(), "no earlier kill")
	r.press("down")
	assert.NotContains(t, r.footer(), "kill ")
	assert.Equal(t, "playing 1x", r.m.status())
}

func TestBarHidesWhatIsAhead(t *testing.T) {
	r := newRig(t, game.Demo())
	bar := func() string { return ansi.Strip(strings.Split(r.m.View(), "\n")[r.m.barRow()]) }
	assert.NotContains(t, bar(), "┴")
	assert.NotContains(t, bar(), "■")
	assert.Contains(t, bar(), "30:00")
	r.press("]")
	r.at(55) // jumping still knows all kills
	assert.NotContains(t, bar(), "┴")
	r.press("shift+right", "home")
	assert.Equal(t, 1, strings.Count(bar(), "┴"), "what was seen stays: %s", bar())
	r.press("end", "home")
	assert.Contains(t, bar(), "■")
}
