package mapview

import "github.com/charmbracelet/lipgloss"

// Mini returns a hero face as h rows of w cells for placing on the map, or
// nil when there is no face for heroID. bg shows through transparent parts.
func Mini(heroID, w, h int, bg lipgloss.Color) []string { return nil }

// Portrait draws a hero's face w cells wide and h high in half blocks.
func Portrait(heroID, w, h int) string { return "" }
