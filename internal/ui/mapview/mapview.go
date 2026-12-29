// Package mapview draws the minimap.
package mapview

import (
	"math"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/ronaudinho/drt/internal/game"
	"github.com/ronaudinho/drt/internal/heroes"
	"github.com/ronaudinho/drt/internal/theme"
)

type Options struct {
	Width, Height int  // exact size in cells, without a border
	Faces         bool // hero portraits instead of dots with initials
	Selected      int  // slot to highlight, -1 for none
}

const (
	deadText   = lipgloss.Color("#8A909A")
	labelBG    = lipgloss.Color("#0E1012") // behind the dead and the note
	selectedBG = lipgloss.Color("#E4E7EC")
	selectedFG = lipgloss.Color("#0E1012")
)

// Indexed by team. Tints sit behind living heroes so sides are clear even
// though every player has their own colour.
var (
	teamTint  = [2]lipgloss.Color{"#2F4A24", "#64291F"}
	standing  = [2]lipgloss.Color{"#8DB862", "#D0604D"}
	destroyed = [2]lipgloss.Color{"#414A3A", "#553F3B"}
)

// Render draws s in exactly Height lines of Width cells.
func Render(s game.Snapshot, o Options) string {
	if o.Width <= 0 || o.Height <= 0 {
		return ""
	}
	c := newCanvas(o.Width, o.Height)
	c.buildings(s.Buildings)
	if !c.heroes(s.Players, o) {
		c.note("positions unavailable")
	}
	return c.String()
}

type cell struct {
	r      rune
	fg, bg lipgloss.Color
	bold   bool
	// raw is ready-made output (a row of a face) covering span cells.
	raw  string
	span int
}

type canvas struct {
	w, h  int
	cells []cell
	taken []bool // cells holding a hero
}

func newCanvas(w, h int) *canvas {
	return &canvas{w: w, h: h, cells: append([]cell(nil), terrain(w, h)...), taken: make([]bool, w*h)}
}

// locate converts map coordinates to a cell, always inside the canvas.
func (c *canvas) locate(x, y float64) (col, row int) {
	f := func(v float64, n int) int {
		if !(v > 0) { // also catches NaN
			return 0
		}
		return min(int(math.Min(v, 1)*float64(n)), n-1)
	}
	return f(x, c.w), c.h - 1 - f(y, c.h)
}

// glyph draws on top of the terrain, keeping its colour behind.
func (c *canvas) glyph(col, row int, r rune, fg lipgloss.Color) {
	p := &c.cells[row*c.w+col]
	*p = cell{r: r, fg: fg, bg: p.bg}
}

func (c *canvas) buildings(bs []game.Building) {
	up, down := [...]rune{'▲', '■', '◆'}, [...]rune{'△', '□', '◇'}
	// Where buildings share a cell the standing, then the bigger, one wins.
	for _, alive := range []bool{false, true} {
		for kind := game.Tower; kind <= game.Ancient; kind++ {
			for _, b := range bs {
				if b.Kind != kind || b.Alive != alive {
					continue
				}
				col, row := c.locate(b.X, b.Y)
				if alive {
					c.glyph(col, row, up[kind], standing[side(b.Team)])
				} else {
					c.glyph(col, row, down[kind], destroyed[side(b.Team)])
				}
			}
		}
	}
}

func side(t game.Team) int {
	if t == game.Dire {
		return 1
	}
	return 0
}

// heroes draws everyone with a position, reporting false if nobody has one.
//
// The order is fixed (selected, living, dead, each by slot) and every hero
// takes the free spot nearest to where they are. Earlier heroes never give
// way to later ones, which keeps labels still while others move around.
func (c *canvas) heroes(ps []game.Player, o Options) bool {
	any := false
	for pass := 0; pass < 3; pass++ {
		for _, p := range ps {
			if !p.HasPos {
				continue
			}
			any = true
			sel := o.Selected >= 0 && p.Slot == o.Selected
			mine := 1
			if sel {
				mine = 0
			} else if !p.Alive {
				mine = 2
			}
			if mine == pass {
				c.hero(p, sel, o.Faces)
			}
		}
	}
	return any
}

func (c *canvas) hero(p game.Player, sel, faces bool) {
	col, row := c.locate(p.X, p.Y)
	if faces && p.Alive && FacesFit(c.w, c.h) && c.face(p, sel, col, row) {
		return
	}
	cells, dot := label(p, sel)
	if x, y, ok := c.place(col, row, len(cells), 1, dot); ok {
		copy(c.cells[y*c.w+x:], cells)
		return
	}
	// Tiny or full map: just the dot.
	if x, y, ok := c.place(col, row, 1, 1, 0); ok {
		c.cells[y*c.w+x] = cells[dot]
	}
}

// label builds a hero's marker and tells where its dot is. The dot always
// comes first, so in a row of touching labels each name follows its own dot.
func label(p game.Player, sel bool) (cells []cell, dotAt int) {
	t := side(p.Team)
	dot := cell{r: '●', fg: theme.PlayerOnMap(p.Slot), bg: teamTint[t]}
	if t == 1 && lipgloss.ColorProfile() == termenv.Ascii {
		dot.r = '○' // no colour to tell the sides apart
	}
	text := cell{fg: "#E4E7EC", bg: teamTint[t]}
	if !p.Alive {
		// Grey on black among the tinted labels; the cross keeps the side.
		dot = cell{r: '×', fg: standing[t], bg: labelBG, bold: true}
		text = cell{fg: deadText, bg: labelBG}
	}
	if sel {
		text = cell{fg: selectedFG, bg: selectedBG, bold: true}
	}
	with := func(r rune) cell { x := text; x.r = r; return x }
	abbr := [2]rune{'?', '?'}
	for i, r := range []rune(heroes.ByID(p.HeroID).Abbr) {
		if i < 2 {
			abbr[i] = r
		}
	}
	cells = []cell{dot, with(abbr[0]), with(abbr[1])}
	if sel {
		return append(append([]cell{with('[')}, cells...), with(']')), 1
	}
	return cells, 0
}

// face draws a portrait under the hero's usual label, reporting false if
// there is none or no room. Small faces look alike, so the label stays on.
func (c *canvas) face(p game.Player, sel bool, col, row int) bool {
	if Pictures() {
		return c.picture(p, sel, col, row)
	}
	w, h := 4, 2
	if c.w >= 60 && c.h >= 24 {
		w, h = 6, 3
	}
	art := Mini(p.HeroID, w, h, teamTint[side(p.Team)])
	if len(art) != h {
		return false
	}
	for _, line := range art {
		if ansi.StringWidth(line) != w {
			return false
		}
	}
	x, y, ok := c.place(col, row-h/2, w, h+1, w/2)
	if !ok {
		return false
	}
	name, _ := label(p, sel)
	if len(name) > w {
		name = name[1 : len(name)-1] // no room for the brackets
	}
	head := c.cells[y*c.w+x:][:w]
	for i := copy(head, name); i < w; i++ {
		head[i] = name[len(name)-1]
		head[i].r = ' '
	}
	for i, line := range art {
		c.cells[(y+1+i)*c.w+x] = cell{raw: line, span: w}
	}
	return true
}

// picture draws the real minimap icon, which needs no label.
func (c *canvas) picture(p game.Player, sel bool, col, row int) bool {
	w, h := 4, 2
	if c.w >= 90 && c.h >= 40 {
		w, h = 6, 3
	}
	art := Picture(p, w, h, sel)
	if art == nil {
		return false
	}
	x, y, ok := c.place(col, row-h/2, w, h, w/2)
	if !ok {
		return false
	}
	for i, line := range art {
		c.cells[(y+i)*c.w+x] = cell{raw: line, span: w}
	}
	return true
}

// place claims the free w*h box nearest to col,row and returns its corner.
// anchor is the box column that belongs on col.
func (c *canvas) place(col, row, w, h, anchor int) (x, y int, ok bool) {
	best := math.MaxInt
	// Cells are about twice as tall as wide, so a row counts double.
	for i := 0; i < 2*c.h+1; i++ {
		dy := zigzag(i)
		rowCost := 4 * dy * dy
		if rowCost >= best {
			break
		}
		for j := 0; j < 2*c.w+1; j++ {
			dx := zigzag(j)
			cost := rowCost + dx*dx
			if cost >= best {
				break
			}
			if c.free(col+dx-anchor, row+dy, w, h) {
				best, x, y, ok = cost, col+dx-anchor, row+dy, true
			}
		}
	}
	if ok {
		for i := y; i < y+h; i++ {
			for j := x; j < x+w; j++ {
				c.taken[i*c.w+j] = true
			}
		}
	}
	return x, y, ok
}

// zigzag yields 0, 1, -1, 2, -2, ...
func zigzag(i int) int {
	if i%2 == 1 {
		return (i + 1) / 2
	}
	return -i / 2
}

func (c *canvas) free(x, y, w, h int) bool {
	if x < 0 || y < 0 || x+w > c.w || y+h > c.h {
		return false
	}
	for i := y; i < y+h; i++ {
		for j := x; j < x+w; j++ {
			if c.taken[i*c.w+j] {
				return false
			}
		}
	}
	return true
}

func (c *canvas) note(text string) {
	text = " " + text + " "
	if len(text) > c.w {
		return
	}
	at := c.cells[c.h/2*c.w+(c.w-len(text))/2:]
	for i, r := range text {
		at[i] = cell{r: r, fg: theme.Muted, bg: labelBG}
	}
}

// String writes only the colour changes, which keeps frames small.
func (c *canvas) String() string {
	profile := lipgloss.ColorProfile()
	type key struct {
		color lipgloss.Color
		bg    bool
	}
	codes := map[key]string{}
	code := func(color lipgloss.Color, bg bool) string {
		k := key{color, bg}
		s, ok := codes[k]
		if !ok {
			if s = profile.Color(string(color)).Sequence(bg); s != "" {
				s = "\x1b[" + s + "m"
			}
			codes[k] = s
		}
		return s
	}
	reset := "\x1b[0m"
	if profile == termenv.Ascii {
		reset = ""
	}
	var b strings.Builder
	b.Grow(len(c.cells) * 8)
	for y := 0; y < c.h; y++ {
		if y > 0 {
			b.WriteByte('\n')
		}
		var fg, bg lipgloss.Color
		bold := false
		for x := 0; x < c.w; x++ {
			p := &c.cells[y*c.w+x]
			if p.raw != "" {
				b.WriteString(reset + p.raw + reset)
				fg, bg, bold = "", "", false
				x += p.span - 1
				continue
			}
			if p.bg != bg {
				bg = p.bg
				b.WriteString(code(bg, true))
			}
			if p.r != ' ' { // a space shows no foreground
				if p.fg != fg {
					fg = p.fg
					b.WriteString(code(fg, false))
				}
				if p.bold != bold {
					bold = p.bold
					if reset != "" && bold {
						b.WriteString("\x1b[1m")
					} else if reset != "" {
						b.WriteString("\x1b[22m")
					}
				}
			}
			b.WriteRune(p.r)
		}
		b.WriteString(reset)
	}
	return b.String()
}
