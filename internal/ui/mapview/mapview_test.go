package mapview

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/ronaudinho/drt/internal/game"
	"github.com/ronaudinho/drt/internal/heroes"
	"github.com/ronaudinho/drt/internal/theme"
)

func init() { lipgloss.SetColorProfile(termenv.TrueColor) }

var demoHeroes = []int{1, 5, 14, 8, 86, 11, 26, 2, 44, 74}

// team returns ten living heroes at the given spot, spread by gap.
func team(x, y, gap float64) game.Snapshot {
	var s game.Snapshot
	for i, id := range demoHeroes {
		s.Players = append(s.Players, game.Player{Slot: i, Team: game.Team(i / 5), HeroID: id,
			X: x + gap*float64(i%4), Y: y + gap*float64(i/4), HasPos: true, Alive: true})
	}
	return s
}

func plain(s game.Snapshot, o Options) string { return ansi.Strip(Render(s, o)) }

func checkSize(t *testing.T, out string, w, h int) {
	t.Helper()
	if w <= 0 || h <= 0 {
		if out != "" {
			t.Fatalf("%dx%d: want empty output", w, h)
		}
		return
	}
	lines := strings.Split(out, "\n")
	if len(lines) != h {
		t.Fatalf("%dx%d: %d lines", w, h, len(lines))
	}
	for _, l := range lines {
		if got := ansi.StringWidth(l); got != w {
			t.Fatalf("%dx%d: line is %d wide: %q", w, h, got, ansi.Strip(l))
		}
	}
}

func TestExactSize(t *testing.T) {
	demo, _ := game.Demo().At(605)
	odd := game.Snapshot{
		Players: []game.Player{
			{Slot: 99, Team: 7, HasPos: true, Alive: true, X: math.NaN(), Y: math.Inf(1)},
			{Slot: -3, HeroID: 99999, HasPos: true, X: -5, Y: 7},
		},
		Buildings: []game.Building{{X: math.Inf(-1), Y: math.NaN(), Team: 9}},
	}
	sizes := [][2]int{{-1, 5}, {5, -1}, {0, 0}, {49, 22}, {50, 22}, {90, 36}, {100, 45}, {120, 50}, {200, 60}}
	for w := 0; w < 30; w++ {
		for h := 0; h < 8; h++ {
			sizes = append(sizes, [2]int{w, h})
		}
	}
	for _, s := range []game.Snapshot{{}, demo, odd, team(1, 0, 0), team(0, 1, 0)} {
		for _, wh := range sizes {
			for _, faces := range []bool{false, true} {
				for _, sel := range []int{-1, 3, 99} {
					checkSize(t, Render(s, Options{Width: wh[0], Height: wh[1], Faces: faces, Selected: sel}), wh[0], wh[1])
				}
			}
		}
	}
}

func TestEveryHeroIdentifiableInACrowd(t *testing.T) {
	for _, at := range [][2]float64{{.5, .5}, {0, 0}, {1, 1}, {0, 1}, {1, 0}, {.99, .5}} {
		for _, gap := range []float64{0, .01, .03} {
			for _, dead := range []bool{false, true} {
				s := team(at[0], at[1], gap)
				if dead {
					s.Players[2].Alive, s.Players[7].Alive = false, false
				}
				out := plain(s, Options{Width: 40, Height: 18, Selected: 4})
				for _, id := range demoHeroes {
					if a := heroes.ByID(id).Abbr; !strings.Contains(out, a) {
						t.Fatalf("%v gap %v: %s missing\n%s", at, gap, a, out)
					}
				}
			}
		}
	}
}

func TestFacesKeepInitials(t *testing.T) {
	s := team(.5, .5, 0)
	s.Players[3].Alive = false
	s.Players[6].HeroID = 0 // no portrait
	for _, size := range [][2]int{{50, 22}, {100, 45}} {
		o := Options{Width: size[0], Height: size[1], Faces: true, Selected: 1}
		out := plain(s, o)
		for i, id := range demoHeroes {
			want := "●" + heroes.ByID(id).Abbr
			if i == 3 {
				want = "×" + heroes.ByID(id).Abbr
			} else if i == 6 {
				want = "●" + heroes.ByID(0).Abbr
			}
			if !strings.Contains(out, want) {
				t.Errorf("%v: %s missing\n%s", size, want, out)
			}
		}
		dots := o
		dots.Faces = false
		if Render(s, o) == Render(s, dots) {
			t.Errorf("%v: no faces drawn", size)
		}
	}
	small := Options{Width: 49, Height: 22, Faces: true, Selected: 1}
	dots := small
	dots.Faces = false
	if Render(s, small) != Render(s, dots) {
		t.Error("a small map should fall back to dots")
	}
}

func TestOrientation(t *testing.T) {
	s := team(0, 0, 0)
	s.Players = s.Players[:1]
	s.Players[0].X, s.Players[0].Y = .25, .99 // north is the first line
	first := []rune(strings.Split(plain(s, Options{Width: 40, Height: 18, Selected: -1}), "\n")[0])
	if first[10] != '●' {
		t.Fatalf("hero not at column 10 of the top line: %q", string(first))
	}
}

func TestSelectedAndDead(t *testing.T) {
	s := team(.2, .5, .15)
	s.Players[1].Alive = false
	a := func(i int) string { return heroes.ByID(demoHeroes[i]).Abbr }
	out := plain(s, Options{Width: 80, Height: 30, Selected: 0})
	if !strings.Contains(out, "[●"+a(0)+"]") {
		t.Errorf("selected hero not bracketed\n%s", out)
	}
	if !strings.Contains(out, "×"+a(1)) {
		t.Errorf("dead hero not marked\n%s", out)
	}
	if out = plain(s, Options{Width: 80, Height: 30, Selected: -1}); strings.Contains(out, "[") {
		t.Error("nobody is selected")
	}
}

func TestBuildings(t *testing.T) {
	s := team(.5, .5, 0)
	s.Buildings = []game.Building{{Kind: game.Tower, X: .1, Y: .1, Alive: true}, {Kind: game.Ancient, X: .9, Y: .9}}
	out := plain(s, Options{Width: 60, Height: 24, Selected: -1})
	if !strings.Contains(out, "▲") || !strings.Contains(out, "◇") {
		t.Errorf("want a standing tower and a fallen ancient\n%s", out)
	}
}

func TestNoPositions(t *testing.T) {
	s := team(.5, .5, 0)
	for i := range s.Players {
		s.Players[i].HasPos = false
	}
	if out := plain(s, Options{Width: 40, Height: 18, Selected: 0}); !strings.Contains(out, "positions unavailable") {
		t.Errorf("no note\n%s", out)
	}
}

func TestPlainTerminal(t *testing.T) {
	lipgloss.SetColorProfile(termenv.Ascii)
	defer lipgloss.SetColorProfile(termenv.TrueColor)
	out := Render(team(.3, .3, .1), Options{Width: 60, Height: 24, Selected: 1})
	checkSize(t, out, 60, 24)
	if strings.Contains(out, "\x1b") || strings.Contains(out, "▀") || !strings.Contains(out, "~") {
		t.Errorf("want uncoloured text with a drawn river\n%s", out)
	}
}

// Labels must glide: never hop away and straight back while heroes move.
func TestNoJitter(t *testing.T) {
	tl := game.Demo()
	for i, size := range [][2]int{{40, 18}, {100, 45}, {100, 45}} {
		var prev, prev2 [10]int
		hops, frames := 0, 0
		for tm := 60.0; tm < 360; tm += .1 {
			s, _ := tl.At(tm)
			out := plain(s, Options{Width: size[0], Height: size[1], Faces: i == 2, Selected: -1})
			for i, id := range demoHeroes {
				before, _, _ := strings.Cut(out, heroes.ByID(id).Abbr)
				at := utf8.RuneCountInString(before)
				if frames > 1 && at == prev2[i] && at != prev[i] {
					hops++
				}
				prev2[i], prev[i] = prev[i], at
			}
			frames++
		}
		if hops > 0 {
			t.Errorf("%v: %d one-frame hops in %d frames", size, hops, frames)
		}
	}
}

func TestConcurrent(t *testing.T) {
	s := team(.4, .4, .02)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for w := 20; w < 60; w++ {
				Render(s, Options{Width: w, Height: 20, Faces: i%2 == 0, Selected: i})
			}
		}()
	}
	wg.Wait()
}

func BenchmarkRender(b *testing.B) {
	s, _ := game.Demo().At(700)
	for _, faces := range []bool{false, true} {
		b.Run(fmt.Sprintf("faces=%v", faces), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				b.SetBytes(int64(len(Render(s, Options{Width: 120, Height: 50, Faces: faces, Selected: 2}))))
			}
		})
	}
}

func TestDeadLabelStandsOut(t *testing.T) {
	living, dead := team(.5, .5, 0).Players[0], team(.5, .5, 0).Players[0]
	dead.Alive = false
	a, _ := label(living, false)
	d, _ := label(dead, false)
	if d[0].r != '×' || d[0].fg == theme.Player(0) {
		t.Errorf("dot %+v", d[0])
	}
	for i := range d {
		if d[i].bg == a[i].bg || (i > 0 && d[i].fg == a[i].fg) {
			t.Errorf("cell %d looks alive: %+v", i, d[i])
		}
	}
}
