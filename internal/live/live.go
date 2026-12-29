// Package live lists live matches and follows one of them.
package live

import (
	"context"
	"errors"

	"github.com/ronaudinho/drt/internal/game"
)

// Match is an entry in the live list.
type Match struct {
	Info          game.Info
	ServerSteamID string
	GameTime      int // seconds
	RadiantScore  int
	DireScore     int
	GoldLead      int
	Spectators    int
	AvgMMR        int
	Delay         int   // seconds behind the real match
	HeroIDs       []int // by slot, 0 when unknown
	PlayerNames   []string
}

// Service talks to OpenDota, and to Steam when it has a key.
type Service struct{}

func New(steamKey string) *Service { return &Service{} }

// HasKey reports whether full live stats are available.
func (s *Service) HasKey() bool { return false }

// List returns live matches, most interesting first.
func (s *Service) List(ctx context.Context) ([]Match, error) {
	return nil, errors.New("not implemented")
}

// Watch follows m until ctx ends or the match does. It returns at once; the
// timeline fills in the background. onStatus, if not nil, is called from
// another goroutine with nil after a good update and an error after a bad one.
func (s *Service) Watch(ctx context.Context, m Match, onStatus func(error)) *game.Timeline {
	return game.NewTimeline(m.Info)
}
