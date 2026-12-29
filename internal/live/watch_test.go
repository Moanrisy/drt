package live

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ronaudinho/drt/internal/client/steam"
	"github.com/ronaudinho/drt/internal/game"
	"github.com/ronaudinho/drt/internal/heroes"
)

func realtime(t *testing.T) *steam.Stats {
	t.Helper()
	b, err := os.ReadFile("../client/steam/testdata/realtime.json")
	require.NoError(t, err)
	var st steam.Stats
	require.NoError(t, json.Unmarshal(b, &st))
	return &st
}

func newTracker() *tracker {
	return &tracker{tl: game.NewTimeline(game.Info{}), lastNews: time.Now()}
}

func (t *tracker) latest() game.Snapshot {
	_, end := t.tl.Range()
	s, _ := t.tl.At(end)
	return s
}

func TestUpdateRecordedMatch(t *testing.T) {
	tr := newTracker()
	require.NoError(t, tr.update(realtime(t)))
	s := tr.latest()
	require.EqualValues(t, 1395, s.Time)
	require.Equal(t, 20, s.RadiantScore)
	require.Equal(t, 30, s.DireScore)
	require.Equal(t, 29921-44273, s.GoldLead)
	require.Len(t, s.Players, 10)
	for i, p := range s.Players {
		require.Equal(t, i, p.Slot)
		require.True(t, p.HasPos && p.Alive)
	}
	jakiro := s.Players[0]
	require.Equal(t, 6, jakiro.Kills)
	require.Equal(t, 25, jakiro.LastHits)
	require.Len(t, jakiro.Items, 6)
	require.Equal(t, heroes.ItemKey(244), jakiro.Items[0])
	require.NotEmpty(t, jakiro.Items[0])
	require.Empty(t, tr.tl.Events(), "buildings lost before joining are not news")
	require.False(t, tr.over)
}

// Every standing building of the recorded response must land where replays
// have it. Lane towers were moved by later patches, bases were not.
func TestCoordinates(t *testing.T) {
	st := realtime(t)
	require.Equal(t, known, project(nil))
	old := project(st.Buildings)
	require.InDelta(t, 16576, old.xScale, 4)
	require.InDelta(t, 16576, old.yScale, 4)

	n := 0
	for i, b := range st.Buildings {
		l := layout[i]
		if b.Team == 0 {
			continue
		}
		require.Equal(t, []steam.Int{l.team, l.kind, l.lane}, []steam.Int{b.Team, b.Type, b.Lane}, "place %d", i)
		x, y := old.toMap(b.X, b.Y)
		wx, wy := game.NormWorld(l.x, l.y)
		tolerance := .035 // about 600 units
		if b.Tier <= 2 && b.Type == steam.TypeTower {
			tolerance = .12
		}
		require.InDelta(t, wx, x, tolerance, "%v", l)
		require.InDelta(t, wy, y, tolerance, "%v", l)
		n++
	}
	require.Equal(t, 26, n)

	// A resized map only changes the scale.
	for i := range st.Buildings {
		st.Buildings[i].X *= .8
		st.Buildings[i].Y *= .8
	}
	require.InDelta(t, 16576/.8, project(st.Buildings).xScale, 4)
}

// Buildings of a live response of December 2026, by place in the list.
func TestCurrentCoordinates(t *testing.T) {
	seen := map[int][2]float64{
		0:  {-0.3103448152542114, 0.1009175181388855},
		5:  {-0.2272726595401764, -0.18577975034713745},
		7:  {-0.017633140087127686, -0.28669726848602295},
		17: {-0.289968341588974, -0.243501216173172},
		35: {0.27076786756515503, 0.25114667415618896},
	}
	ancient := func(i int) steam.Building {
		return steam.Building{Team: layout[i].team, Type: steam.TypeAncient, X: seen[i][0], Y: seen[i][1]}
	}
	for _, p := range []projection{known, project([]steam.Building{ancient(17), ancient(35)})} {
		for i, at := range seen {
			x, y := p.world(at[0], at[1])
			require.InDelta(t, layout[i].x, x, 5, "place %d", i)
			require.InDelta(t, layout[i].y, y, 5, "place %d", i)
		}
	}
}

func TestBadUpdatesKeepLastState(t *testing.T) {
	tr := newTracker()
	require.NoError(t, tr.update(realtime(t)))
	want := tr.latest()

	require.NoError(t, tr.update(realtime(t)), "repeated")
	back := realtime(t)
	back.Match.GameTime = 100
	require.NoError(t, tr.update(back), "backwards")
	require.Error(t, tr.update(&steam.Stats{}), "empty")
	require.Equal(t, 1, tr.tl.Len())
	require.Equal(t, want, tr.latest())

	gap := realtime(t)
	gap.Match.GameTime += 5
	gap.Teams[0].Players = gap.Teams[0].Players[:3] // two missing
	gap.Teams[1].Players[0].HeroID = 0
	gap.Buildings = nil
	require.NoError(t, tr.update(gap))
	got := tr.latest()
	require.Equal(t, 2, tr.tl.Len())
	require.Len(t, got.Players, 10)
	require.Equal(t, want.Players[3:6], got.Players[3:6], "the ones missing")
	require.Equal(t, want.Buildings, got.Buildings)
	require.Empty(t, tr.tl.Events())
}

func TestDraftIsNotRecorded(t *testing.T) {
	tr := newTracker()
	st := realtime(t)
	st.Match.GameState, st.Match.GameTime = 2, 50
	require.ErrorIs(t, tr.update(st), errDrafting)
	st.Match.GameState, st.Match.GameTime = steam.StatePreGame, -80
	require.NoError(t, tr.update(st))
	require.EqualValues(t, -80, tr.latest().Time)
}

func TestDeathAndRespawn(t *testing.T) {
	tr := newTracker()
	require.NoError(t, tr.update(realtime(t)))
	at := func(add int, change func(p *steam.Player)) game.Player {
		st := realtime(t)
		st.Match.GameTime += steam.Int(add)
		p := &st.Teams[0].Players[1]
		p.Deaths++
		change(p)
		require.NoError(t, tr.update(st))
		return tr.latest().Players[1]
	}
	require.False(t, at(5, func(p *steam.Player) {}).Alive)
	require.False(t, at(10, func(p *steam.Player) {}).Alive)
	require.True(t, at(15, func(p *steam.Player) { p.X, p.Y = -.42, -.4 }).Alive, "moved to the fountain")
	require.False(t, at(20, func(p *steam.Player) { p.Deaths++ }).Alive)
	require.True(t, at(200, func(p *steam.Player) { p.Deaths++ }).Alive, "nobody is dead that long")
}

func pickedPlayers() []game.Player {
	ps := blankPlayers()
	for i := range ps {
		ps[i].HeroID = i + 1
	}
	return ps
}

func TestKillEvents(t *testing.T) {
	run := func(kills, deaths map[int]int) [][3]int {
		before, after := pickedPlayers(), pickedPlayers()
		for i, n := range kills {
			after[i].Kills += n
		}
		for i, n := range deaths {
			after[i].Deaths += n
		}
		var got [][3]int
		for _, e := range killEvents(9, before, after) {
			require.EqualValues(t, 9, e.Time)
			require.Equal(t, game.EventKill, e.Kind)
			got = append(got, [3]int{int(e.Team), e.Killer, e.Victim})
		}
		return got
	}
	type m = map[int]int
	require.Empty(t, run(nil, nil))
	require.Equal(t, [][3]int{{0, 2, 7}}, run(m{2: 1}, m{7: 1}))
	require.Equal(t, [][3]int{{0, 2, 7}, {0, 2, 8}}, run(m{2: 2}, m{7: 1, 8: 1}), "double kill")
	require.Equal(t, [][3]int{{0, 1, 6}, {1, 6, 1}}, run(m{1: 1, 6: 1}, m{1: 1, 6: 1}), "trade")
	require.Equal(t, [][3]int{{0, -1, 7}, {0, -1, 8}}, run(m{2: 1, 3: 1}, m{7: 1, 8: 1}), "ambiguous")
	require.Equal(t, [][3]int{{1, -1, 0}}, run(nil, m{0: 1}), "killed by a tower")
	require.Equal(t, [][3]int{{0, -1, 7}, {0, -1, 8}}, run(m{2: 1}, m{7: 1, 8: 1}), "one of them died otherwise")
	require.Equal(t, [][3]int{{1, 9, -1}}, run(m{9: 1}, nil))
	require.Empty(t, run(m{2: -1}, m{7: -1}), "corrected counts")
}

func TestBuildingEvents(t *testing.T) {
	tr := newTracker()
	require.NoError(t, tr.update(realtime(t)))
	total := len(tr.latest().Buildings)
	require.Equal(t, 36, total)

	st := realtime(t)
	st.Match.GameTime += 5
	st.Buildings[22] = steam.Building{Destroyed: true} // Dire mid tier 2
	require.NoError(t, tr.update(st))
	ev := tr.tl.Events()
	require.Len(t, ev, 1)
	require.Equal(t, game.Event{Time: 1400, Kind: game.EventBuilding, Team: game.Radiant,
		Killer: -1, Victim: -1, Text: "Dire mid tier 2 tower destroyed"}, ev[0])
	b := tr.latest().Buildings
	require.Len(t, b, total)
	require.False(t, b[22].Alive)
	require.InDelta(t, .64, b[22].X, .02)

	// The ancient falls and takes its side's entries with it.
	for i := range 2 {
		st = realtime(t)
		st.Match.GameTime += steam.Int(10 + i)
		for j := 18; j < 36; j++ {
			st.Buildings[j] = steam.Building{Destroyed: true}
		}
		require.False(t, tr.over)
		require.NoError(t, tr.update(st))
	}
	ev = tr.tl.Events()
	require.Len(t, ev, 2)
	require.Equal(t, "Dire ancient destroyed", ev[1].Text)
	require.True(t, tr.over)
}

func TestServerMovedToAnotherMatch(t *testing.T) {
	tr := newTracker()
	tr.matchID = 1
	require.Error(t, tr.update(realtime(t)))
	require.True(t, tr.over)
	require.Zero(t, tr.tl.Len())
}

// statuses collects onStatus calls.
type statuses struct {
	mu   sync.Mutex
	errs []error
}

func (s *statuses) add(err error) {
	s.mu.Lock()
	s.errs = append(s.errs, err)
	s.mu.Unlock()
}

func (s *statuses) has(target error) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.errs {
		if e == target || target != nil && errors.Is(e, target) {
			return true
		}
	}
	return false
}

func eventually(t *testing.T, f func() bool, msg string) {
	t.Helper()
	require.Eventually(t, f, 5*time.Second, 5*time.Millisecond, msg)
}

const matchID = 4631221353

func TestWatchSteamToTheEnd(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	s := newService(t, "key", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if !strings.Contains(r.URL.Path, "GetRealtimeStats") {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		switch n {
		case 2:
			w.WriteHeader(429)
			return
		case 3:
			w.WriteHeader(400)
			return
		case 4:
			io.WriteString(w, "{}")
			return
		case 5:
			io.WriteString(w, `{"teams":[{`)
			return
		}
		b, _ := os.ReadFile("../client/steam/testdata/realtime.json")
		var v map[string]any
		_ = json.Unmarshal(b, &v)
		m := v["match"].(map[string]any)
		m["game_time"] = 1395 + n
		if n >= 8 {
			m["game_state"] = 6
		}
		_ = json.NewEncoder(w).Encode(v)
	})
	require.True(t, s.HasKey())
	var st statuses
	tl := s.Watch(context.Background(), Match{Info: game.Info{MatchID: matchID}, ServerSteamID: "5"}, st.add)
	eventually(t, tl.Ended, "never ended")
	require.Equal(t, 4, tl.Len())
	require.False(t, tl.Info().Limited)
	require.True(t, tl.Info().Live)
	require.True(t, st.has(nil))
	require.True(t, st.has(steam.ErrThrottled))
	require.True(t, st.has(steam.ErrUnavailable))
}

func TestWatchSteamMatchDisappears(t *testing.T) {
	var once sync.Once
	s := newService(t, "key", func(w http.ResponseWriter, r *http.Request) {
		w2 := false
		once.Do(func() {
			b, _ := os.ReadFile("../client/steam/testdata/realtime.json")
			w.Write(b)
			w2 = true
		})
		if !w2 {
			w.WriteHeader(400)
		}
	})
	tl := s.Watch(context.Background(), Match{Info: game.Info{MatchID: matchID}, ServerSteamID: "5"}, nil)
	eventually(t, tl.Ended, "never ended")
	require.Equal(t, 1, tl.Len())
}

const listEntry = `[{"match_id":"7","server_steam_id":"5","game_mode":22,"game_time":%TIME%,"radiant_lead":-300,` +
	`"radiant_score":3,"dire_score":4,"last_update_time":1000,"deactivate_time":%END%,"players":[%PLAYERS%]}]`

func TestWatchFallsBackWhenSteamCannotHelp(t *testing.T) {
	for _, tc := range []struct {
		code int
		body string
		want error
	}{{403, "verify your key= parameter", steam.ErrBadKey}, {400, "", steam.ErrUnavailable}} {
		s := newService(t, "key", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/live" {
				w.WriteHeader(tc.code)
				io.WriteString(w, tc.body)
				return
			}
			io.WriteString(w, strings.NewReplacer("%TIME%", "90", "%END%", "0", "%PLAYERS%", "").Replace(listEntry))
		})
		ctx, cancel := context.WithCancel(context.Background())
		var st statuses
		tl := s.Watch(ctx, Match{Info: game.Info{MatchID: 7}, ServerSteamID: "5", GameTime: 60}, st.add)
		eventually(t, func() bool { return tl.Len() == 2 }, "no limited data")
		cancel()
		require.True(t, tl.Info().Limited)
		require.True(t, st.has(tc.want))
	}
}

func TestWatchLimited(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	s := newService(t, "", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 2 {
			w.WriteHeader(500)
			return
		}
		tm, end, players := "120", "0", `{"hero_id":8,"team":1,"team_slot":2}`
		if n > 3 {
			tm, end, players = "300", "1", "" // the list drops heroes at the end
		}
		io.WriteString(w, strings.NewReplacer("%TIME%", tm, "%END%", end, "%PLAYERS%", players).Replace(listEntry))
	})
	require.False(t, s.HasKey())
	var st statuses
	tl := s.Watch(context.Background(), Match{Info: game.Info{MatchID: 7}, ServerSteamID: "5", GameTime: 60}, st.add)
	require.True(t, tl.Info().Limited)
	eventually(t, tl.Ended, "never ended")
	require.Equal(t, 3, tl.Len(), "initial, 120 and 300; the repeat is dropped")
	snap, _ := tl.At(300)
	require.Equal(t, -300, snap.GoldLead)
	require.Equal(t, 4, snap.DireScore)
	require.Len(t, snap.Players, 10)
	require.Equal(t, 8, snap.Players[6].HeroID)
	for _, p := range snap.Players {
		require.True(t, p.Alive)
		require.False(t, p.HasPos)
	}
	require.True(t, st.has(nil))
}

func TestWatchLimitedMatchLeavesList(t *testing.T) {
	s := newService(t, "", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "[]") })
	var st statuses
	tl := s.Watch(context.Background(), Match{Info: game.Info{MatchID: 7}}, st.add)
	eventually(t, tl.Ended, "never ended")
	require.True(t, st.has(errNotListed))
}

func TestCancelStopsWatching(t *testing.T) {
	hang := func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	list := func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }
	for name, h := range map[string]http.HandlerFunc{"in a request": hang, "between requests": list} {
		for _, key := range []string{"", "key"} {
			s := newService(t, key, h)
			s.steamEvery, s.listEvery, s.maxBackoff = time.Hour, time.Hour, time.Hour
			ctx, cancel := context.WithCancel(context.Background())
			tl := s.Watch(ctx, Match{Info: game.Info{MatchID: 7}, ServerSteamID: "5"}, nil)
			time.Sleep(30 * time.Millisecond)
			cancel()
			eventually(t, func() bool { return !watching() }, name+": goroutine leaked")
			require.False(t, tl.Ended(), "the match did not end, we left")
		}
	}
}

func watching() bool {
	buf := make([]byte, 1<<20)
	return strings.Contains(string(buf[:runtime.Stack(buf, true)]), "(*Service).Watch.func")
}

func TestBackoff(t *testing.T) {
	s := New("")
	require.Equal(t, 4*time.Second, s.backoff(4*time.Second, 0))
	require.Equal(t, 16*time.Second, s.backoff(4*time.Second, 2))
	require.Equal(t, time.Minute, s.backoff(4*time.Second, 1000))
}

// These states come before the match, though their numbers are above post-game's.
func TestLateNumberedStatesAreNotTheEnd(t *testing.T) {
	for _, state := range []steam.Int{8, 9, 10, 11, 12} {
		tr := newTracker()
		st := realtime(t)
		st.Match.GameState = state
		require.ErrorIs(t, tr.update(st), errDrafting, "state %d", state)
		require.False(t, tr.over)
		require.Zero(t, tr.tl.Len())
	}
	tr := newTracker()
	st := realtime(t)
	st.Match.GameState = 7 // disconnected after the match
	require.NoError(t, tr.update(st))
	require.True(t, tr.over)
}

func TestLatePlayerBringsNoOldKills(t *testing.T) {
	tr := newTracker()
	st := realtime(t)
	st.Teams[0].Players = st.Teams[0].Players[:3]
	require.NoError(t, tr.update(st))
	st = realtime(t)
	st.Match.GameTime += 5
	require.NoError(t, tr.update(st))
	require.Empty(t, tr.tl.Events())
	require.True(t, tr.latest().Players[4].Alive)
}

func TestAbsurdCountsMakeNoEvents(t *testing.T) {
	before, after := pickedPlayers(), pickedPlayers()
	after[0].Kills, after[7].Deaths = 1<<20, 1<<20
	require.Empty(t, killEvents(1, before, after))
}

func TestOddTeamSlotsUseTheListOrder(t *testing.T) {
	slot := func(n steam.Int) *steam.Int { return &n }
	for _, slots := range [][]steam.Int{{128, 129, 130}, {5, 6, 7}, {0, 0, 0}, {1, 2, 5}} {
		var ps []steam.Player
		for i, s := range slots {
			ps = append(ps, steam.Player{HeroID: steam.Int(i + 1), TeamSlot: slot(s)})
		}
		got := byTeamSlot(ps)
		for i := range ps {
			require.NotNil(t, got[i], "%v", slots)
			require.EqualValues(t, i+1, got[i].HeroID, "%v", slots)
		}
	}
	got := byTeamSlot([]steam.Player{{HeroID: 1, TeamSlot: slot(4)}, {HeroID: 2, TeamSlot: slot(1)}})
	require.EqualValues(t, 1, got[4].HeroID)
	require.EqualValues(t, 2, got[1].HeroID)
}

// If Valve reorders the list, a lost tower must not look like a lost ancient.
func TestReorderedBuildingsDoNotEndTheMatch(t *testing.T) {
	tr := newTracker()
	for i := range 3 {
		st := realtime(t)
		st.Match.GameTime += steam.Int(i)
		b := st.Buildings
		b[17], b[3] = steam.Building{Destroyed: true}, b[17]
		require.NoError(t, tr.update(st))
	}
	require.False(t, tr.over)
}

// Whatever is wrong with Steam's answers, the list still has the score.
func TestWatchFallsBackOnUselessAnswers(t *testing.T) {
	for name, body := range map[string]string{
		"not json": "<html>", "renamed teams": `{"match":{"game_time":5},"teams":[{"number":2,"players":[{"heroid":1}]}]}`,
		"server error": "",
	} {
		s := newService(t, "key", func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/live":
				io.WriteString(w, strings.NewReplacer("%TIME%", "90", "%END%", "1", "%PLAYERS%", "").Replace(listEntry))
			case body == "":
				w.WriteHeader(500)
			default:
				io.WriteString(w, body)
			}
		})
		tl := s.Watch(context.Background(), Match{Info: game.Info{MatchID: 7}, ServerSteamID: "5", GameTime: 60}, nil)
		eventually(t, tl.Ended, name)
		require.True(t, tl.Info().Limited, name)
		require.Equal(t, 2, tl.Len(), name)
	}
}

func TestWatchEndsWhenPlayersAreGone(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	s := newService(t, "key", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if calls++; calls == 1 {
			b, _ := os.ReadFile("../client/steam/testdata/realtime.json")
			w.Write(b)
			return
		}
		io.WriteString(w, `{"match":{"game_time":1400},"teams":[{"team_number":2,"players":[]}]}`)
	})
	tl := s.Watch(context.Background(), Match{Info: game.Info{MatchID: matchID}, ServerSteamID: "5"}, nil)
	eventually(t, tl.Ended, "never ended")
	require.Equal(t, 1, tl.Len())
}
