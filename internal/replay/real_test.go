package replay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ronaudinho/drt/internal/game"
	"github.com/ronaudinho/drt/internal/heroes"
)

// These tests need a real replay: set DRT_TEST_REPLAY to its path and,
// to check the numbers, DRT_TEST_MATCH to OpenDota's JSON for that match.

func realReplay(t *testing.T) string {
	t.Helper()
	path := os.Getenv("DRT_TEST_REPLAY")
	if path == "" {
		t.Skip("DRT_TEST_REPLAY not set")
	}
	return path
}

type odMatch struct {
	MatchID      int64  `json:"match_id"`
	Duration     int    `json:"duration"`
	RadiantScore int    `json:"radiant_score"`
	DireScore    int    `json:"dire_score"`
	RadiantName  string `json:"radiant_name"`
	DireName     string `json:"dire_name"`
	Objectives   []struct {
		Type string `json:"type"`
		Time int    `json:"time"`
		Key  any    `json:"key"`  // a string for buildings
		Slot *int   `json:"slot"` // of a killing player
	} `json:"objectives"`
	Players []struct {
		HeroID   int `json:"hero_id"`
		Kills    int `json:"kills"`
		Deaths   int `json:"deaths"`
		Assists  int `json:"assists"`
		LastHits int `json:"last_hits"`
		Denies   int `json:"denies"`
		Level    int `json:"level"`
		NetWorth int `json:"net_worth"`
		Gold     int `json:"gold"`
		GPM      int `json:"gold_per_min"`
		XPM      int `json:"xp_per_min"`
		Item0    int `json:"item_0"`
		Item1    int `json:"item_1"`
		Item2    int `json:"item_2"`
		Item3    int `json:"item_3"`
		Item4    int `json:"item_4"`
		Item5    int `json:"item_5"`
		Neutral  int `json:"item_neutral"`
		KillsLog []struct {
			Time int    `json:"time"`
			Key  string `json:"key"`
		} `json:"kills_log"`
	} `json:"players"`
}

func TestRealReplay(t *testing.T) {
	path := realReplay(t)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start, calls, prev := time.Now(), 0, 0.0
	tl, err := Load(context.Background(), path, func(f float64) {
		if f < prev || f > 1 {
			t.Errorf("progress went from %v to %v", prev, f)
		}
		prev = f
		calls++
	})
	if err != nil {
		t.Fatal(err)
	}
	took := time.Since(start)
	runtime.ReadMemStats(&after)
	peak := after.Sys
	runtime.GC()
	runtime.ReadMemStats(&after)
	from, to := tl.Range()
	t.Logf("%v, %d MB from OS, %d MB kept, %d progress calls, %d snapshots %.1f..%.1f, %d events, %+v",
		took, peak>>20, (after.HeapAlloc-min(before.HeapAlloc, after.HeapAlloc))>>20, calls, tl.Len(), from, to, len(tl.Events()), tl.Info())
	if prev != 1 || calls > 300 {
		t.Errorf("progress ended at %v after %d calls", prev, calls)
	}
	if !tl.Ended() {
		t.Error("timeline not ended")
	}

	known := map[string]bool{}
	for id := 0; id < 10000; id++ {
		known[heroes.ItemKey(id)] = true
	}
	last, _ := tl.At(to)
	deaths := 0
	for _, p := range last.Players {
		deaths += p.Deaths
	}
	clamped, resp := 0, 0
	lo, hi := math.Inf(1), math.Inf(-1)
	for tm := from; tm <= to; tm += .5 {
		s, _ := tl.At(tm)
		if len(s.Players) != 10 {
			t.Fatalf("%d players at %v", len(s.Players), tm)
		}
		for _, p := range s.Players {
			if p.HeroID == 0 || !p.HasPos || p.MaxHP == 0 || p.Name == "" {
				t.Fatalf("incomplete player at %v: %+v", tm, p)
			}
			if p.X == 0 || p.X == 1 || p.Y == 0 || p.Y == 1 {
				clamped++
			}
			lo, hi = min(lo, p.X, p.Y), max(hi, p.X, p.Y)
			resp = max(resp, p.Respawn)
			if p.Alive != (p.HP > 0) && !p.Alive {
				t.Fatalf("dead with health at %v: %+v", tm, p)
			}
			for _, it := range append(slices.Clone(p.Items), p.NeutralItem) {
				if it != "" && !known[it] {
					t.Errorf("unknown item %q", it)
				}
			}
		}
	}
	world := func(v float64) float64 { return (v*2 - 1) * game.WorldHalf }
	t.Logf("heroes were within %.0f..%.0f, %d positions at the edge, longest respawn %d", world(lo), world(hi), clamped, resp)
	if len(last.Buildings) < 30 {
		t.Errorf("%d buildings", len(last.Buildings))
	}
	kills, falls := 0, 0
	for _, e := range tl.Events() {
		switch e.Kind {
		case game.EventKill:
			kills++
		case game.EventBuilding:
			falls++
		}
		if e.Kind != game.EventKill {
			t.Logf("%6.1f team %d killer %d %s", e.Time, e.Team, e.Killer, e.Text)
		}
	}
	// The events must add up to the scoreboard.
	var by, of [10]int
	for _, e := range tl.Events() {
		if e.Kind == game.EventKill {
			of[e.Victim]++
			if e.Killer >= 0 {
				by[e.Killer]++
			}
		}
	}
	for i, p := range last.Players {
		if p.Slot != i || by[i] != p.Kills || of[i] != p.Deaths {
			t.Errorf("slot %d: events say %d kills and %d deaths, scoreboard %d and %d", p.Slot, by[i], of[i], p.Kills, p.Deaths)
		}
	}
	if from > -45 {
		t.Errorf("starts at %v, want well before the horn", from)
	}
	if kills != deaths {
		t.Errorf("%d kill events for %d deaths", kills, deaths)
	}
	dead := 0
	for _, b := range last.Buildings {
		if !b.Alive {
			dead++
		}
	}
	if dead != falls {
		t.Errorf("%d buildings down, %d events", dead, falls)
	}
	checkMatch(t, tl, last)
}

func checkMatch(t *testing.T, tl *game.Timeline, last game.Snapshot) {
	raw, err := os.ReadFile(os.Getenv("DRT_TEST_MATCH"))
	if err != nil {
		t.Logf("no match data, numbers not checked: %v", err)
		return
	}
	var m odMatch
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	info := tl.Info()
	if info.MatchID != m.MatchID || info.RadiantName != m.RadiantName || info.DireName != m.DireName {
		t.Errorf("info %+v, want %d %q %q", info, m.MatchID, m.RadiantName, m.DireName)
	}
	if math.Abs(last.Time-float64(m.Duration)) > 2 {
		t.Errorf("duration %v, want %d", last.Time, m.Duration)
	}
	if last.RadiantScore != m.RadiantScore || last.DireScore != m.DireScore {
		t.Errorf("score %d-%d, want %d-%d", last.RadiantScore, last.DireScore, m.RadiantScore, m.DireScore)
	}
	for _, o := range m.Objectives {
		if o.Type != "building_kill" {
			continue
		}
		key, _ := o.Key.(string)
		if !slices.ContainsFunc(tl.Events(), func(e game.Event) bool {
			text := ""
			for _, k := range []game.BuildingKind{game.Tower, game.Barracks, game.Ancient} {
				for _, team := range []game.Team{game.Radiant, game.Dire} {
					if strings.Contains(key, "badguys") != (team == game.Dire) {
						continue
					}
					// OpenDota does not say which of the two tier 4 towers fell.
					if want := buildingText(k, team, key); want == e.Text || strings.HasSuffix(key, "tower4") && strings.HasSuffix(e.Text, " tier 4 tower destroyed") && e.Team != team {
						text = e.Text
					}
				}
			}
			return e.Kind == game.EventBuilding && text != "" &&
				(e.Killer < 0 || o.Slot != nil && *o.Slot == e.Killer) && math.Abs(e.Time-float64(o.Time)) < 2
		}) {
			t.Errorf("fall of %s at %d missing", key, o.Time)
		}
	}
	near := func(a, b int, frac, abs float64) bool {
		return math.Abs(float64(a-b)) <= math.Max(abs, frac*float64(b))
	}
	for i, p := range last.Players {
		w := m.Players[i]
		if p.HeroID != w.HeroID {
			t.Errorf("slot %d: hero %d, want %d", i, p.HeroID, w.HeroID)
		}
		got := [6]int{p.Kills, p.Deaths, p.Assists, p.LastHits, p.Denies, p.Level}
		want := [6]int{w.Kills, w.Deaths, w.Assists, w.LastHits, w.Denies, w.Level}
		if got != want {
			t.Errorf("slot %d: K/D/A/LH/DN/level %v, want %v", i, got, want)
		}
		if !near(p.NetWorth, w.NetWorth, .03, 150) || !near(p.Gold, w.Gold, .03, 150) ||
			!near(p.GPM, w.GPM, .03, 5) ||
			// The replay stops counting at level 30, the web API does not.
			!(near(p.XPM, w.XPM, .03, 5) || p.Level == 30 && p.XPM < w.XPM) {
			t.Errorf("slot %d: NW/gold/GPM/XPM %d %d %d %d, want %d %d %d %d", i,
				p.NetWorth, p.Gold, p.GPM, p.XPM, w.NetWorth, w.Gold, w.GPM, w.XPM)
		}
		var items []string
		for _, id := range []int{w.Item0, w.Item1, w.Item2, w.Item3, w.Item4, w.Item5} {
			items = append(items, heroes.ItemKey(id))
		}
		have := slices.Clone(p.Items)
		slices.Sort(items)
		slices.Sort(have)
		if !slices.Equal(items, have) || p.NeutralItem != heroes.ItemKey(w.Neutral) {
			t.Errorf("slot %d: items %v + %q, want %v + %q", i, have, p.NeutralItem, items, heroes.ItemKey(w.Neutral))
		}
		for _, k := range w.KillsLog {
			h, _ := heroes.ByKey(k.Key)
			if !slices.ContainsFunc(tl.Events(), func(e game.Event) bool {
				// A deny is in the log too, but nobody's kill.
				killer := i
				if e.Victim >= 0 && e.Victim/5 == i/5 {
					killer = -1
				}
				return e.Kind == game.EventKill && e.Killer == killer && last.Players[e.Victim].HeroID == h.ID &&
					math.Abs(e.Time-float64(k.Time)) < 2
			}) {
				t.Errorf("slot %d: kill of %s at %d missing", i, k.Key, k.Time)
			}
		}
	}
}

// The same replay, cut and damaged half-way, still gives half a match.
func TestRealReplayDamaged(t *testing.T) {
	raw, err := os.ReadFile(realReplay(t))
	if err != nil {
		t.Fatal(err)
	}
	broken := bytes.Clone(raw)
	for i := len(raw) / 2; i < len(raw)/2+1000; i++ {
		broken[i] ^= 0x55
	}
	for name, b := range map[string][]byte{"cut": raw[:len(raw)/2], "damaged": broken} {
		path := filepath.Join(t.TempDir(), filepath.Base(os.Getenv("DRT_TEST_REPLAY")))
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
		tl, err := Load(context.Background(), path, nil)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		evs := tl.Events()
		_, end := tl.Range()
		e := evs[len(evs)-1]
		if tl.Len() < 100 || !tl.Ended() || e.Kind != game.EventOther || e.Time != end {
			t.Errorf("%s: %d snapshots, last event %+v", name, tl.Len(), e)
		}
		t.Logf("%s: ends at %.0f, info %+v", name, end, tl.Info())
	}
}

func TestRealReplayUncompressed(t *testing.T) {
	f, err := os.Open(realReplay(t))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, done, err := openDemo(f, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	path := filepath.Join(t.TempDir(), "raw.dem")
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(out, r)
	out.Close()
	if err != nil {
		t.Fatal(err)
	}
	if tl, err := Load(context.Background(), path, nil); err != nil || tl.Len() < 1000 {
		t.Errorf("raw .dem: %v", err)
	}
}

func TestRealReplayCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var at time.Time
	tl, err := Load(ctx, realReplay(t), func(f float64) {
		if f > .3 && at.IsZero() {
			at = time.Now()
			cancel()
		}
	})
	if tl != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, %v", tl, err)
	}
	if d := time.Since(at); d > 500*time.Millisecond {
		t.Errorf("stopped after %v", d)
	}
}
