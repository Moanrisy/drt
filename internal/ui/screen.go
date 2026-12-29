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
	return matchScreen{Model: viewer.New(tl, w, h), live: tl.Info().Live}
}

type matchScreen struct {
	viewer.Model
	live   bool
	resume []tea.Msg // keys that undo what Hide did
}

func (s matchScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	var cmd tea.Cmd
	s.Model, cmd = s.Model.Update(msg)
	return s, cmd
}

// Hide pauses a replay by pressing the viewer's own pause key. Just holding
// back its frames would skip up to a second, times the speed, on return.
// Live matches keep going. Init returns the pending frame, so it is nil
// when nothing is playing.
func (s matchScreen) Hide(hidden bool) (screen, tea.Cmd) {
	var (
		pause tea.Msg = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
		help  tea.Msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}}
		cmds  []tea.Cmd
	)
	press := func(k tea.Msg) {
		var cmd tea.Cmd
		s.Model, cmd = s.Model.Update(k)
		cmds = append(cmds, cmd)
	}
	if !hidden {
		keys := s.resume
		s.resume = nil
		for _, k := range keys {
			press(k)
		}
		return s, tea.Batch(cmds...)
	}
	if s.live || s.Model.Init() == nil {
		return s, nil
	}
	press(pause)
	s.resume = []tea.Msg{pause}
	if s.Model.Init() != nil { // the open help swallowed the key and closed
		press(pause)
		s.resume = append(s.resume, help)
	}
	return s, tea.Batch(cmds...)
}
