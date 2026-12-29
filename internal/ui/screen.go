package ui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/ronaudinho/drt/internal/game"
	"github.com/ronaudinho/drt/internal/ui/viewer"
)

// screen is a match on display. Tests replace it with a fake.
type screen interface {
	Init() tea.Cmd
	Update(tea.Msg) (screen, tea.Cmd)
	View() string
	// Hide is called when the boss screen covers or uncovers the match.
	Hide(bool) (screen, tea.Cmd)
}

func newMatchScreen(tl *game.Timeline, w, h int) screen {
	return matchScreen{viewer.New(tl, w, h)}
}

type matchScreen struct {
	viewer.Model
}

func (s matchScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	var cmd tea.Cmd
	s.Model, cmd = s.Model.Update(msg)
	return s, cmd
}

func (s matchScreen) Hide(hidden bool) (screen, tea.Cmd) {
	var cmd tea.Cmd
	s.Model, cmd = s.Model.SetHidden(hidden)
	return s, cmd
}
