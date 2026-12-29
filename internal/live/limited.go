package live

import (
	"context"
	"errors"

	"github.com/ronaudinho/drt/internal/game"
)

var errNotListed = errors.New("match is no longer in the live list")

// missingLimit is how many polls in a row a match may be absent from the
// list before it counts as over. It covers one refresh by OpenDota (3 min).
const missingLimit = 12

// watchList follows m through OpenDota's list: score, gold lead and heroes.
func (s *Service) watchList(ctx context.Context, m Match, tl *game.Timeline, onStatus func(error)) {
	info := tl.Info()
	info.Limited = true
	tl.SetInfo(info)
	last := m.snapshot(nil)
	tl.Append(last) // something to show before the first refresh

	missing, failures := 0, 0
	for {
		l, err := s.fetchList(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			failures++
			onStatus(err)
		} else {
			failures = 0
			e, found := l.find(m.Info.MatchID)
			if found {
				missing = 0
				if next := e.match().snapshot(last.Players); tl.Append(next) {
					last = next
				}
				if l.finished(e) || l.stale(e) {
					tl.End()
					onStatus(nil)
					return
				}
				onStatus(nil)
			} else {
				missing++
				onStatus(errNotListed)
				if missing >= missingLimit {
					tl.End()
					return
				}
			}
		}
		if !wait(ctx, s.backoff(s.listEvery, failures)) {
			return
		}
	}
}

func (l liveList) find(id int64) (entry, bool) {
	for _, e := range l.entries {
		if int64(e.MatchID) == id {
			return e, true
		}
	}
	return entry{}, false
}

// snapshot is what the list knows. Heroes and names missing from m (the list
// drops them near the end) are taken from prev.
func (m Match) snapshot(prev []game.Player) game.Snapshot {
	s := game.Snapshot{
		Time:         float64(m.GameTime),
		RadiantScore: m.RadiantScore,
		DireScore:    m.DireScore,
		GoldLead:     m.GoldLead,
		Players:      blankPlayers(),
	}
	for i := range s.Players {
		p := &s.Players[i]
		if i < len(prev) {
			*p = prev[i]
		}
		if i < len(m.HeroIDs) && m.HeroIDs[i] != 0 {
			p.HeroID = m.HeroIDs[i]
		}
		if i < len(m.PlayerNames) && m.PlayerNames[i] != "" {
			p.Name = m.PlayerNames[i]
		}
	}
	return s
}

func blankPlayers() []game.Player {
	ps := make([]game.Player, 10)
	for i := range ps {
		ps[i] = game.Player{Slot: i, Team: game.Team(i / 5), Alive: true}
	}
	return ps
}
