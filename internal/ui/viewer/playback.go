package viewer

import (
	"fmt"
	"math"
	"sort"
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ronaudinho/drt/internal/game"
)

const (
	frame = 100 * time.Millisecond
	// maxStep bounds one frame, so a suspended laptop does not skip ahead.
	maxStep = time.Second
	// killLead is how long before a kill a jump lands.
	killLead = 5.0
	// jumpWindow is how soon a second press counts as repeating a jump.
	jumpWindow = 2 * time.Second
	// eventsEvery is how often a growing timeline's events are fetched.
	eventsEvery = time.Second
	// snapError is how far off the live target is not worth easing.
	snapError = 60.0
)

var speeds = []float64{0.5, 1, 2, 4, 8, 16}

const normalSpeed = 1 // index into speeds

var lastID atomic.Int64

// nextID is unique in the process, so ticks of a closed match can never
// drive a newly opened one.
func nextID() int64 { return lastID.Add(1) }

type tickMsg struct{ id int64 }

// playback owns the playhead. Times are game seconds unless noted.
type playback struct {
	tl  *game.Timeline
	now func() time.Time

	started    bool // some data has arrived
	pos        float64
	furthest   float64 // latest pos ever reached; what lies ahead is a spoiler
	start, end float64
	playing    bool
	held       bool // stands still while covered, whatever playing says
	speed      int  // index into speeds
	// tickID is the one tick being waited for, 0 for none. Each tick has
	// its own id, so a duplicate or stale one is ignored.
	tickID int64
	last   time.Time // when pos last advanced

	following bool // live: stay just behind the newest data
	arrived   time.Time
	gaps      []float64 // latest gaps between updates
	target    float64   // where a following playhead belongs

	// events is a copy, because asking the timeline copies the whole list.
	events      []game.Event
	eventsAt    time.Time
	eventsFinal bool

	jumpAt time.Time // latest kill jump
	jumpTo float64
}

func newPlayback(tl *game.Timeline, now func() time.Time) playback {
	p := playback{tl: tl, now: now, playing: true, speed: normalSpeed}
	p.observe()
	p.schedule()
	return p
}

// live reports whether more data is expected on a live match.
func (p *playback) live() bool { return p.tl.Info().Live && !p.tl.Ended() }

func (p *playback) atEnd() bool { return p.started && !p.live() && p.pos >= p.end }

// schedule starts a tick when one is needed and none is pending.
func (p *playback) schedule() tea.Cmd {
	// At the end of finished data there is nothing left to animate, but
	// playing stays set so that seeking back carries on.
	finished := p.tl.Ended() && (!p.started || p.pos >= p.end)
	if !p.playing || p.held || finished {
		p.tickID = 0
		return nil
	}
	if p.tickID != 0 {
		return nil
	}
	p.tickID, p.last = nextID(), p.now()
	return p.tick()
}

func (p *playback) tick() tea.Cmd {
	if p.tickID == 0 {
		return nil
	}
	id := p.tickID
	return tea.Tick(frame, func(time.Time) tea.Msg { return tickMsg{id} })
}

func (p *playback) refreshEvents() {
	now := p.now()
	if p.eventsFinal || !p.eventsAt.IsZero() && now.Sub(p.eventsAt) < eventsEvery {
		return
	}
	// Ask first: events added in between would otherwise be missed for good.
	p.eventsFinal = p.tl.Ended()
	p.events, p.eventsAt = p.tl.Events(), now
}

// observe takes in what the data source has added.
func (p *playback) observe() {
	p.refreshEvents()
	if p.tl.Len() == 0 {
		return
	}
	now, live := p.now(), p.live()
	start, end := p.tl.Range()
	p.start = start
	first := !p.started
	if first {
		p.started, p.arrived, p.end = true, now, end
		p.pos, p.furthest, p.following = start, start, live
	} else if end > p.end {
		p.gaps = append(p.gaps[max(0, len(p.gaps)-7):len(p.gaps):len(p.gaps)], end-p.end)
		p.arrived, p.end = now, end
	}
	if !live {
		p.following = false
		p.target = p.end
		return
	}
	// The target runs on between updates, so it moves smoothly rather than
	// in steps, but never past the newest data.
	delay := p.delay()
	age := math.Max(0, now.Sub(p.arrived).Seconds())
	p.target = math.Max(start, p.end+math.Min(age, delay)-delay)
	if first {
		p.pos = p.target
		p.reach()
	}
}

// delay is how far to trail the newest data so that the next update
// normally arrives before the playhead runs out.
func (p *playback) delay() float64 {
	if p.tl.Info().Limited {
		return 0 // nothing moves, so just show the latest
	}
	if len(p.gaps) == 0 {
		return 4
	}
	// The median ignores a one-off stall.
	g := append([]float64(nil), p.gaps...)
	sort.Float64s(g)
	return math.Max(1, math.Min(20, 1.2*g[len(g)/2]))
}

// advance moves the playhead by the real time since the last frame.
func (p *playback) advance() {
	now := p.now()
	step := min(max(now.Sub(p.last), 0), maxStep).Seconds()
	p.last = now
	if !p.started || !p.playing {
		return
	}
	defer p.reach()
	if !p.following {
		p.pos = math.Min(p.end, p.pos+step*speeds[p.speed])
		if p.live() && p.speed >= normalSpeed && p.pos >= p.target {
			p.following, p.speed = true, normalSpeed // caught up
		}
		return
	}
	off := p.target - p.pos
	if math.Abs(off) > snapError || p.tl.Info().Limited {
		p.pos = p.target
		return
	}
	// Run a little fast or slow to meet the target instead of jumping.
	rate := 1 + math.Max(-0.5, math.Min(3, off/2))
	p.pos = math.Max(p.start, math.Min(p.end, p.pos+step*rate))
}

func (p *playback) reach() { p.furthest = math.Max(p.furthest, p.pos) }

// seen is the events the user may know about.
func (p *playback) seen() []game.Event {
	return p.events[:sort.Search(len(p.events), func(i int) bool { return p.events[i].Time > p.furthest })]
}

func (p *playback) toggle() {
	switch {
	case !p.started:
	case p.atEnd():
		p.pos, p.playing = p.start, true
	default:
		p.playing = !p.playing
		// Resuming live goes on from here; End returns to live.
		if p.live() {
			p.following = p.playing && p.target-p.pos < 2
		}
	}
}

func (p *playback) seek(t float64) {
	if !p.started {
		return
	}
	p.pos = math.Max(p.start, math.Min(p.end, t))
	p.following = false
	p.jumpAt = time.Time{} // the next kill jump starts from here
	defer p.reach()
	if p.live() && p.pos >= p.target {
		p.pos, p.following = p.target, p.playing
		p.speed = normalSpeed
	}
}

// toEnd goes to the end, which for a live match means following it.
func (p *playback) toEnd() {
	if p.live() {
		p.playing = true
	}
	p.seek(p.end)
}

func (p *playback) changeSpeed(by int) {
	if p.following && by > 0 {
		return // cannot outrun live
	}
	p.speed = max(0, min(len(speeds)-1, p.speed+by))
	if p.speed < normalSpeed {
		p.following = false
	}
}

// killLanding is where a jump to e goes.
func (p *playback) killLanding(e game.Event) float64 {
	return math.Max(p.start, e.Time-killLead)
}

func (p *playback) nextKill() bool {
	for _, e := range p.events {
		if e.Kind == game.EventKill && e.Time <= p.end && p.killLanding(e) > p.pos {
			p.jump(p.killLanding(e))
			return true
		}
	}
	return false
}

// previousKill goes to the latest kill that has already happened, so it can
// be watched again. While waiting for a kill it goes to the one before.
func (p *playback) previousKill() bool {
	from := p.pos
	// At high speed the kill passes within a blink; a quick second press
	// still means the one before.
	if !p.jumpAt.IsZero() && p.now().Sub(p.jumpAt) < jumpWindow {
		from = math.Min(from, p.jumpTo)
	}
	for i := len(p.events) - 1; i >= 0; i-- {
		if e := p.events[i]; e.Kind == game.EventKill && e.Time < from {
			p.jump(p.killLanding(e))
			return true
		}
	}
	return false
}

func (p *playback) jump(t float64) {
	p.seek(t)
	p.jumpAt, p.jumpTo = p.now(), p.pos
}

// status describes the playhead for the header.
func (p *playback) status() string {
	live := p.live()
	speed := fmt.Sprintf("%gx", speeds[p.speed])
	behind := ""
	if d := p.target - p.pos; !p.following && d >= 1 {
		behind = "-" + clock(d)
	}
	switch {
	case !p.started:
		return ""
	case p.tl.Info().Live && !live:
		switch {
		case p.pos >= p.end || behind == "":
			return "ended"
		case !p.playing:
			return "ended, paused " + behind
		}
		return "ended, " + behind + " " + speed
	case live && !p.playing:
		return join("paused", behind)
	case live && p.following:
		// Frames keep coming while live, so this counts on by itself.
		if d := p.now().Sub(p.arrived); d.Seconds() > math.Max(20, 4*p.delay()) {
			return "LIVE, updated " + ago(d)
		}
		return "LIVE"
	case live:
		return join(behind, speed)
	case p.atEnd():
		return "end"
	case !p.playing:
		return "paused " + speed
	}
	return "playing " + speed
}

func join(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	return a + " " + b
}

func ago(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	}
	return fmt.Sprintf("%dm ago", int(d.Minutes()))
}

func clock(sec float64) string {
	s := int(math.Round(sec))
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
