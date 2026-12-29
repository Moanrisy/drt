package panels

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/ronaudinho/drt/internal/game"
	"github.com/ronaudinho/drt/internal/heroes"
	"github.com/ronaudinho/drt/internal/theme"
)

// chromeMinName is how far a team name shrinks before both names are dropped.
const chromeMinName = 4

// Header is one line: clock, team names, score, gold lead, right-aligned status.
func Header(s game.Snapshot, info game.Info, status string, w int) string {
	if w <= 0 {
		return ""
	}
	clock := chromeClock(s.Time)
	radiant, dire := chromeTeamName(info.RadiantName, "Radiant"), chromeTeamName(info.DireName, "Dire")
	status = strings.TrimSpace(strings.NewReplacer("\r", "", "\n", " ", "\t", " ").Replace(status))
	lead := chromeLead(s.GoldLead)

	// Everything but the names: " clock  R - D  +lead  status ".
	score := fmt.Sprintf("%d - %d", s.RadiantScore, s.DireScore)
	core := 1 + len(clock) + 2 + len(score) + 1
	leadW, statusW := chromeGap(lead), chromeGap(status)

	radiant, dire = chromeFitNames(radiant, dire, w-core-leadW-statusW-2)
	if radiant == "" { // no names; see what else still fits
		if core+leadW > w {
			lead, leadW = "", 0
		}
		if free := w - core - leadW; statusW > free {
			// A cut status is still useful unless only a sliver is left.
			if free >= 6 {
				status = ansi.Truncate(status, free-2, "…")
			} else {
				status = ""
			}
		}
		if core > w {
			compact := chromeColor(theme.Text, clock) + " " +
				chromeColor(theme.Radiant, fmt.Sprint(s.RadiantScore)) +
				chromeColor(theme.Muted, "-") +
				chromeColor(theme.Dire, fmt.Sprint(s.DireScore))
			return chromeFit(compact, w)
		}
	} else {
		radiant, dire = radiant+" ", " "+dire
	}

	left := " " + chromeColor(theme.Text, clock) + "  " +
		chromeColor(theme.Radiant, fmt.Sprintf("%s%d", radiant, s.RadiantScore)) +
		chromeColor(theme.Muted, " - ") +
		chromeColor(theme.Dire, fmt.Sprintf("%d%s", s.DireScore, dire))
	if lead != "" {
		c := theme.Radiant
		if s.GoldLead < 0 {
			c = theme.Dire
		}
		left += "  " + chromeColor(c, lead)
	}
	if status == "" {
		return chromeFit(left, w)
	}
	return chromeFit(left, w-lipgloss.Width(status)-1) + status + " "
}

// chromeGap is the width of an optional header part with its separator.
func chromeGap(part string) int {
	if part == "" {
		return 0
	}
	return 2 + lipgloss.Width(part)
}

func chromeTeamName(name, fallback string) string {
	if name = chromeClean(name); name == "" {
		return fallback
	}
	return name
}

// chromeFitNames shortens the longer name first until both fit in total
// cells. Both are empty when even the short forms do not fit.
func chromeFitNames(a, b string, total int) (string, string) {
	aw, bw := lipgloss.Width(a), lipgloss.Width(b)
	if aw+bw <= total {
		return a, b
	}
	if min(aw, chromeMinName)+min(bw, chromeMinName) > total {
		return "", ""
	}
	half := total / 2
	switch {
	case aw <= half:
		bw = total - aw
	case bw <= half:
		aw = total - bw
	default:
		aw, bw = total-half, half
	}
	return chromeShorten(a, aw), chromeShorten(b, bw)
}

// chromeShorten cuts plain text to w cells without leaving "word …".
func chromeShorten(s string, w int) string {
	if lipgloss.Width(s) <= w {
		return s
	}
	return strings.TrimRight(ansi.Truncate(s, w-1, ""), " ") + "…"
}

// chromeLead is the size of the lead; its colour says whose it is.
func chromeLead(gold int) string {
	if gold < 0 {
		gold = -gold
	}
	switch {
	case gold == 0:
		return ""
	case gold < 1000:
		return fmt.Sprintf("+%d", gold)
	case gold < 100_000:
		return fmt.Sprintf("+%d.%dk", gold/1000, gold%1000/100)
	}
	return fmt.Sprintf("+%dk", gold/1000)
}

// chromeMinTrack is the shortest track worth giving space up to labels for.
const chromeMinTrack = 12

// chromeTrack is the geometry of Bar, shared with BarTime so that clicks
// land where they look. It must not depend on the current time.
type chromeTrack struct {
	start, end float64
	x, n       int // first cell and cell count
	label      int // width of each label, 0 when hidden
}

func chromeLayout(start, end float64, w int) chromeTrack {
	if !(end > start) { // also catches NaN
		end = start
	}
	// No time in between has a longer clock than the two ends.
	label := max(len(chromeClock(start)), len(chromeClock(end)))
	t := chromeTrack{start: start, end: end, x: label + 2, n: w - 2*(label+2), label: label}
	if t.n < chromeMinTrack {
		t.x, t.n, t.label = 0, w, 0
	}
	return t
}

// cell is the nearest cell to a time, counted from the start of the track.
func (t chromeTrack) cell(tm float64) int {
	if !(tm > t.start) || t.end <= t.start {
		return 0
	}
	if tm >= t.end {
		return t.n - 1
	}
	return int(math.Round((tm - t.start) / (t.end - t.start) * float64(t.n-1)))
}

// time is the inverse of cell.
func (t chromeTrack) time(cell int) float64 {
	if t.n < 2 {
		return t.start
	}
	if cell == t.n-1 {
		return t.end // exact, free of rounding
	}
	return t.start + (t.end-t.start)*float64(cell)/float64(t.n-1)
}

// chromeMark sums up the events that share one cell.
type chromeMark struct {
	kind  game.EventKind
	team  game.Team
	set   bool
	kills [2]int
}

func (m *chromeMark) add(e game.Event) {
	team := game.Radiant
	if e.Team == game.Dire {
		team = game.Dire
	}
	if e.Kind == game.EventKill {
		m.kills[team]++
	}
	switch {
	case !m.set || e.Kind > m.kind: // Roshan over buildings over kills
		m.kind, m.team, m.set = e.Kind, team, true
	case e.Kind == game.EventKill && m.kind == e.Kind:
		// The team with more kills here; the latest one on a tie.
		if m.kills[team] >= m.kills[1-team] {
			m.team = team
		}
	case e.Kind == m.kind:
		m.team = team
	}
}

// Bar is the one-line timeline: elapsed part, kill ticks, end time.
func Bar(start, end, now float64, events []game.Event, w int) string {
	if w <= 0 {
		return ""
	}
	t := chromeLayout(start, end, w)
	marks := make([]chromeMark, t.n)
	if t.end > t.start {
		for _, e := range events {
			if e.Time >= t.start && e.Time <= t.end && e.Kind < game.EventOther {
				marks[t.cell(e.Time)].add(e)
			}
		}
	}

	var b strings.Builder
	if t.label > 0 {
		shown := math.Max(t.start, math.Min(t.end, now))
		b.WriteString(" " + chromeColor(theme.Text, fmt.Sprintf("%*s", t.label, chromeClock(shown))) + " ")
	}
	// Neighbours of one colour are styled together to keep the output small.
	head := t.cell(now)
	var run strings.Builder
	var runColor lipgloss.Color
	for i, m := range marks {
		glyph, color := chromeGlyph(m, i < head)
		if i == head {
			glyph, color = "●", theme.Text
		}
		if color != runColor && run.Len() > 0 {
			b.WriteString(chromeColor(runColor, run.String()))
			run.Reset()
		}
		runColor = color
		run.WriteString(glyph)
	}
	b.WriteString(chromeColor(runColor, run.String()))
	if t.label > 0 {
		b.WriteString(" " + chromeColor(theme.Muted, fmt.Sprintf("%-*s", t.label, chromeClock(t.end))) + " ")
	}
	return b.String()
}

func chromeGlyph(m chromeMark, played bool) (string, lipgloss.Color) {
	switch {
	case !m.set && played:
		return "━", theme.Muted
	case !m.set:
		return "─", theme.Border
	case m.kind == game.EventRoshan:
		return "◆", theme.Team(m.team)
	case m.kind == game.EventBuilding:
		return "■", theme.Team(m.team)
	case played:
		return "┻", theme.Team(m.team)
	}
	return "┴", theme.Team(m.team)
}

// BarTime converts a click at cell x of Bar into a time; ok is false outside the track.
func BarTime(start, end float64, x, w int) (tm float64, ok bool) {
	if w <= 0 || !(end > start) {
		return 0, false
	}
	t := chromeLayout(start, end, w)
	if x < t.x || x >= t.x+t.n {
		return 0, false
	}
	return t.time(x - t.x), true
}

// Log lists the latest events up to now, newest last. s supplies hero names.
func Log(events []game.Event, s game.Snapshot, now float64, w, h int) string {
	if w <= 0 || h <= 0 {
		return ""
	}
	n := sort.Search(len(events), func(i int) bool { return events[i].Time > now })
	shown := events[max(0, n-h):n]

	clockW := 0
	for _, e := range shown {
		clockW = max(clockW, len(chromeClock(e.Time)))
	}
	lines := make([]string, h)
	for i := range lines {
		line := ""
		if i < len(shown) {
			e := shown[i]
			line = chromeColor(theme.Muted, fmt.Sprintf("%*s ", clockW, chromeClock(e.Time))) + chromeEvent(e, s)
		}
		lines[i] = chromeFit(line, w)
	}
	return strings.Join(lines, "\n")
}

func chromeEvent(e game.Event, s game.Snapshot) string {
	switch e.Kind {
	case game.EventKill:
		victim := chromeHero(s, e.Victim)
		if e.Killer < 0 {
			return victim + chromeColor(theme.Muted, " died")
		}
		return chromeHero(s, e.Killer) + chromeColor(theme.Muted, " killed ") + victim
	case game.EventBuilding, game.EventRoshan:
		return chromeColor(theme.Team(e.Team), chromeClean(e.Text))
	}
	return chromeColor(theme.Muted, chromeClean(e.Text))
}

func chromeHero(s game.Snapshot, slot int) string {
	for _, p := range s.Players {
		if p.Slot == slot && p.HeroID != 0 {
			return chromeColor(theme.Player(slot), heroes.ByID(p.HeroID).Abbr)
		}
	}
	return chromeColor(theme.Player(slot), "?")
}

// chromeClock formats game time as m:ss; minutes keep counting past an hour.
func chromeClock(tm float64) string {
	if !(math.Abs(tm) < 1e8) { // NaN or nonsense
		tm = 0
	}
	sec, sign := int(math.Floor(tm)), ""
	if sec < 0 {
		sec, sign = -sec, "-"
	}
	return fmt.Sprintf("%s%d:%02d", sign, sec/60, sec%60)
}

// chromeClean makes text from the internet safe to print on one line.
func chromeClean(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r): // Cf: text direction overrides etc.
			return -1
		}
		return r
	}, ansi.Strip(s))
	return strings.Join(strings.Fields(s), " ")
}

func chromeColor(c lipgloss.Color, s string) string {
	return lipgloss.NewStyle().Foreground(c).Render(s)
}

// chromeFit cuts or pads a styled line to exactly w cells.
func chromeFit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "…")
	return s + strings.Repeat(" ", max(0, w-lipgloss.Width(s)))
}
