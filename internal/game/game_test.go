package game

import (
	"math"
	"testing"
)

func snap(tm, x float64, alive bool) Snapshot {
	return Snapshot{Time: tm, Players: []Player{{X: x, HasPos: true, Alive: alive}}}
}

func TestAt(t *testing.T) {
	tl := NewTimeline(Info{})
	if _, ok := tl.At(0); ok {
		t.Fatal("empty timeline should report false")
	}
	tl.Append(snap(0, 0, true))
	tl.Append(snap(1, .05, true)) // walk
	tl.Append(snap(2, .9, true))  // teleport
	tl.Append(snap(3, .91, false))
	if tl.Append(snap(3, 0, true)) || tl.Append(snap(1, 0, true)) {
		t.Fatal("stale snapshots must be refused")
	}
	for _, c := range []struct{ at, want float64 }{{-5, 0}, {.5, .025}, {1.5, .05}, {2, .9}, {2.5, .9}, {99, .91}} {
		s, _ := tl.At(c.at)
		if math.Abs(s.Players[0].X-c.want) > 1e-9 {
			t.Errorf("At(%v) X = %v, want %v", c.at, s.Players[0].X, c.want)
		}
	}
	s, _ := tl.At(0)
	s.Players[0].X = 42
	if s, _ = tl.At(0); s.Players[0].X != 0 {
		t.Error("At must return a copy")
	}
}

func TestEventsSorted(t *testing.T) {
	tl := NewTimeline(Info{})
	for _, x := range []float64{3, 1, 2} {
		tl.AddEvent(Event{Time: x})
	}
	for i, e := range tl.Events() {
		if e.Time != float64(i+1) {
			t.Fatal(tl.Events())
		}
	}
}
