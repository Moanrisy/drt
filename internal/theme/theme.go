// Package theme holds the colours shared by every screen.
package theme

import (
	"github.com/charmbracelet/lipgloss"

	"github.com/ronaudinho/drt/internal/game"
)

// The colours in use, for a dark terminal until UseLight is called.
var (
	Radiant = lipgloss.Color("#7DA453")
	Dire    = lipgloss.Color("#C2513F")
	Text    = lipgloss.Color("#C8CCD4")
	Dim     = lipgloss.Color("#9AA1AC") // between Text and Muted
	Muted   = lipgloss.Color("#6B7280")
	Accent  = lipgloss.Color("#7AA2C9")
	Border  = lipgloss.Color("#3B4048")
)

// The Dota client's colours, made for a dark background.
var dark = [10]lipgloss.Color{
	"#3375FF", "#66FFBF", "#BF00BF", "#F3F00B", "#FF6B00",
	"#FE86C2", "#A1B447", "#65D9F7", "#008321", "#A46900",
}

// The same hues, dark enough to read as text on white.
var light = [10]lipgloss.Color{
	"#2563EB", "#0B8F68", "#A800A8", "#8A7D00", "#C84E00",
	"#D0397F", "#667619", "#0C7FA3", "#00701C", "#8A5800",
}

var (
	players = dark
	restyle []func()
)

// UseLight switches to colours that are readable on a light background. Call
// it before the program starts drawing.
func UseLight() {
	Radiant, Dire = "#3F7016", "#B3321F"
	Text, Dim, Muted = "#1F2328", "#4B535D", "#69727D"
	Accent, Border = "#0B62A8", "#BCC4CD"
	players = light
	for _, f := range restyle {
		f()
	}
}

// Styles runs f now and again whenever the colours change, for packages that
// keep ready-made styles.
func Styles(f func()) {
	restyle = append(restyle, f)
	f()
}

// Player returns the colour for a slot 0-9 on the terminal's background.
func Player(slot int) lipgloss.Color { return pick(players, slot) }

// PlayerOnMap is Player for the map, which is always dark.
func PlayerOnMap(slot int) lipgloss.Color { return pick(dark, slot) }

func pick(from [10]lipgloss.Color, slot int) lipgloss.Color {
	if slot < 0 || slot >= len(from) {
		return Muted
	}
	return from[slot]
}

// Team returns the team colour.
func Team(t game.Team) lipgloss.Color {
	if t == game.Dire {
		return Dire
	}
	return Radiant
}
