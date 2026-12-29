package game

import "math"

// Demo returns a deterministic made-up match, for UI work and `drt -demo`.
func Demo() *Timeline {
	t := NewTimeline(Info{MatchID: 1, RadiantName: "Demo Radiant", DireName: "Demo Dire", League: "Demo"})
	heroIDs := []int{1, 5, 14, 8, 86, 11, 26, 2, 44, 74}
	items := []string{"power_treads", "bfury", "manta", "", "black_king_bar", "tpscroll"}
	blds := []Building{
		{Tower, Radiant, .12, .60, true}, {Tower, Radiant, .40, .42, true}, {Tower, Radiant, .78, .13, true},
		{Tower, Dire, .22, .87, true}, {Tower, Dire, .55, .53, true}, {Tower, Dire, .88, .40, true},
		{Barracks, Radiant, .20, .22, true}, {Barracks, Dire, .78, .77, true},
		{Ancient, Radiant, .16, .18, true}, {Ancient, Dire, .83, .81, true},
	}
	var kills, deaths [10]int
	rs, ds := 0, 0
	for sec := -30; sec <= 1800; sec++ {
		if sec > 0 && sec%60 == 0 {
			m := sec / 60
			k, v := m%5, 5+(m*3)%5
			if m%3 == 0 {
				k, v = 5+m%5, (m*2)%5
			}
			kills[k]++
			deaths[v]++
			tm := Radiant
			if k < 5 {
				rs++
			} else {
				ds++
				tm = Dire
			}
			t.AddEvent(Event{Time: float64(sec), Kind: EventKill, Team: tm, Killer: k, Victim: v})
		}
		if sec == 600 || sec == 1200 {
			blds = append([]Building(nil), blds...)
			i := 3 + (sec/600 - 1)
			blds[i].Alive = false
			t.AddEvent(Event{Time: float64(sec), Kind: EventBuilding, Team: Radiant, Killer: -1, Victim: -1, Text: "Dire tower destroyed"})
		}
		s := Snapshot{Time: float64(sec), RadiantScore: rs, DireScore: ds, Buildings: blds}
		el := math.Max(0, float64(sec))
		for i := 0; i < 10; i++ {
			a := float64(sec)/40 + float64(i)*.63
			p := Player{Slot: i, Team: Team(i / 5), HeroID: heroIDs[i], Name: "player" + string(rune('A'+i)),
				X: .5 + .38*math.Cos(a), Y: .5 + .38*math.Sin(a*1.1), HasPos: true, Alive: true,
				Level: 1 + int(el)/75, MaxHP: 700 + int(el), MaxMP: 300 + int(el)/3,
				Kills: kills[i], Deaths: deaths[i], Assists: int(el) / 200, LastHits: int(el) / (6 + i), Denies: int(el) / 200,
				Gold: int(el) * (i + 3) % 2500, NetWorth: 600 + int(el)*(12-i), GPM: 700 - 40*i, XPM: 720 - 35*i, Items: items}
			p.HP, p.MP = p.MaxHP*(40+(sec+30+i*7)%60)/100, p.MaxMP/2
			if d := sec % 60; sec > 60 && d < 15 {
				if e := t.events[len(t.events)-1]; e.Victim == i {
					p.Alive, p.HP, p.Respawn = false, 0, 15-d
				}
			}
			if i < 5 {
				s.GoldLead += p.NetWorth
			} else {
				s.GoldLead -= p.NetWorth
			}
			s.Players = append(s.Players, p)
		}
		t.Append(s)
	}
	t.End()
	return t
}
