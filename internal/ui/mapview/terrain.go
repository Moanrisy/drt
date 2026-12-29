package mapview

import (
	"math"
	"sync"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// Terrain is hand-made. Coordinates are map coordinates (0-1, Y up) taken
// from tower, camp, pit and rune positions in a real replay.

type ground uint8

const (
	radiantLand ground = iota
	direLand
	radiantTrees
	direTrees
	radiantBase
	direBase
	lane
	river
	pit
)

// Neighbouring colours are close on purpose: the map is a backdrop.
var groundColor = [...]lipgloss.Color{
	radiantLand:  "#1E241D",
	direLand:     "#25201F",
	radiantTrees: "#171C17",
	direTrees:    "#1C1817",
	radiantBase:  "#2A3325",
	direBase:     "#382926",
	lane:         "#33332F",
	river:        "#1D2F3B",
	pit:          "#332C3F",
}

// groundRune replaces colour on terminals that have none.
var groundRune = [...]rune{lane: '.', river: '~', pit: '%'}

type point struct{ x, y float64 }

var (
	riverLine = []point{{0, .75}, {.08, .74}, {.20, .73}, {.29, .655}, {.41, .56}, {.49, .487}, {.566, .432}, {.70, .33}, {.80, .265}, {.92, .255}, {1, .25}}

	lanes = [][]point{
		{{.171, .203}, {.134, .311}, {.139, .452}, {.148, .603}, {.152, .76}, {.207, .832}, {.36, .845}, {.493, .834}, {.697, .821}, {.807, .778}},
		{{.171, .203}, {.242, .27}, {.333, .348}, {.431, .432}, {.546, .547}, {.65, .626}, {.737, .709}, {.807, .778}},
		{{.171, .203}, {.28, .16}, {.48, .15}, {.77, .146}, {.838, .20}, {.85, .376}, {.856, .521}, {.852, .668}, {.807, .778}},
	}

	pits = []point{{.323, .633}, {.657, .348}}

	// Woods surround the neutral camps.
	camps = []point{
		{.453, .774}, {.688, .422}, {.94, .493}, {.232, .69}, {.758, .32}, {.419, .29}, {.51, .211},
		{.221, .495}, {.742, .503}, {.39, .233}, {.568, .732}, {.277, .555}, {.46, .072}, {.519, .928},
		{.559, .66}, {.968, .57}, {.038, .469}, {.265, .952}, {.356, .714}, {.751, .037}, {.607, .26},
		{.054, .398}, {.612, .939}, {.366, .033}, {.721, .221}, {.283, .768}, {.873, .076}, {.144, .934},
	}
)

// groundAt classifies a point. px is the size of one sample, so that lanes
// never fall between samples on small maps.
func groundAt(x, y, px float64) ground {
	p := point{x, y}
	dire := y > heightAt(riverLine, x)
	side := func(r, d ground) ground {
		if dire {
			return d
		}
		return r
	}
	for _, c := range pits {
		if math.Hypot(x-c.x, y-c.y) < math.Max(.026, px*.9) {
			return pit
		}
	}
	if distTo(riverLine, p) < math.Max(.024, px*.8) {
		return river
	}
	for _, l := range lanes {
		if distTo(l, p) < math.Max(.011, px*.6) {
			return lane
		}
	}
	if math.Hypot(x-.145, y-.175) < .155 || math.Hypot(x-.84, y-.805) < .155 {
		return side(radiantBase, direBase)
	}
	// The wobble keeps the woods from looking like circles.
	wobble := .012 * math.Sin(43*x+5*y) * math.Sin(37*y-7*x)
	if edge := math.Min(math.Min(x, 1-x), math.Min(y, 1-y)); edge < .022+wobble {
		return side(radiantTrees, direTrees)
	}
	for _, c := range camps {
		if math.Hypot(x-c.x, y-c.y) < .05+wobble {
			return side(radiantTrees, direTrees)
		}
	}
	return side(radiantLand, direLand)
}

// heightAt is the line's y at x; the line must run left to right.
func heightAt(line []point, x float64) float64 {
	for i := 1; i < len(line); i++ {
		a, b := line[i-1], line[i]
		if x <= b.x {
			return a.y + (b.y-a.y)*(x-a.x)/(b.x-a.x)
		}
	}
	return line[len(line)-1].y
}

func distTo(line []point, p point) float64 {
	best := math.Inf(1)
	for i := 1; i < len(line); i++ {
		a, b := line[i-1], line[i]
		dx, dy := b.x-a.x, b.y-a.y
		t := ((p.x-a.x)*dx + (p.y-a.y)*dy) / (dx*dx + dy*dy)
		t = math.Max(0, math.Min(1, t))
		best = math.Min(best, math.Hypot(p.x-a.x-t*dx, p.y-a.y-t*dy))
	}
	return best
}

type terrainKey struct {
	w, h  int
	plain bool
}

var terrainCache = struct {
	sync.Mutex
	m map[terrainKey][]cell
}{m: map[terrainKey][]cell{}}

// terrain returns the w*h background cells. They are shared: copy, don't edit.
func terrain(w, h int) []cell {
	k := terrainKey{w, h, lipgloss.ColorProfile() == termenv.Ascii}
	terrainCache.Lock()
	defer terrainCache.Unlock()
	if t, ok := terrainCache.m[k]; ok {
		return t
	}
	if len(terrainCache.m) >= 16 { // dragging a window edge visits many sizes
		clear(terrainCache.m)
	}
	t := make([]cell, w*h)
	px := math.Max(1/float64(w), 1/float64(2*h))
	at := func(col, half int) ground {
		return groundAt((float64(col)+.5)/float64(w), 1-(float64(half)+.5)/float64(2*h), px)
	}
	for i := range t {
		top, bottom := at(i%w, i/w*2), at(i%w, i/w*2+1)
		c := cell{r: ' ', fg: groundColor[top], bg: groundColor[bottom]}
		if k.plain {
			if r := groundRune[max(top, bottom)]; r != 0 {
				c.r = r
			}
		} else if top != bottom {
			c.r = '▀'
		}
		t[i] = c
	}
	terrainCache.m[k] = t
	return t
}
