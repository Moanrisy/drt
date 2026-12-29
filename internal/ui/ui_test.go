package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/ronaudinho/drt/internal/client/opendota"
	"github.com/ronaudinho/drt/internal/client/steam"
	"github.com/ronaudinho/drt/internal/client/valve"
	"github.com/ronaudinho/drt/internal/game"
	"github.com/ronaudinho/drt/internal/live"
	"github.com/ronaudinho/drt/internal/ui/viewer"
)

const goodKey = "0123456789ABCDEF0123456789abcdef"

type fakeLive struct {
	mu       sync.Mutex
	key      bool
	list     []live.Match
	err      error
	calls    int
	watchCtx context.Context
	limited  bool // Watch finds scores only
	status   func(error)
}

func (f *fakeLive) HasKey() bool { return f.key }

func (f *fakeLive) List(context.Context) ([]live.Match, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.list, f.err
}

func (f *fakeLive) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeLive) set(list []live.Match, err error) {
	f.mu.Lock()
	f.list, f.err = list, err
	f.mu.Unlock()
}

func (f *fakeLive) Watch(ctx context.Context, m live.Match, onStatus func(error)) *game.Timeline {
	f.watchCtx, f.status = ctx, onStatus
	info := m.Info
	info.Live, info.Limited = true, f.limited
	tl := game.NewTimeline(info)
	if f.limited {
		tl.Append(game.Snapshot{Time: 5})
	}
	return tl
}

// fakeScreen records what a match screen is told.
type fakeScreen struct {
	log *[]string
	tl  *game.Timeline
}

func (f fakeScreen) Init() tea.Cmd { return nil }
func (f fakeScreen) View() string  { return "MATCH SCREEN" }
func (f fakeScreen) Hide(h bool) (screen, tea.Cmd) {
	*f.log = append(*f.log, fmt.Sprint("hide ", h))
	return f, nil
}
func (f fakeScreen) Update(m tea.Msg) (screen, tea.Cmd) {
	switch m := m.(type) {
	case tea.KeyMsg:
		*f.log = append(*f.log, m.String())
		if m.String() == "q" {
			return f, func() tea.Msg { return viewer.BackMsg{} }
		}
	case tea.MouseMsg:
		*f.log = append(*f.log, fmt.Sprint("mouse ", m.X, " ", m.Y))
	case viewer.StatusMsg:
		*f.log = append(*f.log, fmt.Sprint("status ", m.Err))
	}
	return f, nil
}

type harness struct {
	t    *testing.T
	m    Model
	now  time.Time
	msgs chan tea.Msg
	live *fakeLive
	log  []string
	quit bool
	dir  string
}

func matches(ids ...int64) (ms []live.Match) {
	for _, id := range ids {
		ms = append(ms, live.Match{Info: game.Info{MatchID: id, RadiantName: fmt.Sprint("Team", id), DireName: "Other"},
			GameTime: 1930, RadiantScore: 21, DireScore: 18, GoldLead: -5200, Spectators: 1234, HeroIDs: []int{1, 5, 14, 8, 86, 11, 26, 2, 44, 74}})
	}
	return ms
}

func newHarness(t *testing.T, change func(*Deps, *Options)) *harness {
	h := &harness{t: t, now: time.Unix(1_800_000_000, 0), msgs: make(chan tea.Msg, 100), live: &fakeLive{list: matches(1, 2, 3)}, dir: t.TempDir()}
	d := Deps{
		Live:      h.live,
		SaveKey:   func(string) (LiveService, error) { return &fakeLive{key: true, list: matches(7)}, nil },
		ReplayDir: h.dir,
		Files:     func() ([]valve.File, error) { return valve.List(h.dir) },
		Find:      func(id int64) (valve.File, bool) { return valve.Find(h.dir, id) },
		RecentPro: func(context.Context) ([]opendota.ProMatch, error) {
			return []opendota.ProMatch{{MatchID: 100, StartTime: 1_799_990_000, Duration: 2000, RadiantName: "Alpha", DireName: "Beta", LeagueName: "Cup", RadiantScore: 30, DireScore: 9}}, nil
		},
		Detail: func(_ context.Context, id int64) (opendota.MatchDetail, error) {
			return opendota.MatchDetail{MatchID: id, ReplayURL: "url", RadiantName: "Net\x1b[31mA", DireName: "NetB"}, nil
		},
		Download: func(_ context.Context, _ string, p func(int64, int64)) (string, error) {
			p(5<<20, -1)
			return h.file("555_1.dem.bz2"), nil
		},
		Parse: func(_ context.Context, _ string, p func(float64)) (*game.Timeline, error) {
			p(.5)
			tl := game.NewTimeline(game.Info{MatchID: 555})
			tl.Append(game.Snapshot{Time: 1})
			tl.End()
			return tl, nil
		},
		Now: func() time.Time { return h.now },
	}
	var o Options
	if change != nil {
		change(&d, &o)
	}
	h.m = New(d, o)
	h.m.newScreen = func(tl *game.Timeline, _, _ int) screen { return fakeScreen{&h.log, tl} }
	t.Cleanup(func() { h.m.Close() })
	h.run(h.m.Init())
	h.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	h.until("start", func() bool { return h.m.nextID > 0 })
	return h
}

func (h *harness) file(name string) string {
	p := filepath.Join(h.dir, name)
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		h.t.Error(err)
	}
	return p
}

// run executes a command as Bubble Tea does. Heartbeats are left to tests.
func (h *harness) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		switch msg := cmd().(type) {
		case nil, beatMsg:
		case tea.BatchMsg:
			for _, c := range msg {
				h.run(c)
			}
		default:
			h.msgs <- msg
		}
	}()
}

func (h *harness) send(msg tea.Msg) {
	if _, ok := msg.(tea.QuitMsg); ok {
		h.quit = true
		return
	}
	m, cmd := h.m.Update(msg)
	h.m = m.(Model)
	h.run(cmd)
}

func (h *harness) until(what string, ok func() bool) {
	h.t.Helper()
	deadline := time.After(5 * time.Second)
	for !ok() {
		select {
		case msg := <-h.msgs:
			h.send(msg)
		case <-time.After(20 * time.Millisecond): // progress needs no message
		case <-deadline:
			h.t.Fatalf("timed out waiting for %s; screen:\n%s", what, h.view())
		}
	}
}

func (h *harness) settle() {
	for {
		select {
		case msg := <-h.msgs:
			h.send(msg)
		case <-time.After(50 * time.Millisecond):
			return
		}
	}
}

func (h *harness) view() string { return ansi.Strip(h.m.View()) }

func (h *harness) see(text string) {
	h.t.Helper()
	h.until(fmt.Sprintf("%q", text), func() bool { return strings.Contains(h.view(), text) })
}

func (h *harness) notSee(text string) {
	h.t.Helper()
	if strings.Contains(h.view(), text) {
		h.t.Fatalf("should not show %q:\n%s", text, h.view())
	}
}

var named = map[string]tea.KeyType{"enter": tea.KeyEnter, "esc": tea.KeyEsc, "tab": tea.KeyTab, "up": tea.KeyUp, "down": tea.KeyDown,
	"ctrl+b": tea.KeyCtrlB, "ctrl+c": tea.KeyCtrlC}

func (h *harness) press(keys ...string) {
	for _, k := range keys {
		if t, ok := named[k]; ok {
			h.send(tea.KeyMsg{Type: t})
			continue
		}
		for _, r := range k {
			h.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		}
	}
}

func TestLiveListRefresh(t *testing.T) {
	h := newHarness(t, nil)
	h.see("Team1 vs Other")
	h.see("D +5.2k")
	h.see("Scores only, updated every few minutes. Press k")
	h.press("down")
	h.live.set(matches(9, 8, 2), nil)
	h.press("r")
	h.see("Team9")
	if h.m.live.sel != 2 {
		t.Errorf("selection left its match: %d", h.m.live.sel)
	}
	h.live.set(nil, errors.New("boom\x1b[2J"))
	h.press("r")
	h.see("Could not refresh: boom")
	h.see("Team9")

	calls := h.live.count()
	h.send(beatMsg{})
	h.settle()
	if h.live.count() != calls {
		t.Error("refreshed too early")
	}
	h.now = h.now.Add(liveInterval)
	h.live.set(matches(4), nil)
	h.send(beatMsg{})
	h.see("Team4")
	h.notSee("Could not refresh")

	h.press("tab")
	h.settle()
	calls = h.live.count()
	h.now = h.now.Add(2 * liveInterval)
	h.send(beatMsg{})
	h.settle()
	if h.live.count() != calls {
		t.Error("refreshed while out of view")
	}
}

func TestLiveEmptyAndError(t *testing.T) {
	h := newHarness(t, func(d *Deps, _ *Options) { d.Live = &fakeLive{} })
	h.see("No live matches")
	h.press("enter")
	h = newHarness(t, func(d *Deps, _ *Options) { d.Live = &fakeLive{err: context.DeadlineExceeded} })
	h.see("too long to answer")
	h.press("enter")
}

func TestLateListIgnored(t *testing.T) {
	h := newHarness(t, nil)
	h.see("Team1")
	h.press("r")
	old := h.m.live.loading
	h.press("r")
	h.send(liveListMsg{id: old, matches: matches(66)})
	h.settle()
	h.notSee("Team66")
}

func TestWatchLive(t *testing.T) {
	h := newHarness(t, nil)
	h.see("Team1")
	h.press("enter")
	if h.view() != "MATCH SCREEN" {
		t.Fatal(h.view())
	}
	id := h.m.matchID
	h.live.status(errors.New("bad"))
	h.until("status", func() bool { return len(h.log) == 1 })
	h.live.status(nil)
	h.until("second status", func() bool { return len(h.log) == 2 })

	h.press("b")
	h.notSee("MATCH")
	h.press("j", "q", "enter")
	h.send(tea.MouseMsg{X: 1, Y: 1})
	h.press("b")
	if h.view() != "MATCH SCREEN" {
		t.Fatal("did not return to the match")
	}
	h.send(tea.MouseMsg{X: 7, Y: 0})
	h.press("q")
	h.see("Team1")
	if h.live.watchCtx.Err() == nil {
		t.Error("watch not cancelled")
	}
	for i := 0; i < 5; i++ {
		h.live.status(errors.New("late")) // nobody listens; must not block
	}
	h.press("enter")
	n := len(h.log)
	h.send(watchStatusMsg{id: id, err: errors.New("stale")})
	h.settle()
	if len(h.log) != n {
		t.Error("stale status reached the new match", h.log)
	}
	want := "status bad,status <nil>,hide true,hide false,mouse 7 0,q"
	if got := strings.Join(h.log, ","); got != want {
		t.Errorf("got %s want %s", got, want)
	}
}

func TestRefusedKeyStaysVisible(t *testing.T) {
	h := newHarness(t, nil)
	h.live.key = true
	h.see("Team1")
	h.press("enter")
	h.live.status(steam.ErrBadKey)
	h.live.status(nil) // replaces the error before the UI sees it
	h.until("status", func() bool { return len(h.log) > 0 })
	h.press("q")
	h.see("Steam refused the key")
	h.press("r")
	h.settle()
	h.see("Steam refused the key")
	h.m.deps.SaveKey = func(string) (LiveService, error) { return h.live, ErrKeyFromEnv }
	h.press("k", goodKey, "enter")
	h.see("STEAM_API_KEY is set")
	h.notSee("refused")
}

func TestSteamKey(t *testing.T) {
	var saved string
	h := newHarness(t, func(d *Deps, _ *Options) {
		ok := d.SaveKey
		d.SaveKey = func(k string) (LiveService, error) {
			saved = k
			s, _ := ok(k)
			return s, errors.New("disk full near " + k)
		}
	})
	h.see("Team1")
	h.press("k")
	h.see(keyPage)
	h.press("b", "enter")
	h.see("32 characters")
	h.notSee("> b")
	h.press("esc", "k")
	h.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(goodKey), Paste: true})
	h.press("ctrl+b", "ctrl+b")
	h.see(strings.Repeat("*", 32))
	h.notSee(goodKey)
	h.press("enter")
	h.see("Team7")
	h.see("disk full")
	h.notSee(goodKey)
	h.notSee("Scores only")
	if saved != goodKey {
		t.Error("wrong key saved")
	}
}

func TestOpenDownloadsAndPlays(t *testing.T) {
	h := newHarness(t, func(_ *Deps, o *Options) { o.Open = "https://www.dotabuff.com/matches/555" })
	h.until("match", func() bool { return h.m.match != nil })
	info := h.m.match.(fakeScreen).tl.Info()
	if info.RadiantName != "NetA" || info.DireName != "NetB" {
		t.Errorf("names not filled in safely: %+v", info)
	}
	h.press("q")
	h.see("Match 555") // the download is now listed
}

func TestRecentPro(t *testing.T) {
	h := newHarness(t, nil)
	h.press("tab")
	h.see("Alpha vs Beta")
	h.file("100_1.dem")
	h.press("r")
	h.until("one entry", func() bool { return len(h.m.replays.files) == 1 })
	if strings.Count(h.view(), "Alpha vs Beta") != 1 {
		t.Errorf("listed twice:\n%s", h.view())
	}
	h.press("enter")
	h.until("match", func() bool { return h.m.match != nil })
}

func TestCancelDownload(t *testing.T) {
	stopped := make(chan struct{})
	release := make(chan struct{})
	h := newHarness(t, func(d *Deps, o *Options) {
		o.Open = "555"
		d.Download = func(ctx context.Context, _ string, p func(int64, int64)) (string, error) {
			p(50<<20, 100<<20)
			<-ctx.Done()
			close(stopped)
			<-release // slow to notice
			return "", ctx.Err()
		}
	})
	h.see("50.0 MB of 100.0 MB")
	h.see("NetA vs NetB")
	id := h.m.replays.job.id
	h.press("b")
	h.press("esc") // ignored while hidden
	if h.m.replays.job == nil {
		t.Fatal("key reached the job while hidden")
	}
	h.press("b")
	h.see("50.0 MB of 100.0 MB")
	h.press("q", "esc")
	<-stopped
	if h.m.replays.job != nil {
		t.Fatal("job still there")
	}
	close(release)
	h.send(jobDoneMsg{id: id, tl: game.Demo()})
	h.settle()
	if h.m.match != nil || h.m.replays.err != "" {
		t.Error("late result was used", h.m.replays.err)
	}
}

func TestFinishWhileHidden(t *testing.T) {
	release := make(chan struct{})
	h := newHarness(t, func(d *Deps, o *Options) {
		o.Open = "555"
		dl := d.Download
		d.Download = func(ctx context.Context, u string, p func(int64, int64)) (string, error) {
			<-release
			return dl(ctx, u, p)
		}
	})
	h.press("b")
	close(release)
	h.until("match", func() bool { return h.m.match != nil })
	h.notSee("MATCH SCREEN")
	if len(h.log) != 1 || h.log[0] != "hide true" {
		t.Error("match opened behind the boss screen is not paused", h.log)
	}
}

func TestOpenErrors(t *testing.T) {
	for name, c := range map[string]struct {
		open   string
		change func(*Deps)
		want   []string
	}{
		"bad text": {"hello", nil, []string{"That is not a match ID"}},
		"bad link": {"https://example.com/x", nil, []string{"does not point to a match"}},
		"no file":  {"C:/nope/missing.dem", nil, []string{"File not found", "missing.dem"}},
		"not ready": {"555", func(d *Deps) {
			d.Detail = func(context.Context, int64) (opendota.MatchDetail, error) {
				return opendota.MatchDetail{RadiantName: "Alpha", DireName: "Beta", RadiantScore: 31, DireScore: 20, Duration: 2712}, opendota.ErrReplayNotAvailable
			}
		}, []string{"Alpha vs Beta (31-20, 45:12)", "not available yet"}},
		"unknown": {"555", func(d *Deps) {
			d.Detail = func(context.Context, int64) (opendota.MatchDetail, error) {
				return opendota.MatchDetail{}, opendota.ErrMatchNotFound
			}
		}, []string{"Match 555: match not found"}},
		"expired": {"555", func(d *Deps) {
			d.Download = func(context.Context, string, func(int64, int64)) (string, error) { return "", valve.ErrReplayExpired }
		}, []string{"Replay is no longer"}},
		"corrupt": {"555", func(d *Deps) {
			d.Parse = func(context.Context, string, func(float64)) (*game.Timeline, error) {
				return nil, errors.New("bad data")
			}
		}, []string{"bad data", "incomplete", "555_1.dem.bz2", "Remove it"}},
		"empty": {"555", func(d *Deps) {
			d.Parse = func(context.Context, string, func(float64)) (*game.Timeline, error) {
				return game.NewTimeline(game.Info{}), nil
			}
		}, []string{"no match in it"}},
		"panic": {"555", func(d *Deps) {
			d.Parse = func(context.Context, string, func(float64)) (*game.Timeline, error) { panic("oops") }
		}, []string{"oops"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, func(d *Deps, o *Options) {
				o.Open = c.open
				if c.change != nil {
					c.change(d)
				}
			})
			h.until("error", func() bool { return h.m.replays.err != "" })
			// Wrapping may split a path, so compare without spaces.
			flat := strings.Join(strings.Fields(h.view()), "")
			for _, w := range c.want {
				if !strings.Contains(flat, strings.Join(strings.Fields(w), "")) {
					t.Errorf("missing %q in\n%s", w, h.view())
				}
			}
			if name == "corrupt" {
				if _, err := os.Stat(filepath.Join(h.dir, "555_1.dem.bz2")); err != nil {
					t.Error("the user's file was removed")
				}
			}
		})
	}
}

func TestTyping(t *testing.T) {
	h := newHarness(t, nil)
	h.press("tab")
	h.see("Alpha")
	h.press("/", "bq")
	if got := h.m.replays.input.Value(); got != "bq" || h.m.hidden || h.quit {
		t.Fatalf("typed %q", got)
	}
	h.press("ctrl+b")
	if !h.m.hidden {
		t.Fatal("ctrl+b must work while typing")
	}
	h.press("x", "b") // plain b returns; nothing is being typed on screen
	if got := h.m.replays.input.Value(); h.m.hidden || got != "bq" || !h.m.replays.input.Focused() {
		t.Fatalf("not back where it was: %q", got)
	}
	h.press("esc", "12")
	if got := h.m.replays.input.Value(); got != "12" {
		t.Fatalf("digits should start typing, got %q", got)
	}
	h.press("down")
	h.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("abc 77"), Paste: true})
	if got := h.m.replays.input.Value(); got != "abc 77" {
		t.Fatalf("paste gave %q", got)
	}
}

func TestWarning(t *testing.T) {
	h := newHarness(t, func(_ *Deps, o *Options) { o.Warning = "settings are damaged" })
	h.see("Settings are damaged")
	h.press("tab")
	h.see("Settings are damaged")
}

func TestQuit(t *testing.T) {
	h := newHarness(t, nil)
	h.press("q")
	h.until("quit", func() bool { return h.quit })
	h = newHarness(t, nil)
	h.press("k", "ctrl+b", "ctrl+c")
	h.until("quit while hidden", func() bool { return h.quit })
}

func TestMouse(t *testing.T) {
	h := newHarness(t, nil)
	h.see("Team3")
	click := func(x, y int) {
		h.send(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	}
	click(5, 6)
	if h.m.live.sel != 2 {
		t.Fatal("click selects", h.m.live.sel)
	}
	click(9, 0)
	h.see("Alpha")
	row := -1
	for i, l := range strings.Split(h.view(), "\n") {
		if strings.Contains(l, "Alpha") {
			row = i
		}
	}
	click(5, row)
	h.until("match", func() bool { return h.m.match != nil })
}

func TestSizes(t *testing.T) {
	long := strings.Repeat("長い名前", 30) + "\x1b[31m\r\n"
	many := matches(1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20)
	many[1].Info.RadiantName, many[1].Info.League = long, long
	many[2].HeroIDs = nil
	screens := map[string]func(*harness){
		"live": func(h *harness) {},
		"key":  func(h *harness) { h.press("k", "abc", "enter") },
		"boss": func(h *harness) { h.press("b") },
		"list": func(h *harness) { h.press("tab"); h.see("Alpha"); h.press("down") },
		"error": func(h *harness) {
			h.press("tab")
			h.see("Alpha")
			h.press("/", strings.Repeat("a/z ", 60), "enter")
			h.see("not found")
		},
		"job": func(h *harness) {
			h.m.deps.Detail = func(ctx context.Context, _ int64) (opendota.MatchDetail, error) {
				<-ctx.Done()
				return opendota.MatchDetail{}, ctx.Err()
			}
			h.press("tab", "9", "enter")
		},
	}
	for name, setup := range screens {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, nil)
			h.live.set(many, nil)
			h.press("r")
			h.see("長い")
			setup(h)
			for w := -1; w <= 130; w += 3 {
				for y := -1; y <= 45; y += 2 {
					h.send(tea.WindowSizeMsg{Width: w, Height: y})
					checkSize(t, h.m.View(), w, y)
				}
			}
			for _, s := range [][2]int{{80, 24}, {40, 12}, {120, 20}} {
				h.send(tea.WindowSizeMsg{Width: s[0], Height: s[1]})
				checkSize(t, h.m.View(), s[0], s[1])
				if testing.Verbose() {
					t.Logf("%v\n%s", s, h.view())
				}
				if strings.Contains(strings.ToLower(h.view()), "dota") {
					t.Error("the screen names the game")
				}
			}
		})
	}
}

func checkSize(t *testing.T, v string, w, h int) {
	t.Helper()
	if w <= 0 || h <= 0 {
		if v != "" {
			t.Fatalf("%dx%d not empty", w, h)
		}
		return
	}
	lines := strings.Split(v, "\n")
	if len(lines) != h {
		t.Fatalf("%dx%d has %d lines", w, h, len(lines))
	}
	for i, l := range lines {
		if ansi.StringWidth(l) != w {
			t.Fatalf("%dx%d line %d is %d wide: %q", w, h, i, ansi.StringWidth(l), l)
		}
	}
}

// The real match screen must stop and resume exactly, whatever was going on.
func TestHideRealScreen(t *testing.T) {
	for _, before := range []string{"", "?", " ", "++", "f"} {
		s := newMatchScreen(game.Demo(), 100, 30)
		for _, r := range before {
			s, _ = s.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		}
		view := s.View()
		s, _ = s.Hide(true)
		if s.(matchScreen).Model.Init() != nil {
			t.Errorf("%q: still playing while hidden", before)
		}
		time.Sleep(20 * time.Millisecond)
		s, _ = s.Hide(false)
		if s.View() != view {
			t.Errorf("%q: came back different", before)
		}
		if playing := s.(matchScreen).Model.Init() != nil; playing != (before != " ") {
			t.Errorf("%q: playing = %v", before, playing)
		}
	}
}

// At 16x a second lost on return would be 16 game seconds.
func TestHideKeepsGameTime(t *testing.T) {
	gameClock := regexp.MustCompile(`(-?)(\d+):(\d\d)`)
	at := func(s screen) int {
		p := gameClock.FindStringSubmatch(ansi.Strip(s.View()))
		if p == nil {
			t.Fatal("no clock on the screen")
		}
		min, _ := strconv.Atoi(p[2])
		sec, _ := strconv.Atoi(p[3])
		if p[1] != "" {
			return -min*60 - sec
		}
		return min*60 + sec
	}
	s := newMatchScreen(game.Demo(), 100, 30)
	stale := s.Init()
	for range 4 {
		s, _ = s.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'+'}})
	}
	from := at(s)
	s, _ = s.Hide(true)
	s, _ = s.Update(stale()) // the frame that was on its way
	time.Sleep(1200 * time.Millisecond)
	s, cmd := s.Hide(false)
	if cmd == nil {
		t.Fatal("nothing restarts the replay")
	}
	s, cmd = s.Update(cmd())
	if d := at(s) - from; d < 1 || d > 8 {
		t.Errorf("moved %d game seconds in one frame", d)
	}
	if cmd == nil {
		t.Error("playback stopped after one frame")
	}
}

func TestLiveKeepsRunningWhileHidden(t *testing.T) {
	info := game.Info{Live: true}
	tl := game.NewTimeline(info)
	tl.Append(game.Snapshot{Time: 1})
	s := newMatchScreen(tl, 100, 30)
	s, _ = s.Hide(true)
	if _, cmd := s.Update(s.Init()()); cmd == nil {
		t.Error("the frames of a live match stopped")
	}
}

// Runs the whole program without a terminal: it must play, hide, and leave
// the terminal as it was, also after a crash.
func TestProgram(t *testing.T) {
	for _, crash := range []bool{false, true} {
		h := newHarness(t, nil) // only for its dependencies
		m := New(h.m.deps, Options{Timeline: game.Demo()})
		if crash {
			m.newScreen = func(*game.Timeline, int, int) screen { panic("oops") }
		}
		in, keys := io.Pipe()
		var out bytes.Buffer
		p := tea.NewProgram(m, tea.WithInput(in), tea.WithOutput(&out), tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithoutSignalHandler())
		go func() {
			p.Send(tea.WindowSizeMsg{Width: 100, Height: 30})
			for _, k := range []string{"b", "b", "\x03"} {
				time.Sleep(150 * time.Millisecond)
				keys.Write([]byte(k))
			}
		}()
		time.AfterFunc(10*time.Second, p.Kill)
		_, err := p.Run()
		in.Close()
		if (err != nil) != crash {
			t.Fatalf("crash=%v: %v", crash, err)
		}
		s := out.String()
		for _, want := range []string{"\x1b[?1049h", "\x1b[?1049l", "\x1b[?25h", "\x1b[?1002l"} {
			if !strings.Contains(s, want) {
				t.Errorf("crash=%v: missing %q", crash, want)
			}
		}
		if !crash && (!strings.Contains(s, "\x1b]2;build\x07") || !strings.Contains(s, "Demo Radiant") || !strings.Contains(s, "passed")) {
			t.Error("title, match or boss screen never appeared")
		}
	}
}

func TestBossKeyWithCapsLock(t *testing.T) {
	h := newHarness(t, nil)
	h.press("B")
	if !h.m.hidden {
		t.Error("the screen stayed visible")
	}
	h.press("B")
	if h.m.hidden {
		t.Error("the screen did not come back")
	}
}

// Going up with k must not end in the text field, where b would be typed.
func TestVimUpStaysInList(t *testing.T) {
	h := newHarness(t, nil)
	h.press("tab")
	h.see("Alpha")
	h.press("kk", "b")
	if !h.m.hidden || h.m.replays.input.Value() != "" {
		t.Errorf("typed %q instead", h.m.replays.input.Value())
	}
}

func TestJobTitleIsNotChangedWhileShown(t *testing.T) {
	j := &job{}
	j.run(context.Background(), Deps{
		Find: func(int64) (valve.File, bool) { return valve.File{}, false },
		Detail: func(context.Context, int64) (opendota.MatchDetail, error) {
			return opendota.MatchDetail{RadiantName: "A", DireName: "B", Duration: 60}, opendota.ErrReplayNotAvailable
		},
	}, target{id: 5})
	// The UI reads the title at any time, so writing to it is a data race.
	if got := *j.title.Load(); got != "A vs B" {
		t.Errorf("title was modified to %q", got)
	}
}

func TestFeedErrorsAreExplained(t *testing.T) {
	h := newHarness(t, nil)
	h.see("Team1")
	h.press("enter")
	h.live.status(fmt.Errorf("cannot reach OpenDota: %w", context.DeadlineExceeded))
	h.until("status", func() bool { return len(h.log) == 1 })
	h.live.status(errors.New(`OpenDota failed: Get "https://api.opendota.com/api/live": EOF`))
	h.until("status", func() bool { return len(h.log) == 2 })
	if h.log[0] != "status the server took too long to answer" || strings.Contains(strings.ToLower(h.log[1]), "dota") {
		t.Error(h.log)
	}
}

func TestCleanLineSeparators(t *testing.T) {
	if got := clean("a\u2028b\u2029c"); got != "a b c" {
		t.Errorf("got %q", got)
	}
}

func TestTypingStartsEmpty(t *testing.T) {
	h := newHarness(t, func(d *Deps, _ *Options) {
		d.Download = func(ctx context.Context, _ string, _ func(int64, int64)) (string, error) {
			<-ctx.Done()
			return "", ctx.Err()
		}
	})
	h.press("tab")
	h.see("Alpha")
	h.press("/", "555", "enter")
	h.see("Downloading")
	h.press("esc", "/", "77")
	if got := h.m.replays.input.Value(); got != "77" {
		t.Errorf("after a cancel: %q", got)
	}
	h.press("esc", "/", "88")
	if got := h.m.replays.input.Value(); got != "88" {
		t.Errorf("after leaving the field: %q", got)
	}
	h.send(tea.MouseMsg{X: 20, Y: headLines, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if got := h.m.replays.input.Value(); got != "88" {
		t.Errorf("a click while typing lost the text: %q", got)
	}
}

func TestInterruptedDownloadCanBeRetried(t *testing.T) {
	var tries atomic.Int32
	h := newHarness(t, func(d *Deps, o *Options) {
		o.Open = "555"
		dl := d.Download
		d.Download = func(ctx context.Context, u string, p func(int64, int64)) (string, error) {
			if tries.Add(1) == 1 {
				return "", fmt.Errorf("%w: %w", valve.ErrDownloadReplay, io.ErrUnexpectedEOF)
			}
			return dl(ctx, u, p)
		}
	})
	h.see("Download was interrupted, press enter to try again")
	h.press("enter")
	h.until("match", func() bool { return h.m.match != nil })
}

func TestExplain(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connectex: No connection could be made")}
	proxy := &url.Error{Op: "Get", URL: "https://api.opendota.com/x", Err: &net.OpError{Op: "proxyconnect", Net: "tcp", Err: refused}}
	reset := &net.OpError{Op: "read", Net: "tcp", Err: errors.New("wsarecv: An existing connection was forcibly closed")}
	const offline, lost = "no network connection", "connection was lost"
	for _, c := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("%w: %w", opendota.ErrNetwork, proxy), offline},
		{fmt.Errorf("%w: %w", valve.ErrDownloadReplay, proxy), offline},
		{fmt.Errorf("cannot reach OpenDota: %w", &url.Error{Op: "Get", URL: "x", Err: refused}), offline},
		{fmt.Errorf("%w: Get x: proxyconnect tcp: connectex: y", steam.ErrNetwork), offline},
		{fmt.Errorf("%w: it answered HTTP 502", steam.ErrNetwork), "it answered HTTP 502"},
		{fmt.Errorf("%w: %w", opendota.ErrNetwork, io.ErrUnexpectedEOF), lost},
		{fmt.Errorf("cannot reach OpenDota: %w", &url.Error{Op: "Get", URL: "x", Err: io.EOF}), lost},
		{fmt.Errorf("%w: %w", valve.ErrDownloadReplay, reset), "download was interrupted"},
		{fmt.Errorf("%w: got 5 of 9 bytes", valve.ErrDownloadReplay), "download was interrupted"},
		{fmt.Errorf("%w: %w", opendota.ErrFetchMatchDetail, errors.New("invalid character '<'")), "unusable answer"},
		{&url.Error{Op: "Get", URL: "x", Err: errors.New("tls: odd")}, "cannot reach the server"},
		{fmt.Errorf("%w: server answered 503", valve.ErrDownloadReplay), "server answered 503"},
		{valve.ErrStalled, "stalled"},
	} {
		got := explain(c.err)
		if !strings.Contains(got, c.want) {
			t.Errorf("%v\n gives %q, want %q", c.err, got, c.want)
		}
		for _, raw := range []string{"EOF", "tcp", "connectex", "wsarecv", "invalid char", "tls:", "https://", "Dota"} {
			if strings.Contains(got, raw) {
				t.Errorf("%q still has %q", got, raw)
			}
		}
	}
}

// A damaged file is not a network problem.
func TestDamagedFileMessage(t *testing.T) {
	h := newHarness(t, func(d *Deps, o *Options) {
		o.Open = "555"
		d.Parse = func(context.Context, string, func(float64)) (*game.Timeline, error) {
			return nil, fmt.Errorf("read replay: %w", io.ErrUnexpectedEOF)
		}
	})
	h.see("the file ends too early")
	h.notSee("EOF")
	h.notSee("connection")
}

func TestRejectedKeyIsExplainedInMatch(t *testing.T) {
	h := newHarness(t, nil)
	h.live.key = true
	h.live.limited = true
	h.m.newScreen = newMatchScreen
	h.see("Team1")
	h.press("enter")
	h.see("Steam has no detailed data for this match")
	h.live.status(steam.ErrBadKey)
	h.live.status(nil)
	h.see("Steam rejected your key.")
	h.press("q", "enter") // still known for the next match
	h.settle()
	if h.m.match == nil {
		h.press("enter")
	}
	h.see("Steam rejected your key.")

	h = newHarness(t, nil)
	h.live.limited = true
	h.m.newScreen = newMatchScreen
	h.see("Team1")
	h.press("enter")
	h.see("need a free Steam key")
}
