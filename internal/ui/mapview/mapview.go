// Package mapview draws the minimap.
package mapview

import "github.com/ronaudinho/drt/internal/game"

type Options struct {
	Width, Height int  // exact size in cells, without a border
	Faces         bool // hero portraits instead of dots with initials
	Selected      int  // slot to highlight, -1 for none
}

// Render draws s in exactly Height lines of Width cells.
func Render(s game.Snapshot, o Options) string { return "" }
