package viewer

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/ronaudinho/drt/internal/game"
	"github.com/ronaudinho/drt/internal/theme"
	"github.com/ronaudinho/drt/internal/ui/mapview"
	"github.com/ronaudinho/drt/internal/ui/panels"
)

const (
	minWidth, minHeight = 40, 12

	chromeRows = 3  // header, timeline, hints
	tableRows  = 11 // column titles and ten heroes
	totalRows  = 3  // team totals, or team headings when limited
	detailRows = 6
	detailMost = 9 // with mana and all the figures
	minLogRows = 3
	// Half blocks make 16 by 8 cells a square picture.
	portraitW, portraitH = 16, 8
	pictureW, pictureH   = 8, 4
	minDetailW           = 30
	maxStats             = 56 // the map gets any width beyond this first
)

var muted, text, border lipgloss.Style

func init() {
	theme.Styles(func() {
		muted = lipgloss.NewStyle().Foreground(theme.Muted)
		text = lipgloss.NewStyle().Foreground(theme.Text)
		border = lipgloss.NewStyle().Foreground(theme.Border)
	})
}

func (m Model) tooSmall() bool { return m.width < minWidth || m.height < minHeight }

// barRow is the screen row of the timeline.
func (m Model) barRow() int { return m.height - 2 }

func (m Model) View() string {
	w, h := m.width, m.height
	if w <= 0 || h <= 0 {
		return ""
	}
	if m.tooSmall() {
		return center(muted.Render("terminal too small"), w, h)
	}
	info := m.tl.Info()
	snap, ok := m.tl.At(m.play.pos)
	bodyH := h - chromeRows

	var body, bar string
	if ok {
		events := m.play.events
		bar = panels.Bar(m.play.start, m.play.end, m.play.pos, m.play.seen(), w)
		body = m.body(snap, info, events, w, bodyH)
	} else {
		body = center(muted.Render(m.emptyText(info)), w, bodyH)
	}
	if m.help {
		body = center(helpText(), w, bodyH)
	}
	return mapview.Settle(strings.Join([]string{
		fit(panels.Header(snap, info, m.status(), w), w, 1),
		body,
		fit(bar, w, 1),
		fit(m.hints(w), w, 1),
	}, "\n"))
}

func (m Model) emptyText(info game.Info) string {
	if info.Live && !m.tl.Ended() {
		return "waiting for the first update"
	}
	if !m.tl.Ended() {
		return "loading"
	}
	return "nothing was recorded for this match"
}

// limitedText says why there are no positions and stats.
func (m Model) limitedText() string {
	switch m.keyState {
	case KeyRejected:
		return "Steam rejected your key. Leave the match and press k to change it."
	case KeySet:
		return "Steam has no detailed data for this match; showing scores only."
	}
	return "Positions and stats need a free Steam key."
}

func (m Model) status() string {
	s := m.play.status()
	if m.feedErr != "" && m.play.live() {
		s = join(s, "(retrying)")
	}
	return s
}

func (m Model) body(s game.Snapshot, info game.Info, events []game.Event, w, h int) string {
	if info.Limited {
		note := ansi.Wrap(m.limitedText(), w, "")
		noteH := lipgloss.Height(note) + 1
		return stack(fit(muted.Render(note), w, noteH), m.stats(s, info, events, w, h-noteH, true))
	}
	switch m.screen {
	case screenMap:
		mw := min(w, 2*h)
		return center(m.mapView(s, mw, squareHeight(mw, h)), w, h)
	case screenStats:
		return m.stats(s, info, events, w, h, true)
	}
	if w < 60 && h >= 22 { // narrow and tall: map above the table
		mapH := min(w/2, h-tableRows)
		return stack(
			center(m.mapView(s, min(w, 2*mapH), mapH), w, mapH),
			m.stats(s, info, events, w, h-mapH, true))
	}

	const gap = 3 // " │ "
	right := min(maxStats, w*47/100)
	mapW := min(2*h, w-gap-right)
	right = w - gap - mapW
	mapH := squareHeight(mapW, h)
	left := m.mapView(s, mapW, mapH)
	logRight := true
	if spare := h - mapH; spare > 0 {
		logRight = false
		below := ""
		if !m.hideLog {
			below = panels.Log(events, s, m.play.pos, mapW, spare-1)
		}
		left = stack(left, fit("", mapW, 1), fit(below, mapW, spare-1))
	}
	rule := strings.TrimSuffix(strings.Repeat(border.Render(" │ ")+"\n", h), "\n")
	return lipgloss.JoinHorizontal(lipgloss.Top, left, rule, m.stats(s, info, events, right, h, logRight))
}

// squareHeight is the map height that looks square at width w, or all of h
// when the difference is too small to put anything else there.
func squareHeight(w, h int) int {
	if sq := (w + 1) / 2; h-sq > minLogRows {
		return sq
	}
	return h
}

func (m Model) mapView(s game.Snapshot, w, h int) string {
	return fit(mapview.Render(s, mapview.Options{Width: w, Height: h, Faces: m.faces, Selected: m.selected}), w, h)
}

// stats stacks the table, the selected hero and the log, as height allows.
func (m Model) stats(s game.Snapshot, info game.Info, events []game.Event, w, h int, withLog bool) string {
	p, hasDetail := playerAt(s, m.selected)
	hasDetail = hasDetail && !info.Limited
	portrait, faceW, detailH := "", portraitW, detailRows
	if hasDetail && m.faces && p.HeroID != 0 && mapview.Pictures() {
		if faceW = pictureW; w >= faceW+2+minDetailW && h > tableRows+pictureH {
			portrait = strings.Join(mapview.Picture(p, pictureW, pictureH, false), "\n")
		}
	} else if hasDetail && m.faces && p.HeroID != 0 && w >= portraitW+2+minDetailW && h > tableRows+portraitH {
		if portrait = mapview.Portrait(p.HeroID, portraitW, portraitH); portrait != "" {
			detailH = portraitH
		}
	}
	rows, want := min(h, tableRows), tableRows+totalRows
	if hasDetail {
		want += 1 + detailH
	}
	if h >= want {
		rows += totalRows
	}
	parts := []string{fit(panels.Table(s, panels.TableOptions{
		Width: w, Height: rows, Sort: m.sort, Reverse: m.reverse,
		Selected: m.selected, Limited: info.Limited,
	}), w, rows)}
	left := h - rows
	if hasDetail && left >= 3 {
		free := left - detailH - 1
		if withLog && !m.hideLog && free > minLogRows {
			free -= minLogRows + 1
		}
		detailH = max(detailH, min(detailMost, detailH+free))
		n := min(left, detailH+1)
		detail := ""
		if portrait != "" {
			dw := w - faceW - 2
			detail = lipgloss.JoinHorizontal(lipgloss.Top, fit(portrait, faceW+2, n-1), fit(panels.Detail(p, dw, n-1), dw, n-1))
		} else {
			detail = panels.Detail(p, w, n-1)
		}
		parts = append(parts, fit("", w, 1), fit(detail, w, n-1))
		left -= n
	}
	if withLog && !m.hideLog && left > minLogRows {
		parts = append(parts, fit("", w, 1), fit(panels.Log(events, s, m.play.pos, w, left-1), w, left-1))
		left = 0
	}
	if left > 0 {
		parts = append(parts, fit("", w, left))
	}
	return stack(parts...)
}

func playerAt(s game.Snapshot, slot int) (game.Player, bool) {
	for _, p := range s.Players {
		if p.Slot == slot {
			return p, true
		}
	}
	return game.Player{}, false
}

// hints lists as many keys as fit, always ending with help, hide and back. A
// notice takes the place of the others for a while.
func (m Model) hints(w int) string {
	show := func(h [2]string) string { return text.Render(h[0]) + " " + muted.Render(h[1]) }
	hide := show([2]string{"b", "hide"})
	tail := show([2]string{"?", "help"}) + "  " + hide + "  " + show([2]string{"q", "back"})
	if m.notice != "" {
		if lipgloss.Width(m.notice)+2+lipgloss.Width(tail) > w {
			tail = hide
		}
		return text.Render(ansi.Truncate(m.notice, w-2-lipgloss.Width(tail), "…")) + "  " + tail
	}
	pause := "pause"
	if !m.play.playing || m.play.atEnd() {
		pause = "play"
	}
	hints := [][2]string{{"space", pause}, {"←→", "10s"}, {"[ ]", "kills"}, {"+-", "speed"}, {"s", "sort"},
		{"↑↓", "select"}, {"r", "reverse"}, {"f", "faces"}, {"m", "map"}, {"t", "stats"}, {"l", "log"}}
	if m.tl.Info().Limited { // the rest has nothing to work on
		hints = [][2]string{hints[0], hints[1], hints[3], hints[5]}
	}
	if m.play.live() {
		live := [2]string{"G", "live"}
		hints = append(hints[:2:2], append([][2]string{live}, hints[2:]...)...)
	}
	line := ""
	for _, h := range hints {
		next := line + show(h) + "  "
		if lipgloss.Width(next)+lipgloss.Width(tail) > w {
			break
		}
		line = next
	}
	return line + tail
}

func helpText() string {
	// Nine rows, so that it fits the smallest screen.
	rows := [][2]string{
		{"space", "pause   + - speed"},
		{"← →", "10 s   shift 60 s"},
		{"[ ]", "previous / next kill"},
		{"home end", "start / end or live"},
		{"s 1-7", "sort   r reverse"},
		{"↑ ↓", "select   esc clear"},
		{"f", "faces   l log"},
		{"m t", "only map / stats"},
		{"q", "back   b hide"},
	}
	var b []string
	for _, r := range rows {
		key := r[0] + strings.Repeat(" ", 10-lipgloss.Width(r[0]))
		b = append(b, text.Render(key)+muted.Render(r[1]))
	}
	return stack(b...)
}

func stack(parts ...string) string { return strings.Join(parts, "\n") }

// fit cuts and pads s to exactly w by h cells.
func fit(s string, w, h int) string {
	if w <= 0 || h <= 0 {
		return ""
	}
	in := strings.Split(s, "\n")
	out := make([]string, h)
	for i := range out {
		if i < len(in) {
			out[i] = in[i]
			if ansi.StringWidth(out[i]) > w {
				out[i] = ansi.Truncate(out[i], w, "")
			}
		}
		out[i] += strings.Repeat(" ", w-ansi.StringWidth(out[i]))
	}
	return strings.Join(out, "\n")
}

// center puts s in the middle of w by h cells.
func center(s string, w, h int) string {
	sw, sh := min(w, lipgloss.Width(s)), min(h, lipgloss.Height(s))
	left, top := strings.Repeat(" ", (w-sw)/2), (h-sh)/2
	lines := make([]string, top, h)
	for _, l := range strings.Split(fit(s, sw, sh), "\n") {
		lines = append(lines, left+l)
	}
	return fit(strings.Join(lines, "\n"), w, h)
}
