// Package ui is the application shell: the Live and Replays lists, opening a
// match, and the boss key.
package ui

import (
	"context"
	"errors"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/ronaudinho/drt/internal/client/opendota"
	"github.com/ronaudinho/drt/internal/client/valve"
	"github.com/ronaudinho/drt/internal/game"
	"github.com/ronaudinho/drt/internal/live"
	"github.com/ronaudinho/drt/internal/ui/panels"
	"github.com/ronaudinho/drt/internal/ui/viewer"
)

const (
	windowTitle = "build" // seen in the taskbar, so it stays neutral

	minWidth, minHeight = 40, 12

	heartbeat    = 500 * time.Millisecond
	liveInterval = 30 * time.Second
	listTimeout  = 25 * time.Second
)

// LiveService lists and follows live matches; *live.Service implements it.
type LiveService interface {
	HasKey() bool
	List(ctx context.Context) ([]live.Match, error)
	Watch(ctx context.Context, m live.Match, onStatus func(error)) *game.Timeline
}

// Deps is everything the shell needs from outside. All are required but Now.
type Deps struct {
	Live LiveService
	// SaveKey stores a new Steam key and returns a service that uses it,
	// even when storing fails.
	SaveKey func(key string) (LiveService, error)

	ReplayDir string // only shown; the functions below know where to look
	Files     func() ([]valve.File, error)
	Find      func(matchID int64) (valve.File, bool)
	RecentPro func(ctx context.Context) ([]opendota.ProMatch, error)
	Detail    func(ctx context.Context, matchID int64) (opendota.MatchDetail, error)
	Download  func(ctx context.Context, url string, onProgress func(done, total int64)) (string, error)
	Parse     func(ctx context.Context, path string, onProgress func(float64)) (*game.Timeline, error)

	Now func() time.Time
}

// Options says what to show first.
type Options struct {
	Open     string         // match ID, link or file to open at once
	Timeline *game.Timeline // already loaded match, for the demo
	Warning  string         // startup problem, shown above the lists
}

type tab int

const (
	tabLive tab = iota
	tabReplays
)

var tabNames = [...]string{"Live", "Replays"}

// Model is the root of the program.
type Model struct {
	deps    Deps
	started time.Time
	w, h    int
	tab     tab
	hidden  bool // the boss screen covers everything
	nextID  int  // last number given to a job, refresh or match

	live    liveTab
	replays replaysTab

	match     screen // nil while a list is showing
	matchID   int    // feed reports for any other match are stale
	matchEnd  context.CancelFunc
	newScreen func(tl *game.Timeline, w, h int) screen

	initial Options
}

type (
	beatMsg  struct{}
	startMsg struct{}
)

// New builds the program's model.
func New(d Deps, o Options) Model {
	if d.Now == nil {
		d.Now = time.Now
	}
	m := Model{deps: d, started: d.Now(), initial: o, replays: newReplaysTab(d.ReplayDir), newScreen: newMatchScreen}
	if o.Warning != "" {
		m.live.notice, m.live.noticeBad = capital(clean(o.Warning)), true
		m.replays.err = m.live.notice
	}
	if o.Open != "" || o.Timeline != nil {
		m.tab = tabReplays
	}
	return m
}

// beat drives everything that changes by itself: ages, progress, the boss
// screen and refreshing the live list.
func beat() tea.Cmd {
	return tea.Tick(heartbeat, func(time.Time) tea.Msg { return beatMsg{} })
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(tea.SetWindowTitle(windowTitle), beat(), func() tea.Msg { return startMsg{} })
}

// Close stops all background work. Call it when the program has ended.
func (m Model) Close() {
	m.live.stop()
	m.replays.stop()
	if m.matchEnd != nil {
		m.matchEnd()
	}
}

func (m *Model) newID() int {
	m.nextID++
	return m.nextID
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.update(msg)
	if m.match == nil { // a playing match updates many times a second
		m.live.scroll(m.bodyHeight())
		m.replays.scroll(m.w, m.bodyHeight())
	}
	return m, cmd
}

func (m *Model) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		if m.match != nil {
			return m.toMatch(msg)
		}
		return nil
	case startMsg:
		return m.start()
	case beatMsg:
		return tea.Batch(beat(), m.autoRefresh())
	case tea.KeyMsg:
		return m.key(msg)
	case tea.MouseMsg:
		return m.mouse(msg)
	case viewer.BackMsg:
		if m.match == nil {
			return nil
		}
		m.matchEnd()
		m.match, m.matchEnd = nil, nil
		return m.enterTab()
	case watchStatusMsg:
		if m.match == nil || msg.id != m.matchID {
			return nil
		}
		var state tea.Cmd
		if msg.badKey {
			m.live.keyBad = true
			state = m.toMatch(viewer.KeyRejected)
		}
		err := msg.err
		if err != nil {
			err = errors.New(explain(err))
		}
		return tea.Batch(state, m.toMatch(viewer.StatusMsg{Err: err}), msg.next)
	case liveListMsg:
		m.live.loaded(msg, m.deps.Now())
		return nil
	case filesMsg:
		m.replays.filesLoaded(msg)
		return nil
	case proMsg:
		m.replays.proLoaded(msg)
		return nil
	case jobDoneMsg:
		return m.jobDone(msg)
	}
	// Anything else belongs to the match, such as its frames, or to a text
	// field, such as a clipboard paste.
	if m.match != nil {
		return m.toMatch(msg)
	}
	if in := m.typing(); in != nil {
		var cmd tea.Cmd
		*in, cmd = in.Update(msg)
		return cmd
	}
	return nil
}

func (m *Model) start() tea.Cmd {
	o := m.initial
	m.initial = Options{}
	if o.Timeline != nil {
		return m.show(o.Timeline, m.newID(), func() {})
	}
	cmd := m.enterTab()
	if o.Open != "" {
		// As if it had been typed, so that enter tries again after an error.
		focus := m.replays.focus()
		m.replays.input.SetValue(o.Open)
		cmd = tea.Batch(cmd, focus, m.openText(o.Open))
	}
	return cmd
}

func (m *Model) key(k tea.KeyMsg) tea.Cmd {
	name := k.String()
	if name == "ctrl+c" {
		m.Close()
		return tea.Quit
	}
	// B too: with caps lock on, the boss key matters just as much.
	if name == "ctrl+b" || ((name == "b" || name == "B") && (m.hidden || m.typing() == nil)) {
		m.hidden = !m.hidden
		if m.match == nil {
			return nil
		}
		var cmd tea.Cmd
		m.match, cmd = m.match.Hide(m.hidden)
		return cmd
	}
	switch {
	case m.hidden:
		return nil
	case m.match != nil:
		return m.toMatch(k)
	case m.tab == tabLive && m.live.form != nil:
		return m.keyFormKey(k)
	case m.tab == tabReplays && m.replays.job != nil:
		if name == "esc" {
			m.replays.cancelJob()
			m.replays.input.Reset()
			m.replays.input.Blur()
		}
		return nil
	case m.typing() != nil:
		return m.inputKey(k)
	}
	switch name {
	case "q":
		m.Close()
		return tea.Quit
	case "tab", "shift+tab", "left", "right":
		return m.switchTab(1 - m.tab)
	}
	if m.tab == tabLive {
		return m.liveKey(k)
	}
	return m.replaysKey(k)
}

func (m *Model) mouse(e tea.MouseMsg) tea.Cmd {
	switch {
	case m.hidden:
		return nil
	case m.match != nil:
		return m.toMatch(e)
	case m.tooSmall(), m.replays.job != nil, m.live.form != nil:
		return nil
	case e.Button == tea.MouseButtonWheelUp:
		m.move(-1)
	case e.Button == tea.MouseButtonWheelDown:
		m.move(1)
	case e.Button != tea.MouseButtonLeft || e.Action != tea.MouseActionPress:
	case e.Y == 0:
		x := 1 // as drawn by View
		for i, n := range tabNames {
			if e.X >= x && e.X < x+len(n)+2 && tab(i) != m.tab {
				return m.switchTab(tab(i))
			}
			x += len(n) + 2
		}
	case m.tab == tabLive:
		return m.liveClick(e.Y - headLines)
	default:
		return m.replaysClick(e.Y - headLines)
	}
	return nil
}

func (m *Model) move(d int) {
	if m.tab == tabLive {
		m.live.move(d)
	} else {
		m.replays.move(d)
	}
}

func (m *Model) switchTab(t tab) tea.Cmd {
	m.tab = t
	m.replays.input.Blur()
	return m.enterTab()
}

// enterTab loads what a list needs when it comes into view.
func (m *Model) enterTab() tea.Cmd {
	if m.tab == tabLive {
		return m.autoRefresh()
	}
	return tea.Batch(m.loadFiles(), m.loadPro(false))
}

// show switches to a match. stop ends whatever feeds tl.
func (m *Model) show(tl *game.Timeline, id int, stop context.CancelFunc) tea.Cmd {
	m.replays.input.Blur()
	m.match, m.matchID, m.matchEnd = m.newScreen(tl, m.w, m.h), id, stop
	cmd := m.match.Init()
	if m.hidden { // finished loading behind the boss screen
		var hide tea.Cmd
		m.match, hide = m.match.Hide(true)
		cmd = tea.Batch(cmd, hide)
	}
	return cmd
}

func (m *Model) toMatch(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	m.match, cmd = m.match.Update(msg)
	return cmd
}

const headLines = 2 // tabs and a rule

func (m Model) bodyHeight() int { return max(0, m.h-headLines-1) }

func (m Model) tooSmall() bool { return m.w < minWidth || m.h < minHeight }

func (m Model) View() string {
	switch {
	case m.w <= 0 || m.h <= 0:
		return ""
	case m.hidden:
		return panels.Boss(m.deps.Now().Sub(m.started), m.w, m.h)
	case m.tooSmall():
		return block(centered([]string{mutedStyle.Render("terminal too small")}, m.w, m.h), m.w, m.h)
	case m.match != nil:
		return m.match.View()
	}
	tabs := " "
	for i, n := range tabNames {
		st := mutedStyle
		if tab(i) == m.tab {
			st = accentStyle.Bold(true)
		}
		tabs += " " + st.Render(n) + " "
	}
	draw := m.replaysView
	if m.tab == tabLive {
		draw = m.liveView
	}
	body, status, help := draw(m.w, m.bodyHeight())
	return strings.Join([]string{
		spread(tabs, mutedStyle.Render(status)+" ", m.w),
		borderStyle.Render(strings.Repeat("─", m.w)),
		block(body, m.w, m.bodyHeight()),
		helpLine(help, m.w),
	}, "\n")
}

// helpLine shows "key action" pairs separated by two spaces, leaving out the
// last ones when there is no room.
func helpLine(help string, w int) string {
	line := "  "
	for _, p := range strings.Split(help, "  ") {
		k, action, _ := strings.Cut(p, " ")
		s := textStyle.Render(k) + " " + mutedStyle.Render(action)
		if ansi.StringWidth(line+s) > w {
			break
		}
		line += s + "  "
	}
	return fit(line, w)
}

// scrollTo moves offset as little as possible to keep line sel in view.
func scrollTo(offset, sel, n, rows int) int {
	if rows <= 0 {
		return 0
	}
	offset = max(min(offset, sel), sel-rows+1)
	return max(0, min(offset, n-rows))
}

// mark finishes a list row: the selected one is bright and has a bar.
func mark(row string, selected bool) string {
	if selected {
		return accentStyle.Render("▌") + boldStyle.Render(ansi.Strip(strings.TrimPrefix(row, " ")))
	}
	return row
}
