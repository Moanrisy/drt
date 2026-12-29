package replay

import (
	"fmt"
	"strings"

	"github.com/dotabuff/manta"

	"github.com/ronaudinho/drt/internal/game"
)

// num reads a numeric property whatever its wire type, or 0 when absent.
// Types differ between game versions.
func num(e *manta.Entity, key string) int {
	if v, ok := e.GetInt32(key); ok {
		return int(v)
	}
	if v, ok := e.GetUint64(key); ok {
		return int(v)
	}
	if v, ok := e.GetUint32(key); ok {
		return int(v)
	}
	if v, ok := e.GetFloat32(key); ok {
		return int(v)
	}
	return 0
}

// nameIndex finds an entity's name in the EntityNames table. Older replays
// have the property under a misspelt name.
func nameIndex(e interface{ GetInt32(string) (int32, bool) }) (int32, bool) {
	if i, ok := e.GetInt32("m_pEntity.m_nameStringTableIndex"); ok {
		return i, true
	}
	return e.GetInt32("m_pEntity.m_nameStringableIndex")
}

// position returns world coordinates with the map's centre at 0,0. The game
// sends them as a 128-unit cell plus an offset.
func position(e *manta.Entity) (x, y float64, ok bool) {
	cx, ok1 := e.GetUint64("CBodyComponent.m_cellX")
	cy, ok2 := e.GetUint64("CBodyComponent.m_cellY")
	vx, ok3 := e.GetFloat32("CBodyComponent.m_vecX")
	vy, ok4 := e.GetFloat32("CBodyComponent.m_vecY")
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return 0, 0, false
	}
	return float64(cx)*128 + float64(vx) - 16384, float64(cy)*128 + float64(vy) - 16384, true
}

func teamLabel(t game.Team) string {
	if t == game.Dire {
		return "Dire"
	}
	return "Radiant"
}

// buildingText describes a fallen building from its map name, such as
// dota_badguys_tower2_top or good_rax_melee_mid.
func buildingText(kind game.BuildingKind, t game.Team, name string) string {
	lane, what := "", ""
	for _, w := range strings.Split(name, "_") {
		switch {
		case w == "top" || w == "mid" || w == "bot":
			lane = w + " "
		case w == "melee" || w == "range":
			what = map[string]string{"melee": "melee ", "range": "ranged "}[w]
		case len(w) == 6 && strings.HasPrefix(w, "tower"):
			what = "tier " + w[5:] + " "
		}
	}
	switch kind {
	case game.Ancient:
		return teamLabel(t) + " ancient destroyed"
	case game.Barracks:
		return teamLabel(t) + " " + lane + what + "barracks destroyed"
	}
	return teamLabel(t) + " " + lane + what + "tower destroyed"
}

// teamName is the registered team's name, or "" in a public match.
func teamName(e *manta.Entity) string {
	if e == nil {
		return ""
	}
	s, _ := e.GetString("m_szTeamname")
	s = strings.TrimSpace(strings.ToValidUTF8(strings.Clone(s), ""))
	switch strings.ToLower(s) {
	case "radiant", "dire", "unassigned", "goodguys", "badguys":
		return ""
	}
	if strings.HasPrefix(s, "#") { // an untranslated default
		return ""
	}
	return s
}

// leagueName guesses the tournament from the lobby's name, commonly
// "Tournament | A vs B". Replays do not carry the league's own name.
func leagueName(lobby string, id int) string {
	s, _, _ := strings.Cut(strings.ToValidUTF8(strings.Clone(lobby), ""), "|")
	s = strings.TrimSpace(s)
	if s == "" || strings.Contains(strings.ToLower(s), " vs") {
		return fmt.Sprintf("League %d", id)
	}
	return s
}
