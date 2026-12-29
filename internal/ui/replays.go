package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/ronaudinho/drt/internal/client/opendota"
	"github.com/ronaudinho/drt/internal/client/valve"
)

// proInterval is how long the recent matches stay fresh enough to reuse.
const proInterval = 5 * time.Minute

type replaysTab struct {
	input  textinput.Model
	sel    string // key of the selected item
	offset int    // first visible line of the list
	err    string // why the last replay did not open

	files     []valve.File
	filesID   int // newest request
	filesErr  error
	filesDone bool

	pro       []opendota.ProMatch
	proID     int // running request, 0 when idle
	proCancel context.CancelFunc
	proTried  time.Time
	proErr    error

	dir string // where downloads go
	job *job
}

type (
	filesMsg struct {
		id    int
		files []valve.File
		err   error
	}
	proMsg struct {
		id  int
		pro []opendota.ProMatch
		err error
	}
)

func newReplaysTab(dir string) replaysTab {
	in := newInput()
	in.Placeholder = "match ID, link or file"
	in.CharLimit = 2000
	return replaysTab{input: in, dir: dir}
}

func (r *replaysTab) stop() {
	if r.proCancel != nil {
		r.proCancel()
	}
	r.proCancel, r.proID = nil, 0
	if r.job != nil {
		r.cancelJob()
	}
}

// focus starts typing. Text left from earlier goes, or a new ID would be added
// to it, but not when the field already has the focus.
func (r *replaysTab) focus() tea.Cmd {
	if !r.input.Focused() {
		r.input.Reset()
	}
	return r.input.Focus()
}

// typing returns the text field that takes keys now, or nil.
func (m *Model) typing() *textinput.Model {
	switch {
	case m.match != nil:
		return nil
	case m.tab == tabLive && m.live.form != nil:
		return &m.live.form.input
	case m.tab == tabReplays && m.replays.job == nil && m.replays.input.Focused():
		return &m.replays.input
	}
	return nil
}

func (m *Model) loadFiles() tea.Cmd {
	id, list := m.newID(), m.deps.Files
	m.replays.filesID = id
	return func() tea.Msg {
		files, err := list()
		return filesMsg{id, files, err}
	}
}

func (r *replaysTab) filesLoaded(msg filesMsg) {
	if msg.id != r.filesID {
		return
	}
	r.filesDone, r.filesErr = true, msg.err
	if msg.err == nil {
		r.files = msg.files
	}
}

func (m *Model) loadPro(force bool) tea.Cmd {
	r := &m.replays
	if r.proID != 0 || (!force && !r.proTried.IsZero() && m.deps.Now().Sub(r.proTried) < proInterval) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), listTimeout)
	id, get := m.newID(), m.deps.RecentPro
	r.proID, r.proCancel, r.proTried = id, cancel, m.deps.Now()
	return func() tea.Msg {
		defer cancel()
		pro, err := get(ctx)
		return proMsg{id, pro, err}
	}
}

func (r *replaysTab) proLoaded(msg proMsg) {
	if msg.id != r.proID {
		return
	}
	r.proID, r.proCancel, r.proErr = 0, nil, msg.err
	if msg.err == nil {
		r.pro = msg.pro
	}
}

// item is a replay that can be opened: a file, a pro match, or both.
type item struct {
	key  string
	file *valve.File
	pro  *opendota.ProMatch
}

// line is one line of the list: an item, or text between them.
type line struct {
	text string
	item *item
}

func (r *replaysTab) proByID(id int64) *opendota.ProMatch {
	for i := range r.pro {
		if r.pro[i].MatchID == id {
			return &r.pro[i]
		}
	}
	return nil
}

// lines lays out both sections. A pro match that is already downloaded is
// listed only among the files.
func (r *replaysTab) lines() []line {
	head := func(s string) line { return line{text: "  " + textStyle.Render(s)} }
	note := func(s string) line { return line{text: "    " + mutedStyle.Render(s)} }
	out := []line{head("On this computer")}
	local := map[int64]bool{}
	for i := range r.files {
		f := &r.files[i]
		local[f.MatchID] = true
		out = append(out, line{item: &item{key: f.Path, file: f, pro: r.proByID(f.MatchID)}})
	}
	switch {
	case r.filesErr != nil:
		out = append(out, note("Could not read the replay folder: "+explain(r.filesErr)))
	case !r.filesDone:
		out = append(out, note("Looking…"))
	case len(r.files) == 0:
		out = append(out, note("Nothing yet. Downloads go to "+clean(r.dir)))
	}
	out = append(out, line{}, head("Recent pro matches"))
	for i := range r.pro {
		if p := &r.pro[i]; !local[p.MatchID] {
			out = append(out, line{item: &item{key: fmt.Sprint(p.MatchID), pro: p}})
		}
	}
	switch {
	case r.proErr != nil:
		out = append(out, note("Could not load: "+explain(r.proErr)))
	case len(r.pro) == 0 && (r.proID != 0 || r.proTried.IsZero()):
		out = append(out, note("Loading…"))
	case len(r.pro) == 0:
		out = append(out, note("None found"))
	}
	return out
}

// selected finds the selected line. Without a valid choice it is the first
// item, or -1 when there are none.
func (r *replaysTab) selected(ls []line) int {
	first := -1
	for i, l := range ls {
		if l.item == nil {
			continue
		}
		if l.item.key == r.sel {
			return i
		}
		if first < 0 {
			first = i
		}
	}
	return first
}

// move steps over d items, stopping at the ends. It reports whether the
// selection moved.
func (r *replaysTab) move(d int) bool {
	ls := r.lines()
	at := r.selected(ls)
	if at < 0 {
		return false
	}
	from, step := at, 1
	if d < 0 {
		step, d = -1, -d
	}
	for i := at + step; d > 0 && i >= 0 && i < len(ls); i += step {
		if ls[i].item != nil {
			at = i
			d--
		}
	}
	r.sel = ls[at].item.key
	return at != from
}

// top is what stands above the list: the input and the latest error, which
// may need several lines because it can hold a full path.
func (r *replaysTab) top(w, h int) []string {
	in := r.input
	in.Width = max(1, w-10)
	label := mutedStyle
	if in.Focused() {
		label = accentStyle
	}
	top := []string{" " + label.Render("Open >") + " " + in.View()}
	if r.err != "" {
		ls := strings.Split(ansi.Wrap(r.err, max(1, w-2), `\/ `), "\n")
		for _, l := range ls[:min(len(ls), max(1, h-5))] {
			top = append(top, " "+errorStyle.Render(l))
		}
	}
	return append(top, "")
}

func (r *replaysTab) scroll(w, h int) {
	ls := r.lines()
	sel := r.selected(ls)
	rows := h - len(r.top(w, h))
	if sel == 1 {
		r.offset = 0 // shows the heading too
		return
	}
	r.offset = scrollTo(r.offset, max(0, sel), len(ls), rows)
}

func (m *Model) replaysKey(k tea.KeyMsg) tea.Cmd {
	r := &m.replays
	switch k.String() {
	case "up":
		if !r.move(-1) {
			return r.focus()
		}
	case "k": // stops at the top: in the field, the next k would be typed
		r.move(-1)
	case "down", "j":
		r.move(1)
	case "pgup":
		r.move(-max(1, m.bodyHeight()-4))
	case "pgdown":
		r.move(max(1, m.bodyHeight()-4))
	case "home", "g":
		r.move(-1 << 20)
	case "end", "G":
		r.move(1 << 20)
	case "r":
		return tea.Batch(m.loadFiles(), m.loadPro(true))
	case "enter":
		return m.openSelected()
	case "/":
		return r.focus()
	default:
		// Pasting, or typing a match ID or quoted path, needs no "/" first.
		if k.Type == tea.KeyRunes && !k.Alt && len(k.Runes) > 0 &&
			(k.Paste || strings.ContainsRune(`0123456789"`, k.Runes[0])) {
			return tea.Batch(r.focus(), m.inputKey(k))
		}
	}
	return nil
}

func (m *Model) inputKey(k tea.KeyMsg) tea.Cmd {
	r := &m.replays
	switch k.Type {
	case tea.KeyEsc, tea.KeyDown, tea.KeyTab:
		r.input.Blur()
		return nil
	case tea.KeyEnter:
		return m.openText(r.input.Value())
	}
	r.err = ""
	var cmd tea.Cmd
	r.input, cmd = r.input.Update(k)
	return cmd
}

func (m *Model) replaysClick(y int) tea.Cmd {
	r := &m.replays
	if y == 0 {
		return r.focus()
	}
	ls := r.lines()
	top := len(r.top(m.w, m.bodyHeight()))
	i := y - top + r.offset
	if y < top || y >= m.bodyHeight() || i >= len(ls) || ls[i].item == nil {
		return nil
	}
	r.input.Blur()
	if i == r.selected(ls) {
		return m.openSelected()
	}
	r.sel = ls[i].item.key
	return nil
}

func (m *Model) openSelected() tea.Cmd {
	ls := m.replays.lines()
	i := m.replays.selected(ls)
	if i < 0 {
		return nil
	}
	it := ls[i].item
	m.replays.sel = it.key
	if it.file != nil {
		return m.open(target{path: it.file.Path}, it.title())
	}
	return m.open(target{id: it.pro.MatchID}, it.title())
}

// openText opens what was typed, or says why it cannot.
func (m *Model) openText(s string) tea.Cmd {
	t, err := parseTarget(s)
	if err != nil {
		m.replays.err = capital(err.Error())
		return nil
	}
	title := fmt.Sprintf("Match %d", t.id)
	if t.path != "" {
		title = fileName(t.path)
	}
	return m.open(t, title)
}

func (it *item) title() string {
	switch {
	case it.pro != nil:
		return versus(it.pro.RadiantName, it.pro.DireName)
	case it.file.MatchID != 0:
		return fmt.Sprintf("Match %d", it.file.MatchID)
	}
	return fileName(it.file.Path)
}

func (it *item) row(w int, now time.Time) string {
	var (
		when          time.Time
		extra, result string
	)
	if p := it.pro; p != nil {
		if p.StartTime > 0 {
			when = time.Unix(p.StartTime+int64(p.Duration), 0)
		}
		result = fmt.Sprintf("%d-%d", p.RadiantScore, p.DireScore)
		extra = clean(p.LeagueName)
	}
	if f := it.file; f != nil {
		when, extra = f.ModTime, bytesText(f.Size)
	}
	age := ""
	if !when.IsZero() {
		age = ago(now.Sub(when))
	}
	ew := 0
	if w >= 70 {
		ew = min(40, w/3)
	}
	s := "    " + fit(it.title(), w-4-8-10-ew-1) + fitRight(result, 8) + fitRight(age, 10)
	if ew > 0 {
		s += "  " + mutedStyle.Render(fit(extra, ew-2))
	}
	return fit(s, w)
}

func (m Model) replaysView(w, h int) (body []string, status, help string) {
	r := m.replays
	if r.job != nil {
		return r.job.view(w, h), "", "esc cancel  b hide"
	}
	help = "↑↓ select  enter open  b hide  / type  tab live  q quit  r refresh"
	if r.input.Focused() {
		help = "enter open  esc back to list  ctrl+b hide"
	}
	if r.proID != 0 {
		status = "refreshing"
	}
	body = r.top(w, h)
	ls := r.lines()
	sel := r.selected(ls)
	for i := r.offset; i < len(ls) && len(body) < h; i++ {
		if ls[i].item == nil {
			body = append(body, ls[i].text)
			continue
		}
		body = append(body, mark(ls[i].item.row(w, m.deps.Now()), i == sel && !r.input.Focused()))
	}
	return body, status, help
}
