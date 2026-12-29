//go:build integration

package live

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRealList(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	s := New("")
	ms, err := s.List(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, ms)
	for _, m := range ms {
		t.Logf("%d %q %q-%q t=%d %d:%d lead=%d mmr=%d watching=%d heroes=%v", m.Info.MatchID, m.Info.League,
			m.Info.RadiantName, m.Info.DireName, m.GameTime, m.RadiantScore, m.DireScore, m.GoldLead, m.AvgMMR, m.Spectators, m.HeroIDs)
		require.NotEmpty(t, m.ServerSteamID)
	}
	w, stop := context.WithCancel(ctx)
	defer stop()
	got := make(chan error, 8)
	tl := s.Watch(w, ms[0], func(err error) { got <- err })
	require.NoError(t, <-got)
	require.Positive(t, tl.Len())
}
