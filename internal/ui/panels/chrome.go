package panels

import "github.com/ronaudinho/drt/internal/game"

// Header is one line: clock, team names, score, gold lead, right-aligned status.
func Header(s game.Snapshot, info game.Info, status string, w int) string { return "" }

// Bar is the one-line timeline: elapsed part, kill ticks, end time.
func Bar(start, end, now float64, events []game.Event, w int) string { return "" }

// BarTime converts a click at cell x of Bar into a time; ok is false outside the track.
func BarTime(start, end float64, x, w int) (tm float64, ok bool) { return 0, false }

// Log lists the latest events up to now, newest last. s supplies hero names.
func Log(events []game.Event, s game.Snapshot, now float64, w, h int) string { return "" }
