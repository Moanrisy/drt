package replay

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/dotabuff/manta"
	"github.com/dotabuff/manta/dota"

	"github.com/ronaudinho/drt/internal/game"
)

const (
	// sampleEvery is the game time between snapshots, in seconds.
	sampleEvery = .5
	// preGame is how long after the heroes spawn the horn normally sounds.
	preGame = 90
	// ancientWait is how many seconds after the match is decided the losing
	// ancient may still fall. It takes about two when a team concedes.
	ancientWait = 5
)

// Values of m_nGameState.
const (
	statePreGame  = 4
	statePlaying  = 5
	statePostGame = 6
)

// Player resource and team numbers.
const (
	teamRadiant = 2
	teamDire    = 3
	maxPlayers  = 64 // entries in the player resource, spectators included
)

// slotKeys are one player's entity property names, built once because they
// are looked up for every snapshot.
type slotKeys struct {
	name, hero, handle, kills, deaths, assists, respawn      string // player resource
	netWorth, lastHits, denies, reliable, unreliable, eg, ex string // team data
}

type slotState struct {
	index  int // in the player resource, -1 when unused
	keys   slotKeys
	name   string
	kills  int
	deaths int
	items  []string
}

type building struct {
	name string // e.g. dota_badguys_tower1_mid
	game.Building
}

// score is one kill or death added to a player's scoreboard line.
type score struct {
	tick, slot int
	time       float64
}

// chat is a chat-wheel style announcement, which names the killers.
type chat struct {
	kind   dota.DOTA_CHAT_MESSAGE
	tick   int
	time   float64
	value  int
	p1, p2 int
}

// collector builds snapshots and events. Times are kept on the server's game
// clock and converted to the match clock at the end, since the exact time of
// the horn is known only once it sounds.
type collector struct {
	p        *manta.Parser
	tickRate float64
	tick     int

	rules, resource *manta.Entity
	data            [2]*manta.Entity
	teams           [2]*manta.Entity
	buildings       []*building
	byEntity        map[*manta.Entity]*building
	blds            []game.Building // shared between snapshots until it changes

	slots   [10]slotState
	mapped  bool
	started bool
	ended   bool
	endTick int // tick at which the post-game state began, 0 before
	endTime float64
	eof     bool // no more ticks will come

	info   game.Info
	idLow  uint32 // low half of the match ID, all that the game rules yield
	horn   float64
	next   float64
	snaps  []game.Snapshot
	kills  []score
	deaths []score
	chats  []chat
	events []game.Event // buildings, with server times
	falls  []fall
}

// fall is a building's destruction; its killer is looked up at the end.
type fall struct {
	event int // index in events
	tick  int
}

func (c *collector) onEntity(e *manta.Entity, op manta.EntityOp) error {
	class := e.GetClassName()
	if op.Flag(manta.EntityOpCreated) {
		switch class {
		case "CDOTAGamerulesProxy":
			c.rules = e
		case "CDOTA_PlayerResource":
			c.resource = e
		case "CDOTA_DataRadiant":
			c.data[game.Radiant] = e
		case "CDOTA_DataDire":
			c.data[game.Dire] = e
		case "CDOTATeam":
			switch num(e, "m_iTeamNum") {
			case teamRadiant:
				c.teams[game.Radiant] = e
			case teamDire:
				c.teams[game.Dire] = e
			}
		case "CDOTA_BaseNPC_Tower", "CDOTA_BaseNPC_Barracks", "CDOTA_BaseNPC_Fort":
			c.addBuilding(e, class)
		}
	}
	if b := c.byEntity[e]; b != nil && b.Alive && (op.Flag(manta.EntityOpDeleted) || num(e, "m_lifeState") != 0) {
		c.destroy(b)
	}
	return nil
}

func (c *collector) addBuilding(e *manta.Entity, class string) {
	x, y, ok := position(e)
	if !ok {
		return
	}
	b := &building{name: c.entityName(e)}
	b.Kind = game.Tower
	switch class {
	case "CDOTA_BaseNPC_Barracks":
		b.Kind = game.Barracks
	case "CDOTA_BaseNPC_Fort":
		b.Kind = game.Ancient
	}
	switch num(e, "m_iTeamNum") {
	case teamRadiant:
		b.Team = game.Radiant
	case teamDire:
		b.Team = game.Dire
	default:
		return
	}
	b.X, b.Y = game.NormWorld(x, y)
	b.Alive = num(e, "m_lifeState") == 0
	c.buildings = append(c.buildings, b)
	c.byEntity[e] = b
	c.blds = nil
}

func (c *collector) destroy(b *building) {
	b.Alive = false
	c.blds = nil
	if !c.started || c.ended {
		return
	}
	c.falls = append(c.falls, fall{len(c.events), c.tick})
	c.events = append(c.events, game.Event{
		Time: c.clock(), Kind: game.EventBuilding, Team: 1 - b.Team,
		Killer: -1, Victim: -1, Text: buildingText(b.Kind, b.Team, b.name),
	})
}

func (c *collector) onChat(m *dota.CDOTAUserMsg_ChatEvent) error {
	switch m.GetType() {
	case dota.DOTA_CHAT_MESSAGE_CHAT_MESSAGE_HERO_KILL,
		dota.DOTA_CHAT_MESSAGE_CHAT_MESSAGE_TOWER_KILL,
		dota.DOTA_CHAT_MESSAGE_CHAT_MESSAGE_BARRACKS_KILL,
		dota.DOTA_CHAT_MESSAGE_CHAT_MESSAGE_ROSHAN_KILL:
		if c.started && !c.ended {
			c.chats = append(c.chats, chat{m.GetType(), c.tick, c.clock(), int(m.GetValue()),
				int(m.GetPlayerid_1()), int(m.GetPlayerid_2())})
		}
	}
	return nil
}

// clock is the server's game time in seconds, which stands still in pauses
// and once the match is decided.
func (c *collector) clock() float64 {
	if c.endTick != 0 {
		return c.endTime
	}
	t := c.tick
	if on, _ := c.rules.GetBool("m_pGameRules.m_bGamePaused"); on {
		if s := c.rule("m_nPauseStartTick"); s > 0 {
			t = s
		}
	}
	return float64(t-c.rule("m_nTotalPausedTicks")) / c.tickRate
}

func (c *collector) rule(name string) int { return num(c.rules, "m_pGameRules."+name) }

// endOfTick looks at the finished tick and records a snapshot when one is due.
func (c *collector) endOfTick() {
	if c.ended || c.rules == nil || c.resource == nil {
		return
	}
	state := c.rule("m_nGameState")
	if state != statePreGame && state != statePlaying && state != statePostGame {
		return
	}
	if !c.started && !c.ready(state) {
		return
	}
	c.started = true
	now := c.clock()
	c.countScores(now)

	if t, ok := c.rules.GetFloat32("m_pGameRules.m_flGameStartTime"); ok && t > 0 {
		c.horn = float64(t)
	} else if t, ok := c.rules.GetFloat32("m_pGameRules.m_flPreGameStartTime"); ok && t > 0 {
		c.horn = float64(t) + preGame
	}

	if state == statePostGame {
		// The ancient's entity dies a moment after the match is decided; wait
		// for it so that the last snapshot shows it down.
		if c.endTick == 0 {
			c.endTick, c.endTime = c.tick, now
			c.readInfo()
		}
		if c.awaitAncient() {
			return
		}
		c.snaps = append(c.snaps, c.snapshot(now))
		c.ended = true
		return
	}
	if now < c.next {
		return
	}
	if len(c.snaps)%100 == 0 {
		c.readInfo() // now and then, so that a cut-off replay has it too
	}
	c.snaps = append(c.snaps, c.snapshot(now))
	c.next = (math.Floor(now/sampleEvery) + 1) * sampleEvery
}

func (c *collector) awaitAncient() bool {
	for _, b := range c.buildings {
		if b.Kind == game.Ancient && !b.Alive {
			return false
		}
	}
	return !c.eof && c.tick < c.endTick+int(ancientWait*c.tickRate)
}

// ready reports whether every picked hero is on the map. Once the horn has
// sounded it no longer waits for stragglers.
func (c *collector) ready(state int) bool {
	c.mapSlots()
	heroes, spawned := 0, 0
	for i := range c.slots {
		s := &c.slots[i]
		if s.index < 0 || num(c.resource, s.keys.hero) <= 0 {
			continue
		}
		heroes++
		if c.hero(s) != nil {
			spawned++
		}
	}
	return spawned > 0 && (spawned == heroes || state != statePreGame)
}

// mapSlots finds the players among the player resource's entries, which can
// also hold coaches and casters.
func (c *collector) mapSlots() {
	for i := range c.slots {
		c.slots[i].index = -1
	}
	for i := 0; i < maxPlayers; i++ {
		team, ok := c.resource.GetInt32(fmt.Sprintf("m_vecPlayerData.%04d.m_iPlayerTeam", i))
		if !ok || (team != teamRadiant && team != teamDire) {
			continue
		}
		pre := fmt.Sprintf("m_vecPlayerTeamData.%04d.", i)
		ts, ok := c.resource.GetInt32(pre + "m_iTeamSlot")
		if !ok || ts < 0 || ts > 4 {
			continue
		}
		s := &c.slots[(int(team)-teamRadiant)*5+int(ts)]
		if s.index >= 0 && num(c.resource, s.keys.hero) > 0 {
			continue
		}
		s.index = i
		data := fmt.Sprintf("m_vecDataTeam.%04d.", ts)
		s.keys = slotKeys{
			name:       fmt.Sprintf("m_vecPlayerData.%04d.m_iszPlayerName", i),
			hero:       pre + "m_nSelectedHeroID",
			handle:     pre + "m_hSelectedHero",
			kills:      pre + "m_iKills",
			deaths:     pre + "m_iDeaths",
			assists:    pre + "m_iAssists",
			respawn:    pre + "m_iRespawnSeconds",
			netWorth:   data + "m_iNetWorth",
			lastHits:   data + "m_iLastHitCount",
			denies:     data + "m_iDenyCount",
			reliable:   data + "m_iReliableGold",
			unreliable: data + "m_iUnreliableGold",
			eg:         data + "m_iTotalEarnedGold",
			ex:         data + "m_iTotalEarnedXP",
		}
	}
}

// hero returns the player's real hero. The player resource points at it, so
// illusions and clones, which have the same class, are never picked up.
func (c *collector) hero(s *slotState) *manta.Entity {
	h, ok := c.resource.GetUint64(s.keys.handle)
	if !ok {
		return nil
	}
	e := c.p.FindEntityByHandle(h)
	if e == nil || !strings.HasPrefix(e.GetClassName(), "CDOTA_Unit_Hero_") {
		return nil
	}
	return e
}

func (c *collector) countScores(now float64) {
	for i := range c.slots {
		s := &c.slots[i]
		if s.index < 0 {
			continue
		}
		kills, deaths := num(c.resource, s.keys.kills), num(c.resource, s.keys.deaths)
		for range kills - s.kills {
			c.kills = append(c.kills, score{c.tick, i, now})
		}
		if deaths > s.deaths {
			c.deaths = append(c.deaths, score{c.tick, i, now})
		}
		s.kills, s.deaths = kills, deaths
	}
}

func (c *collector) snapshot(now float64) game.Snapshot {
	if c.blds == nil {
		for _, b := range c.buildings {
			c.blds = append(c.blds, b.Building)
		}
	}
	s := game.Snapshot{Time: now, Buildings: c.blds, Players: make([]game.Player, 0, len(c.slots))}
	for i := range c.slots {
		if c.slots[i].index < 0 {
			continue
		}
		p := c.player(i, now)
		if p.Team == game.Radiant {
			s.RadiantScore += p.Kills
		} else {
			s.DireScore += p.Kills
		}
		s.Players = append(s.Players, p)
	}
	s.GoldLead = goldLead(s.Players)
	// The team's own count also has kills no player is credited with.
	if e := c.teams[game.Radiant]; e != nil {
		s.RadiantScore = max(s.RadiantScore, num(e, "m_iHeroKills"))
	}
	if e := c.teams[game.Dire]; e != nil {
		s.DireScore = max(s.DireScore, num(e, "m_iHeroKills"))
	}
	return s
}

// goldLead is Radiant's net worth minus Dire's. It is 0 while any player's
// is missing, as in the first moments of a match, when it would be nonsense.
func goldLead(ps []game.Player) int {
	lead := 0
	for _, p := range ps {
		switch {
		case p.NetWorth == 0:
			return 0
		case p.Team == game.Radiant:
			lead += p.NetWorth
		default:
			lead -= p.NetWorth
		}
	}
	return lead
}

func (c *collector) player(slot int, now float64) game.Player {
	s := &c.slots[slot]
	if n, _ := c.resource.GetString(s.keys.name); n != s.name {
		s.name = strings.ToValidUTF8(strings.Clone(n), "")
	}
	p := game.Player{
		Slot: slot, Team: game.Team(slot / 5), Name: s.name,
		HeroID:  max(0, num(c.resource, s.keys.hero)),
		Kills:   num(c.resource, s.keys.kills),
		Deaths:  num(c.resource, s.keys.deaths),
		Assists: num(c.resource, s.keys.assists),
	}
	if d := c.data[p.Team]; d != nil {
		p.NetWorth = num(d, s.keys.netWorth)
		p.LastHits = num(d, s.keys.lastHits)
		p.Denies = num(d, s.keys.denies)
		p.Gold = num(d, s.keys.reliable) + num(d, s.keys.unreliable)
		if sec := now - c.horn; sec >= 1 {
			p.GPM = int(math.Round(float64(num(d, s.keys.eg)) * 60 / sec))
			p.XPM = int(math.Round(float64(num(d, s.keys.ex)) * 60 / sec))
		}
	}
	h := c.hero(s)
	if h == nil {
		return p
	}
	if x, y, ok := position(h); ok {
		p.X, p.Y = game.NormWorld(x, y)
		p.HasPos = true
	}
	p.Alive = num(h, "m_lifeState") == 0
	if !p.Alive {
		p.Respawn = max(0, num(c.resource, s.keys.respawn))
	}
	p.Level = num(h, "m_iCurrentLevel")
	p.HP, p.MaxHP = num(h, "m_iHealth"), num(h, "m_iMaxHealth")
	p.MP, p.MaxMP = num(h, "m_flMana"), num(h, "m_flMaxMana")

	var items [6]string
	for i := range items {
		items[i] = c.item(h, itemKeys[i])
	}
	if !slices.Equal(items[:], s.items) {
		s.items = slices.Clone(items[:])
	}
	p.Items = s.items
	p.NeutralItem = c.item(h, neutralKey)
	return p
}

var itemKeys = [6]string{"m_hItems.0000", "m_hItems.0001", "m_hItems.0002", "m_hItems.0003", "m_hItems.0004", "m_hItems.0005"}

// neutralKey is the neutral item slot, after 6 main, 3 backpack, 6 stash
// slots and the teleport scroll.
const neutralKey = "m_hItems.0016"

func (c *collector) item(hero *manta.Entity, key string) string {
	h, ok := hero.GetUint64(key)
	if !ok {
		if h32, ok32 := hero.GetUint32(key); ok32 {
			h, ok = uint64(h32), true
		}
	}
	if !ok {
		return ""
	}
	e := c.p.FindEntityByHandle(h)
	if e == nil {
		return ""
	}
	return strings.TrimPrefix(c.entityName(e), "item_")
}

func (c *collector) entityName(e *manta.Entity) string {
	i, ok := nameIndex(e)
	if !ok {
		return ""
	}
	s, _ := c.p.LookupStringByIndex("EntityNames", i)
	return s
}

func (c *collector) readInfo() {
	c.idLow = uint32(c.rule("m_unMatchID64"))
	c.info.RadiantName = teamName(c.teams[game.Radiant])
	c.info.DireName = teamName(c.teams[game.Dire])
	if id := c.rule("m_lobbyLeagueID"); id > 0 {
		lobby, _ := c.rules.GetString("m_pGameRules.m_lobbyGameName")
		c.info.League = leagueName(lobby, id)
	}
}

// guessMatchID takes the match ID from a file name such as 123_456.dem.bz2
// if it agrees with the half seen in the replay. Only a cut-off replay needs
// this, since the full ID comes at the very end.
func (c *collector) guessMatchID(file string) {
	digits := file
	if i := strings.IndexFunc(file, func(r rune) bool { return r < '0' || r > '9' }); i >= 0 {
		digits = file[:i]
	}
	id, err := strconv.ParseInt(digits, 10, 64)
	if err == nil && c.info.MatchID == 0 && c.idLow != 0 && uint32(id) == c.idLow {
		c.info.MatchID = id
	}
}

// timeline converts what was collected, moving all times to the match clock.
func (c *collector) timeline() *game.Timeline {
	tl := game.NewTimeline(c.info)
	for _, s := range c.snaps {
		s.Time -= c.horn
		tl.Append(s)
	}
	for _, e := range c.allEvents() {
		e.Time -= c.horn
		tl.AddEvent(e)
	}
	if !c.ended {
		_, end := tl.Range()
		tl.AddEvent(game.Event{Time: end, Kind: game.EventOther, Killer: -1, Victim: -1,
			Text: "Replay file ends early"})
	}
	tl.End()
	return tl
}

// allEvents joins deaths and fallen buildings with the announcements that
// say who did it.
func (c *collector) allEvents() []game.Event {
	evs := slices.Clone(c.events)
	for _, f := range c.falls {
		e := &evs[f.event]
		var by []chat
		for _, m := range c.chats {
			if m.tick == f.tick && (m.kind == dota.DOTA_CHAT_MESSAGE_CHAT_MESSAGE_TOWER_KILL ||
				m.kind == dota.DOTA_CHAT_MESSAGE_CHAT_MESSAGE_BARRACKS_KILL) {
				by = append(by, m)
			}
		}
		// Two at once cannot be told apart.
		if len(by) == 1 {
			e.Killer = c.slotOn(by[0].p1, e.Team)
		}
	}
	used := make([]bool, len(c.chats))
	credited := make([]bool, len(c.kills))
	for _, d := range c.deaths {
		e := game.Event{Time: d.time, Kind: game.EventKill, Team: 1 - game.Team(d.slot/5), Killer: -1, Victim: d.slot}
		for i, m := range c.chats {
			if used[i] || m.kind != dota.DOTA_CHAT_MESSAGE_CHAT_MESSAGE_HERO_KILL ||
				math.Abs(float64(m.tick-d.tick)) > c.tickRate || c.slotOf(m.p1) != d.slot {
				continue
			}
			used[i] = true
			// After a kill by creeps or a tower the first player named only
			// helped, so the scoreboard has to confirm the kill.
			killer := c.slotOn(m.p2, e.Team) // -1 for denies
			for j, k := range c.kills {
				if !credited[j] && k.slot == killer && k.tick == d.tick {
					credited[j] = true
					e.Killer = killer
					break
				}
			}
			break
		}
		evs = append(evs, e)
	}
	for _, m := range c.chats {
		if m.kind != dota.DOTA_CHAT_MESSAGE_CHAT_MESSAGE_ROSHAN_KILL {
			continue
		}
		team := game.Radiant
		if m.p1 == teamDire {
			team = game.Dire
		}
		evs = append(evs, game.Event{Time: m.time, Kind: game.EventRoshan, Team: team,
			Killer: c.slotOn(m.p2, team), Victim: -1, Text: teamLabel(team) + " killed Roshan"})
	}
	return evs
}

// slotOf turns a player resource index into a slot, or -1.
func (c *collector) slotOf(index int) int {
	for i := range c.slots {
		if index >= 0 && c.slots[i].index == index {
			return i
		}
	}
	return -1
}

// slotOn is slotOf limited to players of one team.
func (c *collector) slotOn(index int, t game.Team) int {
	if s := c.slotOf(index); s >= 0 && game.Team(s/5) == t {
		return s
	}
	return -1
}
