package live

import (
	"fmt"

	"github.com/ronaudinho/drt/internal/client/steam"
	"github.com/ronaudinho/drt/internal/game"
)

// building is one entry of Steam's list, with what is known about it.
type building struct {
	known      bool
	team       steam.Int
	kind       steam.Int
	lane, tier steam.Int
	x, y       float64 // world units
	alive      bool
}

// layout is the order of Steam's list. Fallen buildings arrive blank, so
// their place in it is all that identifies them. The order was worked out
// from two recorded responses, the positions from a replay of December 2026.
var layout = [36]building{
	{true, 2, 0, 1, 1, -6336, 1856, true}, {true, 2, 0, 1, 2, -6501, -872, true}, {true, 2, 0, 1, 3, -6592, -3408, true},
	{true, 2, 0, 2, 1, -1234, -1232, true}, {true, 2, 0, 2, 2, -3008, -2744, true}, {true, 2, 0, 2, 3, -4640, -4144, true},
	{true, 2, 0, 3, 1, 4860, -6379, true}, {true, 2, 0, 3, 2, -360, -6256, true}, {true, 2, 0, 3, 3, -3952, -6112, true},
	{true, 2, 0, 2, 4, -5712, -4864, true}, {true, 2, 0, 2, 4, -5392, -5192, true},
	{true, 2, 1, 1, 1, -6336, -3758, true}, {true, 2, 1, 1, 1, -6844, -3759, true},
	{true, 2, 1, 2, 1, -4672, -4552, true}, {true, 2, 1, 2, 1, -5060, -4199, true},
	{true, 2, 1, 3, 1, -4280, -6360, true}, {true, 2, 1, 3, 1, -4279, -5853, true},
	{true, 2, 2, 0, 0, -5920, -5352, true},

	{true, 3, 0, 1, 1, -5275, 6036, true}, {true, 3, 0, 1, 2, -128, 6016, true}, {true, 3, 0, 1, 3, 3552, 5776, true},
	{true, 3, 0, 2, 1, 832, 848, true}, {true, 3, 0, 2, 2, 2704, 2272, true}, {true, 3, 0, 2, 3, 4272, 3759, true},
	{true, 3, 0, 3, 1, 6269, -2240, true}, {true, 3, 0, 3, 2, 6400, 384, true}, {true, 3, 0, 3, 3, 6336, 3032, true},
	{true, 3, 0, 2, 4, 4944, 4776, true}, {true, 3, 0, 2, 4, 5280, 4432, true},
	{true, 3, 1, 1, 1, 3898, 5496, true}, {true, 3, 1, 1, 1, 3894, 6025, true},
	{true, 3, 1, 2, 1, 4702, 3824, true}, {true, 3, 1, 2, 1, 4336, 4183, true},
	{true, 3, 1, 3, 1, 6592, 3392, true}, {true, 3, 1, 3, 1, 6064, 3376, true},
	{true, 3, 2, 0, 0, 5528, 5000, true},
}

// blankList reports whether the list says nothing, as before the match.
func blankList(bs []steam.Building) bool {
	for _, b := range bs {
		if b.Team != 0 {
			return false
		}
	}
	return true
}

// updateBuildings merges the response into what is known. It returns the
// new state and the buildings that fell since the last update.
func (t *tracker) updateBuildings(st *steam.Stats) (out []game.Building, fallen []building) {
	list := st.Buildings
	if blankList(list) {
		return t.last.Buildings, nil
	}
	fresh := len(list) != len(t.buildings)
	if fresh {
		t.buildings = make([]building, len(list))
		if len(list) == len(layout) {
			copy(t.buildings, layout[:])
		}
	}
	proj := project(list)
	for i, b := range list {
		k := &t.buildings[i]
		was := k.known && k.alive
		if b.Team == steam.TeamRadiant || b.Team == steam.TeamDire {
			x, y := proj.world(b.X, b.Y)
			*k = building{true, b.Team, b.Type, b.Lane, b.Tier, x, y, true}
		}
		k.alive = !b.Destroyed
		if was && !k.alive && !fresh {
			fallen = append(fallen, *k)
		}
		if k.known {
			g := game.Building{Kind: k.gameKind(), Team: k.gameTeam(), Alive: k.alive}
			g.X, g.Y = game.NormWorld(k.x, k.y)
			out = append(out, g)
		}
	}
	return out, fallen
}

// ancientFallen relies on the known layout, as a fallen ancient is blank. An
// ancient that stands elsewhere in the list means the layout has changed.
func (t *tracker) ancientFallen(st *steam.Stats) bool {
	bs := st.Buildings
	if len(bs) != len(layout) || blankList(bs) {
		return false
	}
	standing := map[steam.Int]bool{}
	for _, b := range bs {
		if b.Type == steam.TypeAncient && !b.Destroyed {
			standing[b.Team] = true
		}
	}
	return bs[17].Destroyed && !standing[steam.TeamRadiant] || bs[35].Destroyed && !standing[steam.TeamDire]
}

func (b building) gameTeam() game.Team {
	if b.team == steam.TeamDire {
		return game.Dire
	}
	return game.Radiant
}

func (b building) gameKind() game.BuildingKind {
	switch b.kind {
	case steam.TypeBarracks:
		return game.Barracks
	case steam.TypeAncient:
		return game.Ancient
	}
	return game.Tower
}

func (b building) String() string {
	team := "Radiant"
	if b.gameTeam() == game.Dire {
		team = "Dire"
	}
	lane := map[steam.Int]string{1: "top ", 2: "mid ", 3: "bottom "}[b.lane]
	switch b.gameKind() {
	case game.Ancient:
		return team + " ancient"
	case game.Barracks:
		return team + " " + lane + "barracks"
	}
	if b.tier == 4 {
		lane = "" // they stand at the ancient
	}
	return fmt.Sprintf("%s %stier %d tower", team, lane, b.tier)
}

// fallenEvents reports losses. When an ancient falls Steam blanks that whole
// side, so then only the ancient is reported.
func fallenEvents(now float64, fallen []building) []game.Event {
	ancient := map[steam.Int]bool{}
	for _, b := range fallen {
		if b.kind == steam.TypeAncient {
			ancient[b.team] = true
		}
	}
	var out []game.Event
	for _, b := range fallen {
		if ancient[b.team] && b.kind != steam.TypeAncient {
			continue
		}
		out = append(out, game.Event{
			Time: now, Kind: game.EventBuilding, Team: 1 - b.gameTeam(),
			Killer: -1, Victim: -1, Text: b.String() + " destroyed",
		})
	}
	return out
}
