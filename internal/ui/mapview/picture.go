package mapview

import (
	"fmt"
	"hash/fnv"
	"image"
	"math"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/charmbracelet/lipgloss"

	"github.com/ronaudinho/drt/internal/game"
	"github.com/ronaudinho/drt/internal/theme"
)

// The size of a cell in pixels, which images must match to line up.
var pixelsX, pixelsY = 10, 20

// SetCellSize must be called before the first drawing.
func SetCellSize(w, h int) { pixelsX, pixelsY = w, h }

// Terminals with sixel graphics show the real minimap icons.
var pictures atomic.Bool

// EnablePictures switches faces from colour blocks to real images. Call it
// only when the terminal said that it supports sixel graphics.
func EnablePictures(on bool) { pictures.Store(on) }

// Pictures reports whether faces are drawn as real images.
func Pictures() bool { return pictures.Load() }

// FacesFit reports whether a map of this size has room for faces.
func FacesFit(w, h int) bool {
	if Pictures() {
		return w >= 30 && h >= 14
	}
	return w >= 50 && h >= 22
}

type pictureKey struct {
	id, w, h, slot int
	selected       bool
}

var pictureCache sync.Map // of pictureKey to string; 128 heroes at a few sizes

// Picture returns a hero's minimap icon as h lines of w cells, on the team's
// colour with the player's colour below it. It is nil without an icon.
//
// The lines hold blank cells, and the last one also paints the image over
// them. Text written to those cells later wipes the image, so nothing has to
// be cleaned up when a hero moves on, but see Settle.
func Picture(p game.Player, w, h int, selected bool) []string {
	if !Pictures() || w <= 0 || h <= 0 || w > 40 || h > settleRows+1 {
		return nil
	}
	s := loadFaces()
	t, ok := s.tiles[p.HeroID]
	if !ok {
		return nil
	}
	tint := teamTint[side(p.Team)]
	key := pictureKey{p.HeroID, w, h, p.Slot, selected}
	img, ok := pictureCache.Load(key)
	if !ok {
		img = sixel(paint(s.icons, t.icon, w*pixelsX, h*pixelsY, tint, theme.PlayerOnMap(p.Slot), selected), w*pixelsX)
		pictureCache.Store(key, img)
	}
	blank := lipgloss.NewStyle().Background(tint).Render(strings.Repeat(" ", w))
	out := make([]string, h)
	for i := range out {
		out[i] = blank
	}
	const save, restore = "\x1b7", "\x1b8"
	up := ""
	if h > 1 {
		up = fmt.Sprintf("\x1b[%dA", h-1)
	}
	out[h-1] = save + blank + restore + save + up + img.(string) + restore + fmt.Sprintf("\x1b[%dC", w)
	return out
}

// settleRows is how many lines above its own an image can cover.
const settleRows = 3

// Settle must be applied to a finished screen that may hold pictures. Bubble
// Tea rewrites only lines that changed, and rewriting a line wipes the part
// of an image on it. So a line that paints images gets an invisible mark that
// changes with the lines above it, to have the images painted again.
func Settle(screen string) string {
	if !Pictures() || !strings.Contains(screen, "\x1bP") {
		return screen
	}
	lines := strings.Split(screen, "\n")
	for i, l := range lines {
		if !strings.Contains(l, "\x1bP") {
			continue
		}
		sum := fnv.New32a()
		for _, above := range lines[max(0, i-settleRows):i] {
			sum.Write([]byte(above))
		}
		n := sum.Sum32()
		// Cursor moves that are undone at once.
		lines[i] = fmt.Sprintf("\x1b7\x1b[%dG\x1b[%dG\x1b8", 1+n&0x3fff, 1+n>>14&0x3fff) + l
	}
	return strings.Join(lines, "\n")
}

// paint draws the icon in the middle of w x h pixels.
func paint(im *image.NRGBA, r image.Rectangle, w, h int, bg, player lipgloss.Color, selected bool) []pixel {
	back, _ := parseColor(bg)
	bar, _ := parseColor(player)
	// In proportion to the cell: 4 and 3 pixels at the usual 20 high.
	barH, frame := max(2, pixelsY/5), max(2, pixelsY*3/20)
	out := make([]pixel, w*h)
	scale := math.Min(float64(w-2)/float64(r.Dx()), float64(h-barH-2)/float64(r.Dy()))
	left := (float64(w) - float64(r.Dx())*scale) / 2
	top := (float64(h-barH) - float64(r.Dy())*scale) / 2
	for y := range h {
		for x := range w {
			c := back
			if y >= h-barH {
				c = bar
			} else {
				f := sample(im, r, (float64(x)+.5-left)/scale, (float64(y)+.5-top)/scale)
				c = pixel{f.r + back.r*(1-f.a), f.g + back.g*(1-f.a), f.b + back.b*(1-f.a), 1}
			}
			if selected && (x < frame || x >= w-frame || y < frame || y >= h-frame) {
				c = pixel{1, 1, 1, 1}
			}
			out[y*w+x] = c
		}
	}
	return out
}

// sample reads r at a point between pixels, premultiplied by alpha.
func sample(im *image.NRGBA, r image.Rectangle, x, y float64) (out pixel) {
	x, y = x-.5, y-.5
	x0, y0 := math.Floor(x), math.Floor(y)
	for j := range 2 {
		for i := range 2 {
			at := image.Pt(int(x0)+i, int(y0)+j).Add(r.Min)
			if !at.In(r) {
				continue
			}
			c := im.NRGBAAt(at.X, at.Y)
			k := (1 - math.Abs(x-x0-float64(i))) * (1 - math.Abs(y-y0-float64(j))) * float64(c.A) / 255
			out.r += k * float64(c.R) / 255
			out.g += k * float64(c.G) / 255
			out.b += k * float64(c.B) / 255
			out.a += k
		}
	}
	return out
}

// sixel encodes opaque pixels, w to a row, with at most 128 colours.
func sixel(ps []pixel, w int) string {
	h := len(ps) / w
	index := make([]int, len(ps))
	var palette [][3]int // in percent, as sixel wants
	for _, levels := range []float64{25, 20, 14, 10, 8, 6, 4} {
		seen := map[[3]int]int{}
		palette = palette[:0]
		for i, p := range ps {
			q := func(v float64) int { return int(math.Round(math.Round(clamp01(v)*levels) / levels * 100)) }
			c := [3]int{q(p.r), q(p.g), q(p.b)}
			n, ok := seen[c]
			if !ok {
				n = len(palette)
				seen[c] = n
				palette = append(palette, c)
			}
			index[i] = n
		}
		if len(palette) <= 128 {
			break
		}
	}

	var b strings.Builder
	// The 1 leaves pixels that are not set alone: the last band can reach
	// below the image.
	fmt.Fprintf(&b, "\x1bP0;1;0q\"1;1;%d;%d", w, h)
	for i, c := range palette {
		fmt.Fprintf(&b, "#%d;2;%d;%d;%d", i, c[0], c[1], c[2])
	}
	for top := 0; top < h; top += 6 {
		bands := map[int][]byte{}
		var order []int
		for y := top; y < min(top+6, h); y++ {
			for x := range w {
				n := index[y*w+x]
				if bands[n] == nil {
					bands[n] = make([]byte, w)
					order = append(order, n)
				}
				bands[n][x] |= 1 << (y - top)
			}
		}
		for i, n := range order {
			if i > 0 {
				b.WriteByte('$') // back to the start of the band
			}
			fmt.Fprintf(&b, "#%d", n)
			row := bands[n]
			for x := 0; x < w; {
				run := 1
				for x+run < w && row[x+run] == row[x] {
					run++
				}
				ch := '?' + row[x]
				if x+run == w && row[x] == 0 {
					break
				}
				if run > 3 {
					fmt.Fprintf(&b, "!%d%c", run, ch)
				} else {
					for range run {
						b.WriteByte(ch)
					}
				}
				x += run
			}
		}
		b.WriteByte('-')
	}
	b.WriteString("\x1b\\")
	return b.String()
}
