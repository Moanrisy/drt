// Package heroes holds static hero and item names.
package heroes

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

// Hero is static hero data. Key is the internal name without the
// npc_dota_hero_ prefix; Abbr is a unique two-letter code.
type Hero struct {
	ID   int    `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
	Abbr string `json:"abbr"`
}

// Item is static item data. Key has no item_ prefix.
type Item struct {
	ID   int    `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
}

//go:embed heroes.json
var heroesJSON []byte

//go:embed items.json
var itemsJSON []byte

var (
	byID      = map[int]Hero{}
	byKey     = map[string]Hero{}
	itemByID  = map[int]Item{}
	itemByKey = map[string]Item{}
)

func init() {
	var hs []Hero
	if err := json.Unmarshal(heroesJSON, &hs); err != nil {
		panic(err)
	}
	for _, h := range hs {
		byID[h.ID] = h
		byKey[normKey(h.Key)] = h
	}
	var is []Item
	if err := json.Unmarshal(itemsJSON, &is); err != nil {
		panic(err)
	}
	for _, i := range is {
		itemByID[i.ID] = i
		itemByKey[i.Key] = i
	}
}

func normKey(s string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(s, "npc_dota_hero_")), "_", "")
}

// ByID never fails: heroes newer than this build get a placeholder.
func ByID(id int) Hero {
	if h, ok := byID[id]; ok {
		return h
	}
	return Hero{ID: id, Name: fmt.Sprintf("Hero %d", id), Abbr: "??"}
}

// ByKey ignores case, underscores and the npc_dota_hero_ prefix.
func ByKey(key string) (Hero, bool) {
	h, ok := byKey[normKey(key)]
	return h, ok
}

// ItemKey returns the key for an item ID, or "".
func ItemKey(id int) string { return itemByID[id].Key }

// ItemName returns a display name for an item key (item_ prefix optional).
func ItemName(key string) string {
	key = strings.TrimPrefix(key, "item_")
	if i, ok := itemByKey[key]; ok {
		return i.Name
	}
	return strings.ReplaceAll(key, "_", " ")
}
