// Package live lists live matches and follows one of them.
package live

import (
	"context"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ronaudinho/drt/internal/client/steam"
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
type Service struct {
	steam *steam.Client // nil without a key
	http  *http.Client

	// Replaced in tests.
	openDotaURL string
	steamEvery  time.Duration // between Steam polls
	listEvery   time.Duration // between OpenDota polls
	maxBackoff  time.Duration

	mu      sync.Mutex
	leagues map[int64]string // names by ID, "" when the lookup failed
}

func New(steamKey string) *Service {
	s := &Service{
		http:        &http.Client{Timeout: 15 * time.Second},
		openDotaURL: "https://api.opendota.com/api",
		steamEvery:  4 * time.Second,
		listEvery:   30 * time.Second, // OpenDota allows 3000 requests a day per address
		maxBackoff:  time.Minute,
		leagues:     map[int64]string{},
	}
	if key := strings.TrimSpace(steamKey); key != "" {
		s.steam = steam.New(key)
	}
	return s
}

// HasKey reports whether full live stats are available.
func (s *Service) HasKey() bool { return s.steam != nil }

// Watch follows m until ctx ends or the match does. It returns at once; the
// timeline fills in the background. onStatus, if not nil, is called from
// another goroutine with nil after a good update and an error after a bad one.
func (s *Service) Watch(ctx context.Context, m Match, onStatus func(error)) *game.Timeline {
	if onStatus == nil {
		onStatus = func(error) {}
	}
	m.Info.Live = true
	full := s.HasKey() && m.ServerSteamID != "" && m.ServerSteamID != "0"
	m.Info.Limited = !full
	tl := game.NewTimeline(m.Info)
	go func() {
		if full && !s.watchSteam(ctx, m, tl, onStatus) {
			return
		}
		s.watchList(ctx, m, tl, onStatus)
	}()
	return tl
}

// wait sleeps for d give or take a fifth, so that polls from several viewers
// do not line up. It reports false when ctx ended.
func wait(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(time.Duration(float64(d) * (0.8 + 0.4*rand.Float64())))
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// backoff doubles every for each failure in a row, up to the maximum.
func (s *Service) backoff(every time.Duration, failures int) time.Duration {
	for ; failures > 0 && every < s.maxBackoff; failures-- {
		every *= 2
	}
	return min(every, max(s.maxBackoff, s.listEvery))
}
