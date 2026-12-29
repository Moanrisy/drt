//go:build integration

package live

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/ronaudinho/drt/internal/game"
)

// TestSteamWatch follows a real match. It needs STEAM_API_KEY.
func TestSteamWatch(t *testing.T) {
	key := os.Getenv("STEAM_API_KEY")
	if key == "" {
		t.Skip("STEAM_API_KEY is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	s := New(key)
	ms, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	leagues := 0
	for _, m := range ms {
		if m.Info.League != "" || m.Info.RadiantName != "" {
			leagues++
		}
	}
	t.Logf("%d matches, %d of them league matches", len(ms), leagues)

	// The first few cover league matches, which are listed first.
	full := 0
	for i, m := range ms[:min(5, len(ms))] {
		if m.GameTime < 60 {
			continue
		}
		wctx, stop := context.WithTimeout(ctx, 9*time.Second)
		var last error
		tl := s.Watch(wctx, m, func(err error) { last = err })
		<-wctx.Done()
		stop()
		time.Sleep(50 * time.Millisecond) // let the last status call finish
		_, end := tl.Range()
		snap, _ := tl.At(end)
		placed := 0
		for _, p := range snap.Players {
			if p.HasPos {
				placed++
				if p.X <= 0 || p.X >= 1 || p.Y <= 0 || p.Y >= 1 {
					t.Errorf("match %d: slot %d is off the map: %.2f %.2f", i, p.Slot, p.X, p.Y)
				}
			}
		}
		up := 0
		for _, b := range snap.Buildings {
			if b.Alive {
				up++
			}
		}
		t.Logf("match %d: league %q delay %ds limited %v, %d snapshots, list clock %d, now %.0f, %d heroes placed, %d buildings up, score %d-%d, status %v",
			i, m.Info.League, m.Delay, tl.Info().Limited, tl.Len(), m.GameTime, end, placed, up, snap.RadiantScore, snap.DireScore, last)
		if !tl.Info().Limited {
			full++
			if placed != 10 || snap.Players[0].NetWorth == 0 || snap.Players[9].Team != game.Dire {
				t.Errorf("match %d: incomplete stats: %+v", i, snap.Players[0])
			}
		}
	}
	if full == 0 {
		t.Error("no match had full stats")
	}
}
