package mapview

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/ronaudinho/drt/internal/game"
	"github.com/ronaudinho/drt/internal/heroes"
)

func withPictures(t *testing.T) {
	EnablePictures(true)
	t.Cleanup(func() { EnablePictures(false) })
}

func TestPicturesKeepTheSize(t *testing.T) {
	withPictures(t)
	s := team(.5, .5, .01)
	for _, d := range [][2]int{{1, 1}, {30, 14}, {40, 20}, {61, 31}, {94, 47}, {200, 60}} {
		for _, sel := range []int{-1, 3} {
			checkSize(t, Render(s, Options{Width: d[0], Height: d[1], Faces: true, Selected: sel}), d[0], d[1])
		}
	}
}

func TestEveryLivingHeroGetsAPicture(t *testing.T) {
	withPictures(t)
	s := team(.5, .5, .01) // all in one fight
	s.Players[2].Alive = false
	out := Render(s, Options{Width: 40, Height: 20, Faces: true, Selected: -1})
	if n := strings.Count(out, "\x1bP"); n != 9 {
		t.Errorf("%d pictures, want 9", n)
	}
	if want := heroes.ByID(s.Players[2].HeroID).Abbr; !strings.Contains(ansi.Strip(out), "×"+want) {
		t.Error("the dead hero should keep a label")
	}
	if strings.Contains(Render(s, Options{Width: 40, Height: 20, Selected: -1}), "\x1bP") {
		t.Error("pictures with faces off")
	}
}

func TestPicturesOfAnyCellSize(t *testing.T) {
	withPictures(t)
	oldX, oldY := pixelsX, pixelsY
	t.Cleanup(func() { SetCellSize(oldX, oldY); pictureCache.Clear() })
	for _, d := range [][2]int{{4, 8}, {7, 15}, {9, 18}, {17, 36}, {40, 80}} {
		SetCellSize(d[0], d[1])
		pictureCache.Clear()
		art := Picture(game.Player{HeroID: 1}, 4, 2, true)
		if want := fmt.Sprintf("\"1;1;%d;%d#", 4*d[0], 2*d[1]); !strings.Contains(art[1], want) {
			t.Errorf("cell %v: no %s", d, want)
		}
	}
}

func TestPictureNeedsAnIcon(t *testing.T) {
	withPictures(t)
	if Picture(game.Player{HeroID: 0}, 4, 2, false) != nil {
		t.Error("picture for no hero")
	}
}

// Bubble Tea redraws only changed lines, so the line that paints an image
// must change whenever a line it covers does.
func TestSettle(t *testing.T) {
	withPictures(t)
	art := Picture(game.Player{HeroID: 1}, 4, 2, false)
	screen := func(first string) []string {
		return strings.Split(Settle(first+"\n"+strings.Join(art, "\n")+"\nend"), "\n")
	}
	a, b, c := screen("gold 100"), screen("gold 101"), screen("gold 100")
	if a[2] == b[2] {
		t.Error("the picture is not painted again")
	}
	if a[2] != c[2] || a[3] != "end" || a[1] != art[0] {
		t.Error("other lines changed")
	}
	if ansi.StringWidth(a[2]) != 4 {
		t.Error("the mark takes up room")
	}
}
