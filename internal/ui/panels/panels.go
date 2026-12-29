// Package panels draws everything around the map.
package panels

import "github.com/ronaudinho/drt/internal/game"

// Column is a stat the table can sort by and emphasise.
type Column int

const (
	NetWorth Column = iota
	KDA
	Gold
	LastHits
	GPM
	Level
	Items
	NumColumns
)

func (c Column) String() string { return "" }

type TableOptions struct {
	Width, Height int
	Sort          Column
	Reverse       bool
	Selected      int  // slot, -1 for none
	Limited       bool // source has no player stats
}

// SortedSlots is the row order Table uses, for moving the selection.
func SortedSlots(s game.Snapshot, c Column, reverse bool) []int { return nil }

func Table(s game.Snapshot, o TableOptions) string { return "" }

// Detail describes one hero: bars, stats, items.
func Detail(p game.Player, w, h int) string { return "" }
