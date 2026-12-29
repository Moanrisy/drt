package mapview

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"image"
	"image/draw"
	"image/png"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// The sheets are built by gen/main.go: one tile per hero, sheetColumns to a
// row, in the order of index.json.
var (
	//go:embed assets/icons.png
	iconsPNG []byte
	//go:embed assets/portraits.png
	portraitsPNG []byte
	//go:embed assets/index.json
	indexJSON []byte
)

const (
	sheetColumns = 16
	iconSize     = 32
	portraitW    = 72
	portraitH    = 48

	// faceY is where the eyes sit in most of the art, from the top.
	faceY = 0.45

	cacheEntries  = 1024
	cacheMaxCells = 4096 // larger drawings are not worth keeping
)

type faceTile struct {
	icon  image.Rectangle // trimmed to its visible part
	art   image.Rectangle
	faceX float64 // 0-1 across art
}

type faceSheets struct {
	icons, art *image.NRGBA
	tiles      map[int]faceTile
}

// loadFaces decodes the sheets on first use. Bad data leaves tiles empty, so
// every hero is treated as having no face.
var loadFaces = sync.OnceValue(func() faceSheets {
	return decodeFaces(iconsPNG, portraitsPNG, indexJSON)
})

func decodeFaces(icons, art, index []byte) faceSheets {
	var entries []struct {
		ID    int     `json:"id"`
		FaceX float64 `json:"x"`
	}
	if json.Unmarshal(index, &entries) != nil {
		return faceSheets{}
	}
	s := faceSheets{icons: decodeSheet(icons), art: decodeSheet(art), tiles: map[int]faceTile{}}
	if s.icons == nil || s.art == nil {
		return faceSheets{}
	}
	for i, e := range entries {
		col, row := i%sheetColumns, i/sheetColumns
		t := faceTile{
			icon:  image.Rect(0, 0, iconSize, iconSize).Add(image.Pt(col*iconSize, row*iconSize)),
			art:   image.Rect(0, 0, portraitW, portraitH).Add(image.Pt(col*portraitW, row*portraitH)),
			faceX: e.FaceX,
		}
		if !t.icon.In(s.icons.Rect) || !t.art.In(s.art.Rect) {
			continue
		}
		if t.icon = visible(s.icons, t.icon); !t.icon.Empty() {
			s.tiles[e.ID] = t
		}
	}
	return s
}

func decodeSheet(data []byte) *image.NRGBA {
	im, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	out := image.NewNRGBA(image.Rect(0, 0, im.Bounds().Dx(), im.Bounds().Dy()))
	draw.Draw(out, out.Rect, im, im.Bounds().Min, draw.Src)
	return out
}

// visible shrinks r to the pixels that can be seen, so that no cell of a tiny
// icon is wasted on an empty margin.
func visible(im *image.NRGBA, r image.Rectangle) image.Rectangle {
	var out image.Rectangle
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if im.NRGBAAt(x, y).A > 96 {
				out = out.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return out
}

// pixel is a colour in sRGB 0-1 with straight alpha.
type pixel struct{ r, g, b, a float64 }

// toLinear converts sRGB bytes to linear light.
var toLinear = func() (t [256]float64) {
	for i := range t {
		v := float64(i) / 255
		if v <= 0.04045 {
			t[i] = v / 12.92
		} else {
			t[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	return t
}()

func fromLinear(v float64) float64 {
	if v <= 0.0031308 {
		return v * 12.92
	}
	return 1.055*math.Pow(v, 1/2.4) - 0.055
}

func clamp01(v float64) float64 { return math.Max(0, math.Min(1, v)) }

func luma(p pixel) float64 { return 0.299*p.r + 0.587*p.g + 0.114*p.b }

// shrink averages the given part of im (in pixels, fractions allowed) down to
// w x h. Averaging in linear light keeps small bright details such as eyes.
func shrink(im *image.NRGBA, x0, y0, x1, y1 float64, w, h int) []pixel {
	out := make([]pixel, w*h)
	dx, dy := (x1-x0)/float64(w), (y1-y0)/float64(h)
	for py := range h {
		top, bottom := y0+float64(py)*dy, y0+float64(py+1)*dy
		for px := range w {
			left, right := x0+float64(px)*dx, x0+float64(px+1)*dx
			var r, g, b, a float64
			for y := int(top); float64(y) < bottom && y < im.Rect.Max.Y; y++ {
				wy := math.Min(bottom, float64(y+1)) - math.Max(top, float64(y))
				for x := int(left); float64(x) < right && x < im.Rect.Max.X; x++ {
					c := im.NRGBAAt(x, y)
					k := wy * (math.Min(right, float64(x+1)) - math.Max(left, float64(x))) * float64(c.A) / 255
					r += k * toLinear[c.R]
					g += k * toLinear[c.G]
					b += k * toLinear[c.B]
					a += k
				}
			}
			if a > 0 {
				out[py*w+px] = pixel{fromLinear(r / a), fromLinear(g / a), fromLinear(b / a), clamp01(a / (dx * dy))}
			}
		}
	}
	return out
}

// look is how strongly a face is exaggerated to survive being shrunk.
type look struct {
	contrast   float64 // around the face's own mean brightness
	saturation float64
	minMean    float64 // darker faces are lifted to this mean brightness
	edge       float64 // how much half-covered outline pixels are darkened
}

var (
	miniLook     = look{contrast: 1.55, saturation: 1.4, minMean: 0.38, edge: 0.3}
	portraitLook = look{contrast: 1.12, saturation: 1.12, minMean: 0.28}
)

func (l look) apply(ps []pixel) {
	var sum, weight float64
	for _, p := range ps {
		sum += luma(p) * p.a
		weight += p.a
	}
	if weight == 0 {
		return
	}
	mean := sum / weight
	gain := 1.0
	if mean > 0 && mean < l.minMean {
		gain = math.Min(2, l.minMean/mean)
	}
	for i, p := range ps {
		y := luma(p)
		target := (y-mean)*gain*l.contrast + mean*gain
		// Outline pixels are part background; darkening them keeps the
		// silhouette apart from a map of similar colour.
		target *= 1 - l.edge*(1-p.a)
		fix := func(c float64) float64 { return clamp01(target + (c-y)*gain*l.saturation) }
		ps[i] = pixel{fix(p.r), fix(p.g), fix(p.b), p.a}
	}
}

type faceKey struct {
	mini     bool
	id, w, h int
	bg       lipgloss.Color
	profile  termenv.Profile
}

// faceCache is emptied when full: the same few faces are drawn every frame,
// so it refills at once and needs no eviction order.
var faceCache = struct {
	sync.Mutex
	rows map[faceKey][]string
}{rows: map[faceKey][]string{}}

func cached(k faceKey, draw func() []string) []string {
	if k.h > cacheMaxCells || k.w > cacheMaxCells/k.h {
		return draw()
	}
	faceCache.Lock()
	rows, ok := faceCache.rows[k]
	faceCache.Unlock()
	if ok {
		return rows
	}
	rows = draw()
	faceCache.Lock()
	defer faceCache.Unlock()
	if len(faceCache.rows) >= cacheEntries {
		clear(faceCache.rows)
	}
	faceCache.rows[k] = rows
	return rows
}

// Mini returns a hero face as h rows of w cells for placing on the map, or
// nil when there is no face for heroID or no colour to draw it with. bg shows
// through transparent parts; an empty bg leaves the terminal's own.
func Mini(heroID, w, h int, bg lipgloss.Color) []string {
	profile := lipgloss.ColorProfile()
	if w <= 0 || h <= 0 || profile == termenv.Ascii {
		return nil
	}
	s := loadFaces()
	t, ok := s.tiles[heroID]
	if !ok {
		return nil
	}
	rows := cached(faceKey{true, heroID, w, h, bg, profile}, func() []string {
		return halfBlocks(miniPixels(s.icons, t.icon, w, h*2), w, h, bg)
	})
	return append([]string(nil), rows...) // callers may change their copy
}

// miniPixels fits the icon into w x h pixels, centred. A little stretching is
// allowed, since at this size filling every pixel matters more than shape.
func miniPixels(im *image.NRGBA, r image.Rectangle, w, h int) []pixel {
	const stretch = 1.3
	aspect := float64(r.Dx()) / float64(r.Dy())
	fw := min(w, max(1, int(math.Round(float64(h)*aspect*stretch))))
	fh := min(h, max(1, int(math.Round(float64(w)/aspect*stretch))))
	face := shrink(im, float64(r.Min.X), float64(r.Min.Y), float64(r.Max.X), float64(r.Max.Y), fw, fh)
	miniLook.apply(face)
	out := make([]pixel, w*h)
	for y := range fh {
		copy(out[(y+(h-fh)/2)*w+(w-fw)/2:], face[y*fw:(y+1)*fw])
	}
	return out
}

// Portrait draws a hero's face w cells wide and h high in half blocks. A
// neutral block of the same size stands in for a face that cannot be drawn.
func Portrait(heroID, w, h int) string {
	if w <= 0 || h <= 0 {
		return ""
	}
	s := loadFaces()
	t, ok := s.tiles[heroID]
	profile := lipgloss.ColorProfile()
	if !ok || w < 2 || profile == termenv.Ascii {
		return placeholder(w, h)
	}
	rows := cached(faceKey{false, heroID, w, h, "", profile}, func() []string {
		x0, y0, x1, y1 := cropAround(t, w, h*2)
		ps := shrink(s.art, x0, y0, x1, y1, w, h*2)
		portraitLook.apply(ps)
		return halfBlocks(ps, w, h, "")
	})
	return strings.Join(rows, "\n")
}

// cropAround returns the largest part of the art shaped like w x h with the
// face as close to its middle as the art allows.
func cropAround(t faceTile, w, h int) (x0, y0, x1, y1 float64) {
	aw, ah := float64(t.art.Dx()), float64(t.art.Dy())
	scale := math.Min(aw/float64(w), ah/float64(h))
	cw, ch := float64(w)*scale, float64(h)*scale
	x0 = float64(t.art.Min.X) + math.Max(0, math.Min(aw-cw, t.faceX*aw-cw/2))
	y0 = float64(t.art.Min.Y) + math.Max(0, math.Min(ah-ch, faceY*ah-ch/2))
	return x0, y0, x0 + cw, y0 + ch
}

func placeholder(w, h int) string {
	style := lipgloss.NewStyle().Background(lipgloss.Color("#2A2E35")).Foreground(lipgloss.Color("#6B7280"))
	rows := make([]string, h)
	blank := style.Render(strings.Repeat(" ", w))
	for i := range rows {
		rows[i] = blank
	}
	left := (w - 1) / 2
	rows[(h-1)/2] = style.Render(strings.Repeat(" ", left) + "?" + strings.Repeat(" ", w-1-left))
	return strings.Join(rows, "\n")
}

// halfBlocks turns w x 2h pixels into h rows of w cells, blended onto bg.
func halfBlocks(ps []pixel, w, h int, bg lipgloss.Color) []string {
	base, solid := parseColor(bg)
	if !solid {
		bg = ""
		base = pixel{0.08, 0.08, 0.1, 1} // most terminals are dark
	}
	at := func(x, y int) lipgloss.Color {
		p := ps[y*w+x]
		if p.a < 0.12 {
			return bg // exactly the map colour, or none
		}
		mix := func(c, b float64) uint8 { return uint8(math.Round(255 * (b + (c-b)*p.a))) }
		return hexColor(mix(p.r, base.r), mix(p.g, base.g), mix(p.b, base.b))
	}
	rows := make([]string, h)
	for row := range rows {
		var line strings.Builder
		for x := 0; x < w; {
			top, bottom := at(x, 2*row), at(x, 2*row+1)
			n := 1
			for x+n < w && at(x+n, 2*row) == top && at(x+n, 2*row+1) == bottom {
				n++
			}
			line.WriteString(blocks(top, bottom, n))
			x += n
		}
		rows[row] = line.String()
	}
	return rows
}

// blocks draws n equal cells. An empty colour means see-through.
func blocks(top, bottom lipgloss.Color, n int) string {
	style := lipgloss.NewStyle()
	switch {
	case top == "" && bottom == "":
		return strings.Repeat(" ", n)
	case top == "":
		return style.Foreground(bottom).Render(strings.Repeat("▄", n))
	case bottom == "":
		return style.Foreground(top).Render(strings.Repeat("▀", n))
	default:
		return style.Foreground(top).Background(bottom).Render(strings.Repeat("▀", n))
	}
}

// parseColor understands what lipgloss does: "#RRGGBB", "#RGB" and ANSI codes.
// Codes are checked here because termenv panics on those out of range.
func parseColor(c lipgloss.Color) (pixel, bool) {
	var tc termenv.Color
	if strings.HasPrefix(string(c), "#") {
		if tc = termenv.TrueColor.Color(string(c)); tc == nil {
			return pixel{}, false
		}
	} else {
		n, err := strconv.Atoi(string(c))
		if err != nil || n < 0 || n > 255 {
			return pixel{}, false
		}
		tc = termenv.ANSI256Color(n)
	}
	rgb := termenv.ConvertToRGB(tc)
	return pixel{rgb.R, rgb.G, rgb.B, 1}, true
}

func hexColor(r, g, b uint8) lipgloss.Color {
	const digits = "0123456789ABCDEF"
	return lipgloss.Color([]byte{'#',
		digits[r>>4], digits[r&15], digits[g>>4], digits[g&15], digits[b>>4], digits[b&15]})
}
