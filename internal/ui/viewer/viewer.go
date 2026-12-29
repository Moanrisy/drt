// Package viewer is the match screen, for replays and live matches alike.
package viewer

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/ronaudinho/drt/internal/game"
)

// BackMsg is sent when the user leaves the match.
type BackMsg struct{}

// StatusMsg reports the health of a live feed; nil Err means healthy.
type StatusMsg struct{ Err error }

// Model is the match screen. Boss mode is handled by the root model, which
// keeps passing it messages while hidden.
type Model struct{}

// New shows tl. A replay starts playing from its first snapshot; a live
// match starts at, and follows, the newest data.
func New(tl *game.Timeline, width, height int) Model { return Model{} }

func (m Model) Init() tea.Cmd                       { return nil }
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) { return m, nil }
func (m Model) View() string                        { return "" }
