package panels

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/ronaudinho/drt/internal/game"
	"github.com/ronaudinho/drt/internal/heroes"
	"github.com/ronaudinho/drt/internal/theme"
)

// detailMax keeps labels and their values close together on wide screens.
const detailMax = 60

// detailLine is one line of the panel; the highest drop goes first when
// there are too few lines.
type detailLine struct {
	text string
	drop int
}

// Detail describes one hero: bars, stats, items.
func Detail(p game.Player, w, h int) string {
	if w <= 0 || h <= 0 {
		return ""
	}
	cw := min(w, detailMax)
	lines := detailLines(p, cw, h)
	for len(lines) > h {
		worst := 0
		for i, l := range lines {
			if l.drop >= lines[worst].drop {
				worst = i
			}
		}
		lines = append(lines[:worst], lines[worst+1:]...)
	}
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = l.text
	}
	return statBlock(texts, w, h)
}

func detailLines(p game.Player, w, h int) []detailLine {
	muted, text := statStyle(theme.Muted), statStyle(theme.Text)
	title := statStyle(theme.Player(p.Slot)).Render("●") + " " + text.Bold(true).Render(heroName(p))
	if p.HeroID == 0 {
		title = statStyle(theme.Player(p.Slot)).Render("●") + " " + muted.Render("not picked")
	}
	player := muted.Render(statClean(p.Name))
	if p.HeroID == 0 || !hasStats(p) {
		if h == 1 {
			return []detailLine{{title + "  " + player, 0}}
		}
		lines := []detailLine{{title, 0}, {player, 1}}
		if p.HeroID != 0 {
			lines = append(lines, detailLine{muted.Render("No stats available"), 2})
		}
		return lines
	}

	if h == 1 {
		state := ""
		switch {
		case isDead(p):
			state = muted.Render(deadText(p)) + "  "
		case p.MaxHP > 0:
			state = text.Render(fmt.Sprintf("%d/%d HP", p.HP, p.MaxHP)) + "  "
		}
		return []detailLine{{title + "  " + state + statStyle(statDim).Render(
			fmt.Sprintf("%s  %s  Lvl %d", kdaText(p), thousands(p.NetWorth), p.Level)), 0}}
	}

	lines := []detailLine{
		{justify(title, statStyle(statDim).Render("Level "+strconv.Itoa(p.Level)), w), 0},
		{player, 7},
	}
	if isDead(p) {
		lines = append(lines, detailLine{text.Render(deadText(p)), 1})
	} else if p.MaxHP > 0 {
		lines = append(lines, detailLine{meter("HP", p.HP, p.MaxHP, w, theme.Radiant), 1})
	}
	if p.MaxHP > 0 && p.MaxMP > 0 {
		lines = append(lines, detailLine{meter("MP", p.MP, p.MaxMP, w, theme.Accent), 6})
	}

	kda, worth := [2]string{"K/D/A", kdaText(p)}, [2]string{"Net worth", thousands(p.NetWorth)}
	lh, gold := [2]string{"LH/DN", fmt.Sprintf("%d/%d", p.LastHits, p.Denies)}, [2]string{"Gold", strconv.Itoa(p.Gold)}
	gpm := [2]string{"GPM/XPM", fmt.Sprintf("%d/%d", p.GPM, p.XPM)}
	if w >= 34 {
		lines = append(lines,
			detailLine{statPair(w, kda, worth), 2},
			detailLine{statPair(w, lh, gold), 3},
			detailLine{statPair(w, gpm), 5})
	} else {
		for i, s := range [][2]string{kda, worth, lh, gold, gpm} {
			lines = append(lines, detailLine{statPair(w, s), []int{2, 2, 3, 3, 5}[i]})
		}
	}

	grid := itemGrid(p, w)
	if len(lines)+len(grid) > h {
		return append(lines, detailLine{statStyle(statDim).Render(itemList(p.Items, w)), 4})
	}
	lines = append(lines, detailLine{"", 9})
	for _, g := range grid {
		lines = append(lines, detailLine{g, 4})
	}
	return lines
}

func deadText(p game.Player) string {
	if p.Respawn <= 0 {
		return "DEAD"
	}
	return fmt.Sprintf("DEAD  respawns in %ds", p.Respawn)
}

// justify puts left and right at the two ends of w cells; left gives way.
func justify(left, right string, w int) string {
	return statPad(left, w-lipgloss.Width(right)-1) + " " + right
}

// meter is a labelled bar with its numbers, or just the numbers if narrow.
func meter(label string, v, most, w int, c lipgloss.Color) string {
	v = max(0, min(v, most))
	nums := fmt.Sprintf("%d/%d", v, most)
	head := statStyle(theme.Muted).Render(label) + " "
	bw := w - len(label) - 2 - max(9, len(nums))
	if bw < 4 {
		return justify(head, statStyle(theme.Text).Render(nums), w)
	}
	bar := thinBar(v, most, bw)
	rest := strings.Repeat("─", bw-lipgloss.Width(bar))
	return head + statStyle(statMute(c)).Render(bar) + statStyle(theme.Border).Render(rest) +
		" " + statStyle(theme.Text).Render(statPadLeft(nums, max(9, len(nums))))
}

// statPair lays out label/value pairs: two to a line when w allows.
func statPair(w int, pairs ...[2]string) string {
	cw := w
	if w >= 34 {
		cw = (w - 3) / 2
	}
	var out []string
	for i, s := range pairs {
		if i == 1 {
			cw = w - 3 - cw // the odd cell, so that right edges line up
		}
		out = append(out, justify(statStyle(theme.Muted).Render(s[0]), statStyle(theme.Text).Render(s[1]), cw))
	}
	return strings.Join(out, "   ")
}

// itemGrid lists the six slots with full names, then the neutral item.
func itemGrid(p game.Player, w int) []string {
	perLine := 1
	if w >= 34 {
		perLine = 2
	}
	cw := w
	if perLine == 2 {
		cw = (w - 3) / 2
	}
	var lines []string
	for i := 0; i < 6; i += perLine {
		var cells []string
		for k := i; k < i+perLine; k++ {
			name, st := "-", statStyle(theme.Border)
			if k < len(p.Items) && p.Items[k] != "" {
				name, st = statClean(heroes.ItemName(p.Items[k])), statStyle(statDim)
			}
			cells = append(cells, st.Render(statPad(name, cw)))
		}
		lines = append(lines, strings.Join(cells, "   "))
	}
	if p.NeutralItem != "" {
		lines = append(lines, statStyle(theme.Muted).Render("Neutral  ")+
			statStyle(statDim).Render(statClean(heroes.ItemName(p.NeutralItem))))
	}
	return lines
}
