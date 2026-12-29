// Package game is the contract between data sources (replays, live feeds)
// and the UI.
package game

import (
	"math"
	"sort"
	"sync"
)

type Team uint8

const (
	Radiant Team = iota
	Dire
)

// WorldHalf is half the playable map's width in world units.
const WorldHalf = 9000.0

// NormWorld maps centred world coordinates to map coordinates:
// X 0 is west and 1 east, Y 0 is south and 1 north.
func NormWorld(x, y float64) (float64, float64) {
	f := func(v float64) float64 { return math.Max(0, math.Min(1, (v+WorldHalf)/(2*WorldHalf))) }
	return f(x), f(y)
}

// Info describes a match. Team names may be empty.
type Info struct {
	MatchID     int64
	RadiantName string
	DireName    string
	League      string
	Live        bool
	// Limited is set when the source has only score and heroes: no
	// positions and no per-player stats.
	Limited bool
}

// Player is one hero at one moment. Slots 0-4 are Radiant, 5-9 Dire.
type Player struct {
	Slot        int
	Team        Team
	HeroID      int // 0 until picked
	Name        string
	X, Y        float64
	HasPos      bool
	Alive       bool
	Respawn     int // seconds, 0 when alive or unknown
	Level       int
	HP, MaxHP   int // MaxHP 0 means unknown
	MP, MaxMP   int
	Kills       int
	Deaths      int
	Assists     int
	LastHits    int
	Denies      int
	Gold        int // unspent
	NetWorth    int
	GPM, XPM    int
	Items       []string // item keys of the six main slots, "" when empty
	NeutralItem string
}

type BuildingKind uint8

const (
	Tower BuildingKind = iota
	Barracks
	Ancient
)

type Building struct {
	Kind  BuildingKind
	Team  Team
	X, Y  float64
	Alive bool
}

// Snapshot is the match at Time seconds on the game clock; negative before
// the horn. It is immutable once appended to a Timeline.
type Snapshot struct {
	Time         float64
	RadiantScore int
	DireScore    int
	// GoldLead is Radiant's net worth minus Dire's.
	GoldLead  int
	Players   []Player // sorted by Slot
	Buildings []Building
}

type EventKind uint8

const (
	EventKill EventKind = iota
	EventBuilding
	EventRoshan
	EventOther
)

// Event is something for the log and timeline. Slots are -1 when unknown.
type Event struct {
	Time   float64
	Kind   EventKind
	Team   Team // team that benefits
	Killer int
	Victim int
	Text   string // used for every kind but EventKill
}

// Timeline is a recorded match. It is safe for one writer and many readers.
type Timeline struct {
	mu     sync.RWMutex
	info   Info
	snaps  []Snapshot
	events []Event
	ended  bool
}

func NewTimeline(info Info) *Timeline { return &Timeline{info: info} }

func (t *Timeline) Info() Info {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.info
}

func (t *Timeline) SetInfo(i Info) {
	t.mu.Lock()
	t.info = i
	t.mu.Unlock()
}

// Append adds a snapshot, reporting false if it is not newer than the last.
func (t *Timeline) Append(s Snapshot) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if n := len(t.snaps); n > 0 && s.Time <= t.snaps[n-1].Time {
		return false
	}
	t.snaps = append(t.snaps, s)
	return true
}

// AddEvent inserts an event, keeping time order.
func (t *Timeline) AddEvent(e Event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	i := sort.Search(len(t.events), func(i int) bool { return t.events[i].Time > e.Time })
	t.events = append(t.events, Event{})
	copy(t.events[i+1:], t.events[i:])
	t.events[i] = e
}

// End marks the match as finished; no more snapshots will come.
func (t *Timeline) End() {
	t.mu.Lock()
	t.ended = true
	t.mu.Unlock()
}

func (t *Timeline) Ended() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.ended
}

func (t *Timeline) Len() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.snaps)
}

// Range is the first and last recorded time; 0,0 when empty.
func (t *Timeline) Range() (start, end float64) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if len(t.snaps) == 0 {
		return 0, 0
	}
	return t.snaps[0].Time, t.snaps[len(t.snaps)-1].Time
}

// Events returns a copy of all events in time order.
func (t *Timeline) Events() []Event {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return append([]Event(nil), t.events...)
}

// maxRunSpeed bounds a believable move, in map widths per second (about
// 1500 units/s). Faster is a teleport or respawn and is not interpolated.
const maxRunSpeed = 1500 / (2 * WorldHalf)

// At returns the state at time tm, clamped to Range. Hero positions glide
// between snapshots; everything else holds the earlier value. The caller
// may modify the returned Players slice but not Items or Buildings.
func (t *Timeline) At(tm float64) (Snapshot, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	n := len(t.snaps)
	if n == 0 {
		return Snapshot{}, false
	}
	i := sort.Search(n, func(i int) bool { return t.snaps[i].Time > tm }) - 1
	if i < 0 {
		i = 0
	}
	s := t.snaps[i]
	s.Players = append([]Player(nil), s.Players...)
	if i+1 >= n || tm <= s.Time {
		return s, true
	}
	next := t.snaps[i+1]
	dt := next.Time - s.Time
	f := (tm - s.Time) / dt
	for k := range s.Players {
		p := &s.Players[k]
		if k >= len(next.Players) {
			break
		}
		q := next.Players[k]
		if q.Slot != p.Slot || !p.HasPos || !q.HasPos || !p.Alive || !q.Alive {
			continue
		}
		dx, dy := q.X-p.X, q.Y-p.Y
		if math.Hypot(dx, dy) > maxRunSpeed*dt {
			continue
		}
		p.X += dx * f
		p.Y += dy * f
	}
	s.Time = tm
	return s, true
}
