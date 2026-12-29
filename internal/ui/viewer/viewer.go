// Package viewer is the match screen, for replays and live matches alike.
package viewer

import (
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/ronaudinho/drt/internal/game"
	"github.com/ronaudinho/drt/internal/ui/panels"
)

// BackMsg is sent when the user leaves the match.
type BackMsg struct{}

// StatusMsg reports the health of a live feed; nil Err means healthy.
type StatusMsg struct{ Err error }

// noticeExpired removes the notice with the same id.
type noticeExpired struct{ id int64 }

const noticeTime = 6 * time.Second

type screen int

const (
	screenBoth screen = iota
	screenMap
	screenStats
)

// Model is the match screen. Boss mode is handled by the root model, which
// keeps passing it messages while hidden.
type Model struct {
	tl            *game.Timeline
	width, height int
	play          playback

	sort     panels.Column
	reverse  bool
	selected int // slot, -1 for none
	screen   screen
	faces    bool
	hideLog  bool
	help     bool
	dragging bool

	feedErr  string // last error of an unhealthy feed
	notice   string // short message shown in the status for a moment
	noticeID int64
}

// New shows tl. A replay starts playing from its first snapshot; a live
// match starts at, and follows, the newest data.
func New(tl *game.Timeline, width, height int) Model {
	return newWithClock(tl, width, height, time.Now)
}

func newWithClock(tl *game.Timeline, width, height int, now func() time.Time) Model {
	m := Model{tl: tl, width: width, height: height, selected: -1}
	m.play = newPlayback(tl, now)
	return m
}

func (m Model) Init() tea.Cmd { return m.play.tick() }

// SetHidden tells the match that something covers it, or no longer does. A
// playhead that is not following live data stands still meanwhile, so that
// nothing is missed; whether the user had paused it stays as it was.
func (m Model) SetHidden(hidden bool) (Model, tea.Cmd) {
	m.play.observe()
	m.play.held = hidden && m.play.started && !m.play.following
	m.dragging = false // the button may be released while covered
	return m, m.play.schedule()
}

func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	m.play.observe()
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tickMsg:
		if msg.id != m.play.tickID {
			return m, nil // left over from an earlier chain
		}
		m.play.advance()
		m.play.tickID = 0 // used up; schedule starts the next one
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case StatusMsg:
		cmd = m.feedStatus(msg.Err)
	case noticeExpired:
		if msg.id == m.noticeID {
			m.notice = ""
		}
	case tea.MouseMsg:
		m.mouse(msg)
	case tea.KeyMsg:
		cmd = m.key(msg.String())
	}
	return m, tea.Batch(cmd, m.play.schedule())
}

// say shows a short message in the status for a few seconds.
func (m *Model) say(text string) tea.Cmd {
	m.notice, m.noticeID = text, nextID()
	id := m.noticeID
	return tea.Tick(noticeTime, func(time.Time) tea.Msg { return noticeExpired{id} })
}

func (m *Model) feedStatus(err error) tea.Cmd {
	if err == nil {
		if m.feedErr != "" {
			m.feedErr, m.notice = "", ""
		}
		return nil
	}
	text := cleanLine(err.Error())
	if text == "" {
		text = "update failed"
	}
	if text == m.feedErr {
		return nil // already told; the status keeps saying "retrying"
	}
	m.feedErr = text
	return m.say(text)
}

func (m *Model) key(k string) tea.Cmd {
	if m.help {
		m.help = false // any key closes the help
		return nil
	}
	p := &m.play
	switch k {
	case "q", "backspace":
		return back
	case "esc":
		if m.selected < 0 {
			return back
		}
		m.selected = -1
	case "?":
		m.help = true
	case " ":
		p.toggle()
	case "left":
		p.seek(p.pos - 10)
	case "right":
		p.seek(p.pos + 10)
	case "shift+left":
		p.seek(p.pos - 60)
	case "shift+right":
		p.seek(p.pos + 60)
	case "+", "=":
		p.changeSpeed(1)
	case "-", "_":
		p.changeSpeed(-1)
	case "[":
		if !p.previousKill() {
			return m.say("no earlier kill")
		}
	case "]":
		if !p.nextKill() {
			return m.say("no later kill")
		}
	case "home", "g":
		p.seek(p.start)
	case "end", "G":
		p.toEnd()
	case "s":
		m.sort, m.reverse = (m.sort+1)%panels.NumColumns, false
	case "1", "2", "3", "4", "5", "6", "7":
		m.sort, m.reverse = panels.Column(k[0]-'1'), false
	case "r":
		m.reverse = !m.reverse
	case "up", "k":
		m.moveSelection(-1)
	case "down", "j":
		m.moveSelection(1)
	case "f":
		m.faces = !m.faces
	case "m":
		if m.tl.Info().Limited {
			return m.say("no map without positions")
		}
		m.toggleScreen(screenMap)
	case "t":
		m.toggleScreen(screenStats)
	case "l":
		m.hideLog = !m.hideLog
	}
	return nil
}

func back() tea.Msg { return BackMsg{} }

func (m *Model) toggleScreen(s screen) {
	if m.screen == s {
		s = screenBoth
	}
	m.screen = s
}

// moveSelection walks the rows as the table shows them. The selection is a
// slot, not a row, so it stays on its hero when the rows reorder.
func (m *Model) moveSelection(by int) {
	s, ok := m.tl.At(m.play.pos)
	if !ok || len(s.Players) == 0 {
		return
	}
	var slots []int
	if !m.tl.Info().Limited { // that table is always in slot order
		slots = panels.SortedSlots(s, m.sort, m.reverse)
	}
	if len(slots) == 0 {
		for _, p := range s.Players {
			slots = append(slots, p.Slot)
		}
	}
	at := -1
	for i, slot := range slots {
		if slot == m.selected {
			at = i
		}
	}
	switch {
	case at >= 0:
		at = max(0, min(len(slots)-1, at+by))
	case by > 0:
		at = 0
	default:
		at = len(slots) - 1
	}
	m.selected = slots[at]
}

func (m *Model) mouse(msg tea.MouseMsg) {
	if m.help || m.tooSmall() {
		m.dragging = false
		return
	}
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		m.play.seek(m.play.pos + 10)
		return
	case tea.MouseButtonWheelDown:
		m.play.seek(m.play.pos - 10)
		return
	}
	switch msg.Action {
	case tea.MouseActionRelease:
		m.dragging = false
		return
	case tea.MouseActionPress:
		m.dragging = msg.Button == tea.MouseButtonLeft && msg.Y == m.barRow()
	}
	if !m.dragging {
		return
	}
	// A drag may wander off the bar's row; only its column matters.
	if t, ok := panels.BarTime(m.play.start, m.play.end, msg.X, m.width); ok {
		m.play.seek(t)
	}
}

// cleanLine makes outside text safe for one line of the screen.
func cleanLine(s string) string {
	s = strings.Join(strings.Fields(ansi.Strip(s)), " ")
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) { // Cf: text direction overrides etc.
			return -1
		}
		return r
	}, s)
}
