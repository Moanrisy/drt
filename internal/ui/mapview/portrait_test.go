package mapview

import (
	"strings"
	"sync"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/ronaudinho/drt/internal/heroes"
)

func useFaceProfile(t testing.TB, p termenv.Profile) {
	t.Helper()
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(p)
	t.Cleanup(func() { lipgloss.SetColorProfile(old) })
}

func checkFaceSize(t *testing.T, what string, rows []string, w, h int) {
	t.Helper()
	if len(rows) != h {
		t.Fatalf("%s: %d rows, want %d", what, len(rows), h)
	}
	for i, r := range rows {
		if got := lipgloss.Width(r); got != w {
			t.Fatalf("%s: row %d is %d cells, want %d", what, i, got, w)
		}
	}
}

func TestEveryHeroHasItsOwnFace(t *testing.T) {
	useFaceProfile(t, termenv.TrueColor)
	seenMini, seenPortrait := map[string]string{}, map[string]string{}
	n := 0
	for id := range 1000 {
		h := heroes.ByID(id)
		if h.Key == "" {
			continue
		}
		n++
		rows := Mini(id, 4, 2, "#20252B")
		if rows == nil {
			t.Errorf("no icon for %s (%d); rerun gen/main.go", h.Name, id)
			continue
		}
		checkFaceSize(t, h.Name, rows, 4, 2)
		mini, portrait := strings.Join(rows, "\n"), Portrait(id, 16, 8)
		if portrait == placeholder(16, 8) {
			t.Errorf("no portrait for %s", h.Name)
		}
		if other, dup := seenMini[mini]; dup {
			t.Errorf("%s and %s have the same icon", h.Name, other)
		}
		if other, dup := seenPortrait[portrait]; dup {
			t.Errorf("%s and %s have the same portrait", h.Name, other)
		}
		seenMini[mini], seenPortrait[portrait] = h.Name, h.Name
	}
	if n < 128 {
		t.Fatalf("only checked %d heroes", n)
	}
}

func TestFaceSizesAreExact(t *testing.T) {
	for _, p := range []termenv.Profile{termenv.TrueColor, termenv.ANSI256, termenv.ANSI, termenv.Ascii} {
		useFaceProfile(t, p)
		for _, id := range []int{1, 64, 155, 0, -1, 99999} {
			for _, w := range []int{-1, 0, 1, 2, 3, 4, 7, 16, 25} {
				for _, h := range []int{-1, 0, 1, 2, 3, 8, 13} {
					got := Portrait(id, w, h)
					if w <= 0 || h <= 0 {
						if got != "" || Mini(id, w, h, "") != nil {
							t.Fatalf("%dx%d should be empty", w, h)
						}
						continue
					}
					checkFaceSize(t, "portrait", strings.Split(got, "\n"), w, h)
					if rows := Mini(id, w, h, "#101010"); rows != nil {
						checkFaceSize(t, "mini", rows, w, h)
					}
				}
			}
		}
		for _, size := range [][2]int{{200, 1}, {1, 200}, {120, 60}} {
			checkFaceSize(t, "large", strings.Split(Portrait(1, size[0], size[1]), "\n"), size[0], size[1])
		}
	}
}

func TestUnknownHero(t *testing.T) {
	useFaceProfile(t, termenv.TrueColor)
	if Mini(0, 4, 2, "") != nil || Mini(99999, 4, 2, "") != nil {
		t.Error("unknown hero should have no icon")
	}
	if !strings.Contains(Portrait(0, 8, 4), "?") {
		t.Error("placeholder should show a question mark")
	}
}

func TestNoFacesWithoutColour(t *testing.T) {
	useFaceProfile(t, termenv.Ascii)
	if Mini(1, 4, 2, "") != nil {
		t.Error("an uncoloured face is only a block")
	}
	if !strings.Contains(Portrait(1, 8, 4), "?") {
		t.Error("want the placeholder")
	}
}

func TestMiniBackground(t *testing.T) {
	useFaceProfile(t, termenv.TrueColor)
	// A wide box leaves margins, which must be exactly the map's colour.
	margin := lipgloss.NewStyle().Foreground(lipgloss.Color("#204060")).Background(lipgloss.Color("#204060")).Render("▀")
	open := strings.TrimSuffix(margin, "▀\x1b[0m")
	if row := Mini(1, 12, 2, "#204060")[0]; !strings.HasPrefix(row, open) {
		t.Errorf("margin is not the background: %q", row)
	}
	if row := Mini(1, 12, 2, "")[0]; !strings.HasPrefix(row, " ") {
		t.Errorf("margin should be left to the terminal: %q", row)
	}
	for _, bg := range []lipgloss.Color{"17", "#abc", "nonsense", "#zzzzzz", "-4", "999"} {
		checkFaceSize(t, string(bg), Mini(1, 6, 3, bg), 6, 3)
	}
}

func TestMiniCallerCannotSpoilCache(t *testing.T) {
	useFaceProfile(t, termenv.TrueColor)
	Mini(2, 4, 2, "")[0] = "spoiled"
	if Mini(2, 4, 2, "")[0] == "spoiled" {
		t.Error("cache shares its rows with callers")
	}
}

func TestBadAssets(t *testing.T) {
	bad := []byte("not a picture")
	for _, s := range []faceSheets{
		decodeFaces(bad, portraitsPNG, indexJSON),
		decodeFaces(iconsPNG, bad, indexJSON),
		decodeFaces(iconsPNG, portraitsPNG, bad),
		decodeFaces(iconsPNG[:len(iconsPNG)/2], portraitsPNG, indexJSON),
		decodeFaces(nil, nil, nil),
		decodeFaces(portraitsPNG, iconsPNG, []byte(`[{"id":1,"x":0.5}]`))} {
		_ = s.tiles[1]
	}
	if len(decodeFaces(iconsPNG, bad, indexJSON).tiles) != 0 {
		t.Error("half-loaded faces")
	}
	// An index longer than the sheets must skip the extra heroes.
	long := []byte(`[` + strings.Repeat(`{"id":1,"x":0.5},`, 200) + `{"id":7777,"x":0.5}]`)
	if _, ok := decodeFaces(iconsPNG, portraitsPNG, long).tiles[7777]; ok {
		t.Error("tile outside the sheet")
	}
}

func TestCacheIsBoundedAndConcurrent(t *testing.T) {
	useFaceProfile(t, termenv.TrueColor)
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 400 {
				Mini(1+i%60, 1+i%7, 1+g%3, hexColor(uint8(i), uint8(g), 0))
				Portrait(1+i%60, 2+i%5, 2)
			}
		}()
	}
	wg.Wait()
	faceCache.Lock()
	defer faceCache.Unlock()
	if n := len(faceCache.rows); n == 0 || n > cacheEntries {
		t.Errorf("%d cached faces", n)
	}
}

func BenchmarkMiniUncached(b *testing.B) {
	useFaceProfile(b, termenv.TrueColor)
	for i := range b.N {
		Mini(1, 6, 3, hexColor(uint8(i), uint8(i>>8), uint8(i>>16)))
	}
}

func BenchmarkPortraitUncached(b *testing.B) {
	useFaceProfile(b, termenv.TrueColor)
	for range b.N {
		clear(faceCache.rows)
		Portrait(1, 24, 12)
	}
}
