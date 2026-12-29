// Package theme holds the colours shared by every screen.
package theme

import (
	"github.com/charmbracelet/lipgloss"

	"github.com/ronaudinho/drt/internal/game"
)

var (
	Radiant = lipgloss.Color("#7DA453")
	Dire    = lipgloss.Color("#C2513F")
	Text    = lipgloss.Color("#C8CCD4")
	Muted   = lipgloss.Color("#6B7280")
	Accent  = lipgloss.Color("#7AA2C9")
	Border  = lipgloss.Color("#3B4048")
)

var players = [10]lipgloss.Color{
	"#3375FF", "#66FFBF", "#BF00BF", "#F3F00B", "#FF6B00",
	"#FE86C2", "#A1B447", "#65D9F7", "#008321", "#A46900",
}

// Player returns the Dota client's colour for a slot 0-9.
func Player(slot int) lipgloss.Color {
	if slot < 0 || slot >= len(players) {
		return Text
	}
	return players[slot]
}

// Team returns the team colour.
func Team(t game.Team) lipgloss.Color {
	if t == game.Dire {
		return Dire
	}
	return Radiant
}
