package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/ronaudinho/drt/internal/client/steam"
	"github.com/ronaudinho/drt/internal/heroes"
	"github.com/ronaudinho/drt/internal/live"
	"github.com/ronaudinho/drt/internal/ui/viewer"
)

// ErrKeyFromEnv is SaveKey's answer when the key was stored but the one in
// the environment still wins.
var ErrKeyFromEnv = errors.New("STEAM_API_KEY is set and is used instead")

const keyPage = "https://steamcommunity.com/dev/apikey"

type liveTab struct {
	matches []live.Match
	sel     int
	offset  int

	loading int // number of the running refresh, 0 when idle
	cancel  context.CancelFunc
	tried   time.Time // start of the last refresh
	updated time.Time // last good refresh
	err     error

	form      *keyForm
	notice    string // about the Steam key
	noticeBad bool
	keyBad    bool // Steam refused the key; stays until there is a new one
}

// keyForm asks for the Steam key.
type keyForm struct {
	input textinput.Model
	err   string
}

type liveListMsg struct {
	id      int
	matches []live.Match
	err     error
}

type watchStatusMsg struct {
	id  int
	err error
	// badKey is set if any status so far was about a refused key, because the
	// good one that follows can replace it before the UI sees it.
	badKey bool
	next   tea.Cmd // waits for the following status
}

func newInput() textinput.Model {
	in := textinput.New()
	in.Prompt = ""
	in.Cursor.SetMode(cursor.CursorStatic)
	in.TextStyle = textStyle
	in.PlaceholderStyle = mutedStyle
	return in
}

func (l *liveTab) stop() {
	if l.cancel != nil {
		l.cancel()
	}
	l.cancel, l.loading = nil, 0
}

// autoRefresh refreshes the list if it is on screen and old.
func (m *Model) autoRefresh() tea.Cmd {
	l := &m.live
	if m.tab != tabLive || m.match != nil || m.hidden || l.loading != 0 ||
		(!l.tried.IsZero() && m.deps.Now().Sub(l.tried) < liveInterval) {
		return nil
	}
	return m.refreshLive()
}

func (m *Model) refreshLive() tea.Cmd {
	m.live.stop()
	ctx, cancel := context.WithTimeout(context.Background(), listTimeout)
	id, svc := m.newID(), m.deps.Live
	m.live.loading, m.live.cancel, m.live.tried = id, cancel, m.deps.Now()
	return func() tea.Msg {
		defer cancel()
		ms, err := svc.List(ctx)
		return liveListMsg{id, ms, err}
	}
}

func (l *liveTab) loaded(msg liveListMsg, now time.Time) {
	if msg.id != l.loading {
		return // cancelled or replaced
	}
	l.stop()
	l.err = msg.err
	if msg.err != nil {
		return // keep the old list
	}
	var key string
	if l.sel < len(l.matches) {
		key = matchKey(l.matches[l.sel])
	}
	l.matches, l.updated = msg.matches, now
	for i, x := range l.matches {
		if key != "" && matchKey(x) == key {
			l.sel = i
			break
		}
	}
	l.move(0)
}

func matchKey(m live.Match) string {
	if m.Info.MatchID != 0 {
		return fmt.Sprint(m.Info.MatchID)
	}
	return m.ServerSteamID
}

func (l *liveTab) move(d int) { l.sel = max(0, min(len(l.matches)-1, l.sel+d)) }

const liveTop = 2 // notice and column titles

// liveLayout is how many lines go to the list, and to the details of the
// selected match below it.
func liveLayout(h int) (rows, detail int) {
	if h >= 14 {
		detail = 4
	}
	return max(0, h-liveTop-detail), detail
}

func (l *liveTab) scroll(h int) {
	rows, _ := liveLayout(h)
	l.offset = scrollTo(l.offset, l.sel, len(l.matches), rows)
}

func (m *Model) liveKey(k tea.KeyMsg) tea.Cmd {
	l := &m.live
	rows, _ := liveLayout(m.bodyHeight())
	switch k.String() {
	case "up":
		l.move(-1)
	case "down":
		l.move(1)
	case "pgup":
		l.move(-rows)
	case "pgdown":
		l.move(rows)
	case "home":
		l.move(-len(l.matches))
	case "end":
		l.move(len(l.matches))
	case "r":
		return m.refreshLive()
	case "k":
		in := newInput()
		in.EchoMode = textinput.EchoPassword
		in.CharLimit = 200
		cmd := in.Focus()
		l.form, l.notice = &keyForm{input: in}, ""
		return cmd
	case "enter":
		return m.watch()
	}
	return nil
}

func (m *Model) liveClick(y int) tea.Cmd {
	rows, _ := liveLayout(m.bodyHeight())
	i := m.live.offset + y - liveTop
	if y < liveTop || y >= liveTop+rows || i >= len(m.live.matches) {
		return nil
	}
	if i == m.live.sel {
		return m.watch()
	}
	m.live.sel = i
	return nil
}

func (m *Model) watch() tea.Cmd {
	l := &m.live
	if l.sel >= len(l.matches) {
		return nil
	}
	l.stop()
	l.notice = ""
	ctx, cancel := context.WithCancel(context.Background())
	id := m.newID()
	// Holds only the newest status, so the feed never waits for the UI.
	status := make(chan error, 1)
	var badKey atomic.Bool
	tl := m.deps.Live.Watch(ctx, l.matches[l.sel], func(err error) {
		if errors.Is(err, steam.ErrBadKey) {
			badKey.Store(true)
		}
		select {
		case <-status:
		default:
		}
		select {
		case status <- err:
		default:
		}
	})
	var wait tea.Cmd
	wait = func() tea.Msg {
		select {
		case <-ctx.Done():
			return nil
		case err := <-status:
			return watchStatusMsg{id, err, badKey.Load(), wait}
		}
	}
	key := viewer.KeyNone
	switch {
	case l.keyBad:
		key = viewer.KeyRejected
	case m.deps.Live.HasKey():
		key = viewer.KeySet
	}
	show := m.show(tl, id, cancel)
	return tea.Batch(show, m.toMatch(key), wait)
}

func validKey(s string) bool {
	return len(s) == 32 && strings.Trim(strings.ToLower(s), "0123456789abcdef") == ""
}

func (m *Model) keyFormKey(k tea.KeyMsg) tea.Cmd {
	l := &m.live
	switch k.Type {
	case tea.KeyEsc:
		l.form = nil
		return nil
	case tea.KeyEnter:
		key := strings.TrimSpace(l.form.input.Value())
		if !validKey(key) {
			l.form.err = "A key has 32 characters, only 0-9 and A-F"
			return nil
		}
		svc, err := m.deps.SaveKey(key)
		m.deps.Live, l.form, l.keyBad = svc, nil, false
		l.notice, l.noticeBad = "Steam key saved", err != nil
		if errors.Is(err, ErrKeyFromEnv) {
			l.notice = "Saved, but STEAM_API_KEY is set and is used instead"
		} else if err != nil {
			why := strings.ReplaceAll(explain(err), key, "***")
			l.notice = "Key not saved, so it works only until you quit: " + why
		}
		return m.refreshLive()
	}
	l.form.err = ""
	var cmd tea.Cmd
	l.form.input, cmd = l.form.input.Update(k)
	return cmd
}

func liveTitle(m live.Match) string {
	i := m.Info
	switch league := clean(i.League); {
	case i.RadiantName != "" || i.DireName != "":
		return versus(i.RadiantName, i.DireName)
	case m.AvgMMR > 0:
		return "Ranked " + thousands(m.AvgMMR)
	case league != "":
		return league
	}
	return fmt.Sprintf("Match %d", i.MatchID)
}

func versus(radiant, dire string) string {
	if radiant = clean(radiant); radiant == "" {
		radiant = "Radiant"
	}
	if dire = clean(dire); dire == "" {
		dire = "Dire"
	}
	return radiant + " vs " + dire
}

func lead(n int) string {
	switch {
	case n > 0:
		return radiantStyle.Render("R +" + thousands(n))
	case n < 0:
		return direStyle.Render("D +" + thousands(-n))
	}
	return "even"
}

func (m Model) liveView(w, h int) (body []string, status, help string) {
	l := m.live
	if l.form != nil {
		return l.form.view(w, h), "", "enter save  esc cancel  ctrl+b hide"
	}
	switch {
	case l.loading != 0:
		status = "refreshing"
	case !l.updated.IsZero():
		status = "updated " + ago(m.deps.Now().Sub(l.updated))
	}
	help = "↑↓ select  enter watch  b hide  tab replays  q quit  r refresh  k key"

	top := ""
	switch {
	case l.err != nil && len(l.matches) > 0:
		top = errorStyle.Render("Could not refresh: " + explain(l.err))
	case l.notice != "" && l.noticeBad:
		top = errorStyle.Render(l.notice)
	case l.notice != "":
		top = textStyle.Render(l.notice)
	case l.keyBad:
		top = errorStyle.Render("Steam refused the key, so scores only. Press k to change it")
	case !m.deps.Live.HasKey():
		// Without a key a match changes only every few minutes.
		top = "Scores only, updated every few minutes. Press k to add a free Steam key for positions and stats"
		if w < len(top)+2 {
			top = "Scores only, every few minutes. Press k to add a free Steam key for more"
		}
		if w < len(top)+2 {
			top = "Scores only. k adds a free Steam key"
		}
		top = mutedStyle.Render(top)
	}
	body = []string{" " + top}

	if len(l.matches) == 0 {
		msg := []string{mutedStyle.Render("Loading live matches…")}
		switch {
		case l.loading != 0 && l.updated.IsZero():
		case l.err != nil:
			msg = []string{errorStyle.Render("Could not load live matches"),
				mutedStyle.Render(explain(l.err)), mutedStyle.Render("press r to try again")}
		case !l.updated.IsZero():
			msg = []string{mutedStyle.Render("No live matches right now")}
		}
		return append(body, centered(msg, w, h-2)...), status, help
	}

	rows, detail := liveLayout(h)
	body = append(body, mutedStyle.Render(liveRow(w, "MATCH", "TIME", "SCORE", "LEAD", "VIEWERS", "PICKS")))
	for i := l.offset; i < l.offset+rows; i++ {
		if i >= len(l.matches) {
			body = append(body, "")
			continue
		}
		x := l.matches[i]
		viewers := "-"
		if x.Spectators > 0 {
			viewers = thousands(x.Spectators)
		}
		row := liveRow(w, liveTitle(x), clock(x.GameTime), fmt.Sprintf("%d-%d", x.RadiantScore, x.DireScore),
			lead(x.GoldLead), viewers, picks(x.HeroIDs))
		body = append(body, mark(row, i == l.sel))
	}
	if detail > 0 {
		x := l.matches[l.sel]
		about := []string{liveTitle(x)}
		if league := clean(x.Info.League); league != "" && league != about[0] {
			about = append(about, league)
		}
		if x.Delay > 0 {
			about = append(about, clock(x.Delay)+" behind")
		}
		body = append(body, borderStyle.Render(strings.Repeat("─", w)),
			" "+textStyle.Render(strings.Join(about, " · ")),
			" "+radiantStyle.Render("Radiant  ")+mutedStyle.Render(heroNames(x.HeroIDs, 0)),
			" "+direStyle.Render("Dire     ")+mutedStyle.Render(heroNames(x.HeroIDs, 5)))
	}
	return body, status, help
}

func liveRow(w int, title, tm, score, lead, viewers, picks string) string {
	const (
		stats     = 8 + 7 + 9 + 9
		picksCols = 34
	)
	tw := w - 1 - stats - 1
	wide := tw >= picksCols+25
	if wide {
		tw -= picksCols
	}
	if tw < 14 { // narrow: the title matters more than the viewers
		return fit(" "+fit(title, w-1-stats+9-1)+fitRight(tm, 8)+fitRight(score, 7)+fitRight(lead, 9), w)
	}
	s := " " + fit(title, tw) + fitRight(tm, 8) + fitRight(score, 7) + fitRight(lead, 9) + fitRight(viewers, 9)
	if wide {
		s += "   " + fit(picks, picksCols-3)
	}
	return fit(s, w)
}

func heroAt(ids []int, slot int) int {
	if slot < len(ids) {
		return ids[slot]
	}
	return 0
}

func picks(ids []int) string {
	var b strings.Builder
	for i := 0; i < 10; i++ {
		if i == 5 {
			b.WriteString(" ")
		}
		abbr := "· "
		if id := heroAt(ids, i); id != 0 {
			abbr = heroes.ByID(id).Abbr
		}
		b.WriteString(fit(abbr, 2) + " ")
	}
	return b.String()
}

func heroNames(ids []int, from int) string {
	var names []string
	for i := from; i < from+5; i++ {
		if id := heroAt(ids, i); id != 0 {
			names = append(names, heroes.ByID(id).Name)
		}
	}
	if len(names) == 0 {
		return "not picked yet"
	}
	return strings.Join(names, ", ")
}

func (f *keyForm) view(w, h int) []string {
	bw := min(w-2, 50)
	in := f.input
	in.Width = bw - 3
	lines := []string{
		boldStyle.Render("Steam key"),
		mutedStyle.Render("Free, after signing in to Steam, at"),
		textStyle.Render(keyPage),
		mutedStyle.Render("Any domain name will do, like localhost"),
		"",
		accentStyle.Render("> ") + in.View(),
		errorStyle.Render(f.err),
	}
	for i := range lines {
		lines[i] = fit(lines[i], bw)
	}
	return centered(lines, w, h)
}
