package live

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The recorded list is from about this moment. In it, league match 9177648978
// had its update and end times moved to stand in for a delayed broadcast.
var fixtureNow = time.Unix(1798549800, 0)

func readList(t *testing.T) []entry {
	t.Helper()
	b, err := os.ReadFile("testdata/live.json")
	require.NoError(t, err)
	var es []entry
	require.NoError(t, json.Unmarshal(b, &es))
	return es
}

func newService(t *testing.T, key string, h http.HandlerFunc) *Service {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	s := New(key)
	s.openDotaURL = srv.URL
	if s.steam != nil {
		s.steam.BaseURL = srv.URL
	}
	s.steamEvery, s.listEvery, s.maxBackoff = time.Millisecond, time.Millisecond, 2*time.Millisecond
	return s
}

func TestList(t *testing.T) {
	body, err := os.ReadFile("testdata/live.json")
	require.NoError(t, err)
	var leagueCalls atomic.Int32
	s := newService(t, "", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Date", fixtureNow.UTC().Format(http.TimeFormat))
		if r.URL.Path == "/leagues/19635" {
			leagueCalls.Add(1)
			io.WriteString(w, `{"leagueid":19635,"name":"Some Cup"}`)
			return
		}
		require.Equal(t, "/live", r.URL.Path)
		w.Write(body)
	})
	for range 2 {
		ms, err := s.List(context.Background())
		require.NoError(t, err)
		var ids []int64
		for _, m := range ms {
			ids = append(ids, m.Info.MatchID)
			require.True(t, m.Info.Live)
			require.Len(t, m.HeroIDs, 10)
		}
		// Gone: finished 9177711359, stale 9177685358, custom 9177806452 and 9177735472.
		require.Equal(t, []int64{9177648978, 9177783391, 9177741403, 9177768417}, ids)

		pro := ms[0]
		require.Equal(t, "Some Cup", pro.Info.League)
		require.Equal(t, []int{99, 16, 41, 21, 31, 145, 155, 37, 105, 13}, pro.HeroIDs)
		require.NotEmpty(t, pro.PlayerNames[0])
		require.Equal(t, 2004, pro.GameTime)
		require.Equal(t, 25508, pro.GoldLead)
		require.Equal(t, 900, pro.Delay)
		require.NotEmpty(t, pro.ServerSteamID)
	}
	require.EqualValues(t, 1, leagueCalls.Load(), "league name is cached")
}

func TestListSurvivesMissingLeagueName(t *testing.T) {
	s := newService(t, "", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/live" {
			http.Error(w, "no", 500)
			return
		}
		io.WriteString(w, `[{"match_id":7,"server_steam_id":90300731779014684,"league_id":3,"game_mode":2}]`)
	})
	ms, err := s.List(context.Background())
	require.NoError(t, err)
	require.Len(t, ms, 1)
	require.Equal(t, "90300731779014684", ms[0].ServerSteamID)
	require.Empty(t, ms[0].Info.League)
}

func TestListErrors(t *testing.T) {
	for _, tc := range []struct {
		code int
		body string
	}{{429, ""}, {503, ""}, {200, "<html>"}, {200, ""}} {
		s := newService(t, "", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.code)
			io.WriteString(w, tc.body)
		})
		ms, err := s.List(context.Background())
		require.Error(t, err)
		require.Nil(t, ms)
	}
}

func TestSlots(t *testing.T) {
	var zero, one entry
	for team := range 2 {
		for slot := range 5 {
			hero := team*5 + slot + 1
			p := fmt.Sprintf(`{"hero_id":%d,"team":%d,"team_slot":`, hero, team)
			for add, e := range map[int]*entry{0: &zero, 1: &one} {
				var ep entryPlayer
				require.NoError(t, json.Unmarshal(fmt.Appendf(nil, "%s%d}", p, slot+add), &ep))
				e.Players = append([]entryPlayer{ep}, e.Players...) // reversed
			}
		}
	}
	want := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	got, _ := zero.bySlot()
	require.Equal(t, want, got)
	got, _ = one.bySlot()
	require.Equal(t, want, got)

	odd := entry{Players: []entryPlayer{
		{HeroID: 1, TeamSlot: 1}, {HeroID: 2, TeamSlot: 1}, {HeroID: 3, TeamSlot: 99}, {HeroID: 4, Team: 7, TeamSlot: 1},
	}}
	got, _ = odd.bySlot()
	require.Equal(t, []int{1, 2, 3, 0, 0, 0, 0, 0, 0, 0}, got)
}

func TestListSkipsOddEntries(t *testing.T) {
	body := `[5,null,{"match_id":{}},{"match_id":7,"game_mode":2,"team_name_radiant":3,"team_name_dire":"B","players":{}},
		{"match_id":"8","game_mode":"2","players":[null,4,{"hero_id":"9","team":1,"team_slot":1}]}]`
	s := newService(t, "", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) })
	ms, err := s.List(context.Background())
	require.NoError(t, err)
	require.Len(t, ms, 2)
	require.Equal(t, "B", ms[0].Info.DireName)
	require.Contains(t, ms[1].HeroIDs, 9)

	body = `{"error":"down"}`
	_, err = s.List(context.Background())
	require.Error(t, err)
}
