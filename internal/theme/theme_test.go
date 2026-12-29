package theme

import (
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/lucasb-eyer/go-colorful"
)

// contrast is the WCAG ratio: 1 is invisible, 3 is the least for large text.
func contrast(t *testing.T, a, b lipgloss.Color) float64 {
	lum := func(c lipgloss.Color) float64 {
		v, err := colorful.Hex(string(c))
		if err != nil {
			t.Fatal(err)
		}
		r, g, b := v.LinearRgb()
		return .2126*r + .7152*g + .0722*b
	}
	x, y := lum(a), lum(b)
	return (max(x, y) + .05) / (min(x, y) + .05)
}

func TestLightIsReadable(t *testing.T) {
	r, d, tx, di, mu, ac, bo := Radiant, Dire, Text, Dim, Muted, Accent, Border
	t.Cleanup(func() { Radiant, Dire, Text, Dim, Muted, Accent, Border, players = r, d, tx, di, mu, ac, bo, dark })
	ran := 0
	Styles(func() { ran++ })
	UseLight()
	if ran != 2 {
		t.Errorf("styles built %d times, want 2", ran)
	}
	all := append([]lipgloss.Color{Radiant, Dire, Text, Dim, Muted, Accent}, players[:]...)
	for _, c := range all {
		if got := contrast(t, c, "#FFFFFF"); got < 4 {
			t.Errorf("%s on white has contrast %.1f", c, got)
		}
	}
	if PlayerOnMap(3) != dark[3] {
		t.Error("the map must keep its colours")
	}
}
