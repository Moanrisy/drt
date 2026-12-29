// Package panels draws everything around the map.
package panels

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/lucasb-eyer/go-colorful"

	"github.com/ronaudinho/drt/internal/game"
	"github.com/ronaudinho/drt/internal/heroes"
	"github.com/ronaudinho/drt/internal/theme"
)

// Column is a stat the table can sort by and emphasise.
type Column int

const (
	NetWorth Column = iota
	KDA
	Gold
	LastHits
	GPM
	Level
	Items
	NumColumns
)

func (c Column) String() string {
	switch c {
	case NetWorth:
		return "Net worth"
	case KDA:
		return "K/D/A"
	case Gold:
		return "Gold"
	case LastHits:
		return "LH/DN"
	case GPM:
		return "GPM/XPM"
	case Level:
		return "Level"
	case Items:
		return "Items"
	}
	return ""
}

type TableOptions struct {
	Width, Height int
	Sort          Column
	Reverse       bool
	Selected      int  // slot, -1 for none
	Limited       bool // source has no player stats
}

// SortedSlots is the row order Table uses, for moving the selection.
func SortedSlots(s game.Snapshot, c Column, reverse bool) []int {
	ps := sortedPlayers(s, c, reverse)
	out := make([]int, len(ps))
	for i, p := range ps {
		out[i] = p.Slot
	}
	return out
}

func sortedPlayers(s game.Snapshot, c Column, reverse bool) []game.Player {
	ps := append([]game.Player(nil), s.Players...)
	sort.SliceStable(ps, func(i, j int) bool {
		a, b := sortKey(ps[i], c), sortKey(ps[j], c)
		for k := range a {
			if a[k] != b[k] {
				return (a[k] > b[k]) != reverse
			}
		}
		// Ties ignore reverse, so equal rows never swap places.
		return ps[i].Slot < ps[j].Slot
	})
	return ps
}

// sortKey lists the values to compare, most important first, bigger is better.
func sortKey(p game.Player, c Column) [3]int {
	switch c {
	case KDA:
		return [3]int{p.Kills, -p.Deaths, p.Assists}
	case Gold:
		return [3]int{p.Gold}
	case LastHits:
		return [3]int{p.LastHits, p.Denies}
	case GPM:
		return [3]int{p.GPM, p.XPM}
	case Level:
		return [3]int{p.Level}
	}
	return [3]int{p.NetWorth} // Items too: worth is the best measure of items
}

// statDim is for figures that are neither emphasised nor inactive.
const statDim = lipgloss.Color("#9AA1AC")

const (
	statusWidth = 4 // "120s" or "dead"
	minBar      = 5
	wantBar     = 8
	maxBar      = 16
	minItems    = 14
	minName     = 10 // shorter reads worse than a two-letter code
)

// tableLayout says what fits in a given width. Zero widths mean "not shown".
type tableLayout struct {
	width, gap int
	name       int // also holds the respawn time, at its right end
	fullName   bool
	cols       []tableCol // the sorted column first
	bar        int
}

type tableCol struct {
	col   Column
	head  string
	width int
}

// newCol sizes an ordinary column for its largest usual value.
func newCol(c Column) tableCol {
	switch c {
	case Level:
		return tableCol{c, "Lvl", 3}
	case NetWorth:
		return tableCol{c, "NW", 5}
	case KDA:
		return tableCol{c, c.String(), 8}
	case LastHits:
		return tableCol{c, c.String(), 7}
	case GPM:
		return tableCol{c, c.String(), 9}
	case Gold:
		return tableCol{c, c.String(), 5}
	}
	return tableCol{c, c.String(), minItems}
}

func layoutTable(ps []game.Player, o TableOptions) tableLayout {
	l := tableLayout{width: o.Width, gap: 1, name: 2}
	if o.Width >= 68 { // narrower, the columns need the room more
		l.gap = 2
	}
	arrow := "▼"
	if o.Reverse {
		arrow = "▲"
	}
	main := newCol(o.Sort)
	main.head = arrow + o.Sort.String()
	if o.Sort == Items {
		main.width = max(minItems, o.Width/3)
	}

	// marker, dot, space, name, sorted column
	left := o.Width - (3 + l.name + l.gap + main.width)
	if left < 0 && o.Sort == Items {
		main.width = max(1, main.width+left)
		left = 0
	}
	grow := func(to int) {
		if n := min(to-l.name, left); n > 0 {
			l.name += n
			left -= n
		}
	}
	if left >= 1+statusWidth {
		grow(l.name + 1 + statusWidth)
	}
	l.cols = []tableCol{main}

	add := func(cs ...Column) {
		for _, c := range cs {
			if tc := newCol(c); c != o.Sort && left >= l.gap+tc.width {
				l.cols = append(l.cols, tc)
				left -= l.gap + tc.width
			}
		}
	}
	add(Level, KDA, NetWorth)
	full := l.name
	for _, p := range ps {
		full = max(full, lipgloss.Width(heroName(p)))
	}
	// A shortened name still reads better than a two-letter code, but more
	// columns are worth more than the last letters of a few long names.
	if n := min(full, minName); l.name+left >= n {
		grow(n)
		l.fullName = true
	}
	add(LastHits, GPM)
	if l.fullName {
		grow(full)
	}
	add(Gold)
	if l.fullName {
		grow(full + 1 + statusWidth)
	}
	hasBar := o.Sort != Items
	if hasBar && left > wantBar {
		l.bar = wantBar
		left -= 1 + wantBar
	}
	add(Items)

	// Spare cells go to whatever can use them.
	for i := range l.cols {
		if l.cols[i].col == Items && left > 0 {
			l.cols[i].width += left
			left = 0
		}
	}
	if hasBar && l.bar == 0 && left > minBar {
		l.bar = minBar
		left -= 1 + minBar
	}
	if l.bar > 0 && left > 0 {
		l.bar = min(maxBar, l.bar+left)
	}
	return l
}

// Table is the spectator stats list: a heading and one line per player.
func Table(s game.Snapshot, o TableOptions) string {
	if o.Width <= 0 || o.Height <= 0 {
		return ""
	}
	if o.Sort < 0 || o.Sort >= NumColumns {
		o.Sort = NetWorth
	}
	if len(s.Players) == 0 {
		return statBlock([]string{statStyle(theme.Muted).Render("Waiting for players")}, o.Width, o.Height)
	}
	if o.Limited {
		return limitedTable(s, o)
	}
	ps := sortedPlayers(s, o.Sort, o.Reverse)
	l := layoutTable(ps, o)
	most := 0
	for _, p := range ps {
		most = max(most, sortKey(p, o.Sort)[0])
	}

	var lines []string
	space := o.Height
	if o.Height >= 3 { // with less, a heading would crowd out the players
		lines = append(lines, l.heading())
		space--
	}
	from, to := rowWindow(ps, o.Selected, space)
	for _, p := range ps[from:to] {
		lines = append(lines, l.row(p, p.Slot == o.Selected, most))
	}
	if o.Height-len(lines) >= 3 && to-from == len(ps) {
		lines = append(lines, "", l.totals(ps, game.Radiant), l.totals(ps, game.Dire))
	}
	return statBlock(lines, o.Width, o.Height)
}

// rowWindow picks the n rows to draw so that the selected one is among them.
func rowWindow(ps []game.Player, selected, n int) (from, to int) {
	n = max(0, min(n, len(ps)))
	for i, p := range ps {
		if p.Slot == selected && i >= n {
			from = i - n + 1
		}
	}
	return from, from + n
}

func (l tableLayout) heading() string {
	var b strings.Builder
	for i, c := range l.cols {
		st, gap := statStyle(theme.Muted), l.gap
		if i == 0 {
			st = statStyle(theme.Text).Bold(true)
			gap += 3 + l.name
			if c.col != Items { // a long title may reach over the names
				c.width, gap = c.width+gap, 0
			}
		}
		b.WriteString(strings.Repeat(" ", gap) + st.Render(c.align(c.head)))
		if i == 0 && l.bar > 0 {
			b.WriteString(strings.Repeat(" ", 1+l.bar))
		}
	}
	return b.String()
}

func (c tableCol) align(s string) string {
	if c.col == Items {
		return statPad(s, c.width)
	}
	return statPadLeft(s, c.width)
}

func (l tableLayout) row(p game.Player, selected bool, most int) string {
	dead := isDead(p)
	name := heroName(p)
	if !l.fullName {
		name = "--"
		if p.HeroID != 0 {
			name = heroes.ByID(p.HeroID).Abbr
		}
	}
	nameStyle, main, other := statStyle(theme.Text), statStyle(theme.Text).Bold(true), statStyle(statDim)
	if dead || p.HeroID == 0 {
		nameStyle, main, other = statStyle(theme.Muted), statStyle(theme.Muted), statStyle(theme.Muted)
	}
	marker, dot := " ", statStyle(theme.Player(p.Slot)).Render("●")
	if selected {
		marker = statStyle(theme.Accent).Render("▸")
		nameStyle = nameStyle.Bold(true)
	}
	status, nameWidth := "", l.name
	if dead {
		dot = statStyle(theme.Muted).Render("×") // as on the map
		// The time stays bright: it is what one looks for in a dead row.
		if t := respawnText(p); l.name >= 2+1+len(t) {
			status = " " + statStyle(theme.Text).Render(t)
			nameWidth -= 1 + len(t)
		}
	}

	var b strings.Builder
	b.WriteString(marker + dot + " " + nameStyle.Render(statPad(name, nameWidth)) + status)
	for i, c := range l.cols {
		st := other
		if i == 0 {
			st = main
		}
		b.WriteString(strings.Repeat(" ", l.gap) + st.Render(c.align(cellText(p, c.col, c.width))))
		if i == 0 && l.bar > 0 {
			col := statMute(theme.Team(p.Team))
			if dead {
				col = theme.Border
			}
			b.WriteString(" " + statStyle(col).Render(statPad(thinBar(sortKey(p, c.col)[0], most, l.bar), l.bar)))
		}
	}
	return b.String()
}

// totals is a team's line below the players, in the same columns.
func (l tableLayout) totals(ps []game.Player, t game.Team) string {
	var sum game.Player
	for _, p := range ps {
		if p.Team != t {
			continue
		}
		sum.Kills += p.Kills
		sum.Deaths += p.Deaths
		sum.Assists += p.Assists
		sum.NetWorth += p.NetWorth
		sum.Gold += p.Gold
		sum.LastHits += p.LastHits
		sum.Denies += p.Denies
		sum.GPM += p.GPM
		sum.XPM += p.XPM
	}
	name := teamName(t)
	if l.name < len(name) {
		name = name[:1]
	}
	var b strings.Builder
	b.WriteString("   " + statStyle(theme.Team(t)).Render(statPad(name, l.name)))
	for i, c := range l.cols {
		text := ""
		if c.col != Level && c.col != Items { // a summed level says nothing
			text = cellText(sum, c.col, c.width)
		}
		b.WriteString(strings.Repeat(" ", l.gap) + statStyle(statDim).Render(c.align(text)))
		if i == 0 && l.bar > 0 {
			b.WriteString(strings.Repeat(" ", 1+l.bar))
		}
	}
	return b.String()
}

// limitedTable lists who plays what when the source has no player stats.
func limitedTable(s game.Snapshot, o TableOptions) string {
	ps := sortedPlayers(s, o.Sort, o.Reverse)
	// The two teams are drawn as groups, whatever the source filled in.
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].Slot < ps[j].Slot })
	nameWidth := 0
	for _, p := range ps {
		nameWidth = max(nameWidth, lipgloss.Width(heroName(p)))
	}
	row := func(p game.Player) string {
		marker, st := " ", statStyle(theme.Text)
		if p.HeroID == 0 {
			st = statStyle(theme.Muted)
		}
		if p.Slot == o.Selected {
			marker, st = statStyle(theme.Accent).Render("▸"), st.Bold(true)
		}
		return marker + statStyle(theme.Player(p.Slot)).Render("●") + " " +
			st.Render(statPad(heroName(p), nameWidth)) + "  " + statStyle(theme.Muted).Render(statClean(p.Name))
	}

	var lines []string
	if o.Height >= len(ps)+2 { // room for team headings
		for _, t := range []game.Team{game.Radiant, game.Dire} {
			lines = append(lines, statStyle(theme.Team(t)).Render(teamName(t)))
			for _, p := range ps {
				if p.Team == t {
					lines = append(lines, row(p))
				}
			}
		}
	} else {
		from, to := rowWindow(ps, o.Selected, o.Height)
		for _, p := range ps[from:to] {
			lines = append(lines, row(p))
		}
	}
	return statBlock(lines, o.Width, o.Height)
}

// cellText is a player's value for a column in at most w cells where possible.
func cellText(p game.Player, c Column, w int) string {
	switch c {
	case NetWorth:
		return thousands(p.NetWorth)
	case KDA:
		s := kdaText(p)
		if len(s) > w { // team totals can be long
			s = fmt.Sprintf("%d/%d", p.Kills, p.Deaths)
		}
		return s
	case Gold:
		return strconv.Itoa(p.Gold)
	case LastHits:
		s := fmt.Sprintf("%d/%d", p.LastHits, p.Denies)
		if len(s) > w { // team totals again
			s = strconv.Itoa(p.LastHits)
		}
		return s
	case GPM:
		return rateText(p)
	case Level:
		return strconv.Itoa(p.Level)
	case Items:
		return itemList(p.Items, w)
	}
	return ""
}

// rateText is GPM/XPM. Live feeds do not have them, which is not zero.
func rateText(p game.Player) string {
	if p.GPM == 0 && p.XPM == 0 {
		return "–"
	}
	return fmt.Sprintf("%d/%d", p.GPM, p.XPM)
}

func kdaText(p game.Player) string { return fmt.Sprintf("%d/%d/%d", p.Kills, p.Deaths, p.Assists) }

// thousands writes 8240 as 8.2k and 123400 as 123k.
func thousands(n int) string {
	switch {
	case n < 1000 && n > -1000:
		return strconv.Itoa(n)
	case n < 100000 && n > -100000:
		return fmt.Sprintf("%.1fk", float64(n/100)/10)
	}
	return fmt.Sprintf("%dk", n/1000)
}

// hasStats is false before the game starts and for sources without stats.
func hasStats(p game.Player) bool { return p.Level > 0 || p.MaxHP > 0 || p.NetWorth > 0 }

func isDead(p game.Player) bool { return p.HeroID != 0 && !p.Alive && hasStats(p) }

func respawnText(p game.Player) string {
	if p.Respawn <= 0 {
		return "dead"
	}
	return fmt.Sprintf("%ds", p.Respawn)
}

func heroName(p game.Player) string {
	if p.HeroID == 0 {
		return "not picked"
	}
	return heroes.ByID(p.HeroID).Name
}

func teamName(t game.Team) string {
	if t == game.Dire {
		return "Dire"
	}
	return "Radiant"
}

// shortItems are the names players use, for lists where full names are too long.
var shortItems = map[string]string{
	"abyssal_blade": "Abyssal", "aghanims_shard": "Shard", "ancient_janggo": "Drum",
	"arcane_boots": "Arcanes", "assault": "AC", "basher": "Basher", "bfury": "BFury",
	"black_king_bar": "BKB", "blade_mail": "Blademail", "bloodstone": "Bloodstone",
	"boots_of_bearing": "Bearing", "bottle": "Bottle", "butterfly": "Butterfly",
	"crimson_guard": "Crimson", "cyclone": "Euls", "desolator": "Deso", "diffusal_blade": "Diffusal",
	"disperser": "Disperser", "dragon_lance": "Lance", "echo_sabre": "Echo", "ethereal_blade": "Eblade",
	"force_staff": "Force", "glimmer_cape": "Glimmer", "greater_crit": "Daedalus", "guardian_greaves": "Greaves",
	"harpoon": "Harpoon", "heart": "Heart", "hurricane_pike": "Pike", "invis_sword": "SB",
	"kaya_and_sange": "KS", "lotus_orb": "Lotus", "magic_stick": "Stick", "magic_wand": "Wand",
	"manta": "Manta", "mjollnir": "Mjollnir", "monkey_king_bar": "MKB", "octarine_core": "Octarine",
	"orchid": "Orchid", "overwhelming_blink": "Blink", "swift_blink": "Blink", "arcane_blink": "Blink",
	"blink": "Blink", "phase_boots": "Phase", "pipe": "Pipe", "power_treads": "Treads",
	"radiance": "Radiance", "rapier": "Rapier", "refresher": "Refresher", "sange_and_yasha": "SnY",
	"satanic": "Satanic", "sheepstick": "Hex", "shivas_guard": "Shivas", "silver_edge": "Silver",
	"skadi": "Skadi", "solar_crest": "Solar", "sphere": "Linkens", "spirit_vessel": "Vessel",
	"tranquil_boots": "Tranquils", "travel_boots": "BoTs", "travel_boots_2": "BoTs2",
	"ultimate_scepter": "Aghs", "urn_of_shadows": "Urn", "veil_of_discord": "Veil",
	"wind_waker": "Waker", "witch_blade": "Witch", "yasha_and_kaya": "YnK",
}

func shortItem(key string) string {
	key = strings.TrimPrefix(key, "item_")
	if s, ok := shortItems[key]; ok {
		return s
	}
	name := statClean(heroes.ItemName(key))
	if lipgloss.Width(name) > 10 {
		name, _, _ = strings.Cut(name, " ")
	}
	return ansi.Truncate(name, 10, "…")
}

// itemList joins short item names, ending in "+2" for those that do not fit.
func itemList(keys []string, w int) string {
	var names []string
	for _, k := range keys {
		// Everyone carries a town portal, so it is only noise here.
		if k != "" && strings.TrimPrefix(k, "item_") != "tpscroll" {
			names = append(names, shortItem(k))
		}
	}
	if len(names) == 0 {
		return "-"
	}
	for n := len(names); n > 0; n-- {
		s := strings.Join(names[:n], " ")
		if n < len(names) {
			s += fmt.Sprintf(" +%d", len(names)-n)
		}
		if lipgloss.Width(s) <= w {
			return s
		}
	}
	return ansi.Truncate(fmt.Sprintf("%d items", len(names)), w, "")
}

// thinBar draws v out of most as a line up to w cells, in half-cell steps.
func thinBar(v, most, w int) string {
	if v <= 0 || most <= 0 || w <= 0 {
		return ""
	}
	half := max(1, min(2*w, (2*w*v+most/2)/most))
	return strings.Repeat("━", half/2) + strings.Repeat("╸", half%2)
}

func statStyle(c lipgloss.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

// statMute darkens a theme colour so bars stay in the background.
func statMute(c lipgloss.Color) lipgloss.Color {
	a, err := colorful.Hex(string(c))
	if err != nil {
		return c
	}
	b, _ := colorful.Hex(string(theme.Border))
	return lipgloss.Color(a.BlendRgb(b, .45).Hex())
}

// statClean makes text from the internet safe to print: no escape
// sequences, control characters or invisible direction marks.
func statClean(s string) string {
	s = ansi.Strip(strings.ToValidUTF8(s, ""))
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.C, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, s))
}

// statPad makes s exactly w cells wide.
func statPad(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) > w {
		s = ansi.Truncate(s, w, "…")
	}
	return s + strings.Repeat(" ", max(0, w-lipgloss.Width(s)))
}

func statPadLeft(s string, w int) string {
	if n := lipgloss.Width(s); n < w {
		return strings.Repeat(" ", w-n) + s
	}
	return statPad(s, w)
}

// statBlock makes lines exactly w by h cells.
func statBlock(lines []string, w, h int) string {
	out := make([]string, h)
	for i := range out {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		out[i] = statPad(line, w)
	}
	return strings.Join(out, "\n")
}
