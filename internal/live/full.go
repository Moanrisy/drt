package live

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/ronaudinho/drt/internal/client/steam"
	"github.com/ronaudinho/drt/internal/game"
	"github.com/ronaudinho/drt/internal/heroes"
)

var errDrafting = errors.New("heroes are being picked, waiting for the match to start")

const (
	// Steam answers "no such match" now and then for a running one, so
	// several in a row are needed to believe it. With backoff: over a minute.
	goneLimit = 5
	// A clock that stands still this long is a dead server, not a pause.
	frozenLimit = 30 * time.Minute
	// With nothing on screen yet, the list is better than waiting any longer.
	uselessLimit = 4
	// More kills or deaths than this between two updates are bad data.
	maxGained = 50
)

// watchSteam follows m with full stats. It reports true when Steam cannot
// serve this match at all and the caller should fall back to the list.
func (s *Service) watchSteam(ctx context.Context, m Match, tl *game.Timeline, onStatus func(error)) (fallback bool) {
	t := &tracker{tl: tl, matchID: m.Info.MatchID, lastNews: time.Now()}
	failures, gone := 0, 0
	for {
		st, err := s.steam.GetRealtimeStats(ctx, m.ServerSteamID)
		if ctx.Err() != nil {
			return false
		}
		if err == nil {
			err = t.update(st)
		}
		switch {
		case errors.Is(err, steam.ErrUnavailable):
			gone++
		case err == nil || errors.Is(err, errDrafting):
			gone = 0
		}
		onStatus(err)

		limit := goneLimit
		if tl.Len() == 0 {
			limit = 3 // nothing on screen yet, so do not hesitate
		}
		if t.over || gone >= limit {
			if tl.Len() == 0 {
				return true
			}
			tl.End()
			return false
		}
		if errors.Is(err, steam.ErrBadKey) && tl.Len() == 0 {
			return true
		}
		if err == nil || errors.Is(err, errDrafting) {
			failures = 0
		} else {
			failures++
			if errors.Is(err, steam.ErrThrottled) || errors.Is(err, steam.ErrBadKey) {
				failures = max(failures, 3)
			}
		}
		if tl.Len() == 0 && failures >= uselessLimit {
			return true
		}
		if !wait(ctx, s.backoff(s.steamEvery, failures)) {
			return false
		}
	}
}

// tracker turns successive Steam responses into snapshots and events.
type tracker struct {
	tl          *game.Timeline
	matchID     int64
	last        game.Snapshot
	started     bool // last is valid
	lastNews    time.Time
	deaths      [10]death
	buildings   []building
	ancientDown int  // updates in a row
	over        bool // no more will come
}

// death remembers where and when a hero died, zero when alive.
type death struct {
	dead       bool
	at         float64
	x, y       float64
	hasPos     bool
	maxRespawn float64
}

// update takes in one response. An error means it held nothing usable; the
// last state then stays.
func (t *tracker) update(st *steam.Stats) error {
	if id := st.Match.ID(); id != 0 && t.matchID != 0 && id != t.matchID {
		t.over = true // the server has moved on to another match
		return steam.ErrUnavailable
	}
	state := st.Match.GameState
	ended := state == steam.StatePostGame || state == steam.StateDisconnect
	if state != 0 && state != steam.StatePreGame && state != steam.StateInProgress && !ended {
		// The clock here is unrelated to the match clock: adding a snapshot
		// now could make all of the pre-game look like the past.
		t.over = time.Since(t.lastNews) > frozenLimit
		return errDrafting
	}
	players, ok := t.players(st)
	if !ok {
		return steam.ErrUnavailable
	}
	if t.ancientFallen(st) {
		t.ancientDown++
	} else {
		t.ancientDown = 0
	}
	// Twice, so that one odd response cannot end the match.
	defer func() {
		if ended || t.ancientDown >= 2 || time.Since(t.lastNews) > frozenLimit {
			t.over = true
		}
	}()

	now := float64(st.Match.GameTime)
	if t.started && now <= t.last.Time {
		return nil // paused, repeated or out of order
	}
	t.lastNews = time.Now()
	t.trackDeaths(now, players)
	buildings, fallen := t.updateBuildings(st)

	s := game.Snapshot{Time: now, Players: players, Buildings: buildings}
	s.RadiantScore, s.DireScore = t.last.RadiantScore, t.last.DireScore
	var worth [2]int
	for _, team := range st.Teams {
		switch team.Number {
		case steam.TeamRadiant:
			s.RadiantScore, worth[0] = int(team.Score), int(team.NetWorth)
		case steam.TeamDire:
			s.DireScore, worth[1] = int(team.Score), int(team.NetWorth)
		}
	}
	if worth[0] == 0 || worth[1] == 0 { // not in older responses
		worth = [2]int{}
		for _, p := range players {
			worth[p.Team] += p.NetWorth
		}
	}
	s.GoldLead = worth[0] - worth[1]
	if g := st.Graph.Gold; worth == [2]int{} && len(g) > 0 {
		s.GoldLead = int(g[len(g)-1])
	}

	if !t.tl.Append(s) {
		return nil
	}
	if t.started {
		for _, e := range killEvents(now, t.last.Players, players) {
			t.tl.AddEvent(e)
		}
		for _, e := range fallenEvents(now, fallen) {
			t.tl.AddEvent(e)
		}
	}
	t.last, t.started = s, true
	t.updateInfo(st)
	return nil
}

func (t *tracker) updateInfo(st *steam.Stats) {
	info := t.tl.Info()
	old := info
	for _, team := range st.Teams {
		if team.Name == "" {
			continue
		}
		switch team.Number {
		case steam.TeamRadiant:
			info.RadiantName = team.Name
		case steam.TeamDire:
			info.DireName = team.Name
		}
	}
	if info != old {
		t.tl.SetInfo(info)
	}
}

// players returns ten players by slot. Whoever is missing from the response
// keeps their last known state. ok is false if nobody is there.
func (t *tracker) players(st *steam.Stats) (out []game.Player, ok bool) {
	out = blankPlayers()
	if t.started {
		copy(out, t.last.Players)
	}
	proj := project(st.Buildings)
	for _, team := range st.Teams {
		base := 0
		switch team.Number {
		case steam.TeamRadiant:
		case steam.TeamDire:
			base = 5
		default:
			continue
		}
		for in, p := range byTeamSlot(team.Players) {
			if p == nil {
				continue
			}
			old := &out[base+in]
			if p.HeroID == 0 && old.HeroID != 0 {
				continue // a gap in the data: heroes do not get unpicked
			}
			ok = true
			*old = convert(base+in, p, proj)
		}
	}
	return out, ok
}

// byTeamSlot orders one team's players. Older responses have no team_slot
// but list players in order, so that is used when the slots make no sense.
func byTeamSlot(ps []steam.Player) (out [5]*steam.Player) {
	for i := range ps {
		in := ps[i].TeamSlot
		if in == nil || *in < 0 || *in > 4 || out[*in] != nil {
			out = [5]*steam.Player{}
			for j := range min(len(ps), 5) {
				out[j] = &ps[j]
			}
			return out
		}
		out[*in] = &ps[i]
	}
	return out
}

func convert(slot int, p *steam.Player, proj projection) game.Player {
	g := game.Player{
		Slot: slot, Team: game.Team(slot / 5), HeroID: int(p.HeroID), Name: p.Name, Alive: true,
		Level: int(p.Level), Kills: int(p.Kills), Deaths: int(p.Deaths), Assists: int(p.Assists),
		LastHits: int(p.LastHits), Denies: int(p.Denies), Gold: int(p.Gold), NetWorth: int(p.NetWorth),
		Items: make([]string, 6),
	}
	// Exactly 0,0 is what a missing position looks like.
	if g.HeroID != 0 && (p.X != 0 || p.Y != 0) {
		g.X, g.Y = proj.toMap(p.X, p.Y)
		g.HasPos = true
	}
	for i := range min(6, len(p.Items)) {
		g.Items[i] = heroes.ItemKey(int(p.Items[i]))
	}
	return g
}

// projection turns Steam's coordinates into world units. Steam's x runs east
// and y north from about the centre of the map.
type projection struct{ xScale, xShift, yScale, yShift float64 }

// known fits every building of a live response of December 2026 to within a
// few units. In recordings from 2016 and 2019 both scales were 16576.
var known = projection{xScale: 20416, yScale: 20928, yShift: -256}

// project measures the projection from the ancients when both are listed, as
// Valve changes it when it resizes the map, and otherwise uses the known one.
func project(bs []steam.Building) projection {
	var pos [2]*steam.Building
	for i, b := range bs {
		if b.Type == steam.TypeAncient && (b.Team == steam.TeamRadiant || b.Team == steam.TeamDire) {
			pos[b.Team-steam.TeamRadiant] = &bs[i]
		}
	}
	if pos[0] == nil || pos[1] == nil {
		return known
	}
	r, d := layout[17], layout[35]
	dx, dy := pos[1].X-pos[0].X, pos[1].Y-pos[0].Y
	if dx < .01 || dy < .01 { // Dire is always to the north-east
		return known
	}
	p := projection{xScale: (d.x - r.x) / dx, yScale: (d.y - r.y) / dy}
	p.xShift, p.yShift = r.x-pos[0].X*p.xScale, r.y-pos[0].Y*p.yScale
	return p
}

func (p projection) world(x, y float64) (float64, float64) {
	return x*p.xScale + p.xShift, y*p.yScale + p.yShift
}

// toMap returns map coordinates, 0 to 1.
func (p projection) toMap(x, y float64) (float64, float64) { return game.NormWorld(p.world(x, y)) }

// trackDeaths fills in Alive. Steam does not say who is dead, but the death
// count does: a hero whose count rose stays dead until it moves (it respawns
// or buys back at the fountain) or has surely respawned. Respawn times stay
// unknown.
func (t *tracker) trackDeaths(now float64, players []game.Player) {
	for i := range players {
		p, d := &players[i], &t.deaths[i]
		if t.started && t.last.Players[i].HeroID != 0 && p.Deaths > t.last.Players[i].Deaths {
			*d = death{dead: true, at: now, x: p.X, y: p.Y, hasPos: p.HasPos,
				// A little over the real time at every level.
				maxRespawn: float64(min(100, 10+4*p.Level))}
		} else if d.dead {
			moved := d.hasPos && p.HasPos && math.Hypot(p.X-d.x, p.Y-d.y) > 0.01
			if moved || now-d.at > d.maxRespawn {
				*d = death{}
			}
		}
		p.Alive = !d.dead
	}
}

// killEvents compares the counts of two snapshots.
func killEvents(now float64, before, after []game.Player) []game.Event {
	var out []game.Event
	for _, winner := range []game.Team{game.Radiant, game.Dire} {
		var killers, victims []int // slots, once per kill or death
		sameKiller, sameVictim := true, true
		for i := range after {
			if before[i].HeroID == 0 { // was missing: these counts are not news
				continue
			}
			if after[i].Kills-before[i].Kills > maxGained || after[i].Deaths-before[i].Deaths > maxGained {
				continue
			}
			if after[i].Team == winner {
				for n := before[i].Kills; n < after[i].Kills; n++ {
					sameKiller = sameKiller && (len(killers) == 0 || killers[0] == i)
					killers = append(killers, i)
				}
			} else {
				for n := before[i].Deaths; n < after[i].Deaths; n++ {
					sameVictim = sameVictim && (len(victims) == 0 || victims[0] == i)
					victims = append(victims, i)
				}
			}
		}
		// Who killed whom is certain only if there is a single killer or a
		// single victim, and no death by creeps or towers in between.
		paired := len(killers) == len(victims) && (sameKiller || sameVictim)
		for i := range max(len(killers), len(victims)) {
			e := game.Event{Time: now, Kind: game.EventKill, Team: winner, Killer: -1, Victim: -1}
			if i < len(victims) {
				e.Victim = victims[i]
			}
			if i < len(killers) && (paired || len(victims) == 0) {
				e.Killer = killers[i]
			}
			out = append(out, e)
		}
	}
	return out
}
