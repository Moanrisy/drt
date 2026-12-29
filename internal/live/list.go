package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/ronaudinho/drt/internal/client/steam"
	"github.com/ronaudinho/drt/internal/game"
)

// OpenDota refreshes a running match about every 3 minutes, and keeps some
// finished ones in the list for hours without marking them.
const staleAfter = 10 * 60 // seconds behind the newest entry

const maxBody = 16 << 20

// entry is one match of OpenDota's /live. Steam.Int takes numbers and strings.
type entry struct {
	MatchID       steam.Int     `json:"match_id"`
	ServerSteamID steam.Int     `json:"server_steam_id"`
	LeagueID      steam.Int     `json:"league_id"`
	LobbyType     steam.Int     `json:"lobby_type"`
	GameMode      steam.Int     `json:"game_mode"`
	GameTime      steam.Int     `json:"game_time"`
	Delay         steam.Int     `json:"delay"`
	Spectators    steam.Int     `json:"spectators"`
	AverageMMR    steam.Int     `json:"average_mmr"`
	RadiantName   string        `json:"team_name_radiant"`
	DireName      string        `json:"team_name_dire"`
	RadiantLead   steam.Int     `json:"radiant_lead"`
	RadiantScore  steam.Int     `json:"radiant_score"`
	DireScore     steam.Int     `json:"dire_score"`
	LastUpdate    steam.Int     `json:"last_update_time"`
	Deactivate    steam.Int     `json:"deactivate_time"`
	Players       []entryPlayer `json:"players"`
}

type entryPlayer struct {
	HeroID   steam.Int `json:"hero_id"`
	Team     steam.Int `json:"team"`
	TeamSlot steam.Int `json:"team_slot"`
	Name     string    `json:"name"` // known pros only
}

// snapshot of the whole list; now is the server's clock, as the PC's may be off.
type liveList struct {
	entries []entry
	now     int64
}

func (l liveList) newest() int64 {
	var n int64
	for _, e := range l.entries {
		n = max(n, int64(e.LastUpdate))
	}
	return n
}

// finished reports whether the broadcast is over. deactivate_time is set
// when the match itself ends and lies in the future by the broadcast delay.
func (l liveList) finished(e entry) bool {
	return e.Deactivate > 0 && int64(e.Deactivate) <= l.now
}

func (l liveList) stale(e entry) bool {
	return l.newest()-int64(e.LastUpdate) > staleAfter
}

// normal reports whether e is an ordinary five against five match.
func (e entry) normal() bool {
	switch e.LobbyType {
	case 4, 8, 10, 12: // bots, 1v1 mid, local bots, event and custom games
		return false
	}
	switch e.GameMode {
	case 0, // unknown, seen on league lobbies
		1, 2, 3, 4, 5, 8, // all pick, captains, random and single draft, all random, reverse captains
		12, 13, 16, 17, 22, // least played, limited heroes, captains draft, balanced draft, ranked all pick
		23: // turbo
		return true
	}
	return false
}

// bySlot orders players into slots 0-9. OpenDota lists them in any order.
// team_slot was 1-5 in every sample; 0-4 is accepted too, as in Steam's API.
func (e entry) bySlot() (heroes []int, names []string) {
	heroes, names = make([]int, 10), make([]string, 10)
	first := 1
	for _, p := range e.Players {
		if p.TeamSlot == 0 {
			first = 0
		}
	}
	used := [10]bool{}
	put := func(p entryPlayer, slot int) {
		used[slot] = true
		heroes[slot], names[slot] = int(p.HeroID), p.Name
	}
	var rest []entryPlayer // no usable slot of their own
	for _, p := range e.Players {
		if p.Team != 0 && p.Team != 1 {
			continue
		}
		in := int(p.TeamSlot) - first
		if slot := int(p.Team)*5 + in; in >= 0 && in < 5 && !used[slot] {
			put(p, slot)
		} else {
			rest = append(rest, p)
		}
	}
	for _, p := range rest {
		for slot := int(p.Team) * 5; slot < int(p.Team)*5+5; slot++ {
			if !used[slot] {
				put(p, slot)
				break
			}
		}
	}
	return heroes, names
}

func (e entry) match() Match {
	heroes, names := e.bySlot()
	return Match{
		Info: game.Info{
			MatchID:     int64(e.MatchID),
			RadiantName: e.RadiantName,
			DireName:    e.DireName,
			Live:        true,
		},
		ServerSteamID: strconv.FormatInt(int64(e.ServerSteamID), 10),
		GameTime:      int(e.GameTime),
		RadiantScore:  int(e.RadiantScore),
		DireScore:     int(e.DireScore),
		GoldLead:      int(e.RadiantLead),
		Spectators:    int(e.Spectators),
		AvgMMR:        int(e.AverageMMR),
		Delay:         int(e.Delay),
		HeroIDs:       heroes,
		PlayerNames:   names,
	}
}

// List returns live matches, most interesting first: league matches by
// spectators, then the rest by rank.
func (s *Service) List(ctx context.Context) ([]Match, error) {
	l, err := s.fetchList(ctx)
	if err != nil {
		return nil, err
	}
	var keep []entry
	seen := map[steam.Int]bool{}
	for _, e := range l.entries {
		if e.MatchID == 0 || seen[e.MatchID] || !e.normal() || l.finished(e) || l.stale(e) {
			continue
		}
		seen[e.MatchID] = true
		keep = append(keep, e)
	}
	sort.SliceStable(keep, func(i, j int) bool {
		a, b := keep[i], keep[j]
		if (a.LeagueID > 0) != (b.LeagueID > 0) {
			return a.LeagueID > 0
		}
		if a.LeagueID == 0 && a.AverageMMR != b.AverageMMR {
			return a.AverageMMR > b.AverageMMR
		}
		return a.Spectators > b.Spectators
	})

	// League names are a nicety: do not hold up the list for long.
	nameCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	out := make([]Match, len(keep))
	for i, e := range keep {
		out[i] = e.match()
		if e.LeagueID > 0 {
			out[i].Info.League = s.leagueName(nameCtx, int64(e.LeagueID))
		}
	}
	return out, ctx.Err()
}

// leagueName asks OpenDota once per league. It returns "" when unknown.
func (s *Service) leagueName(ctx context.Context, id int64) string {
	s.mu.Lock()
	name, ok := s.leagues[id]
	s.mu.Unlock()
	if ok || ctx.Err() != nil {
		return name
	}
	var v struct {
		Name string `json:"name"`
	}
	_, err := s.get(ctx, fmt.Sprintf("/leagues/%d", id), &v)
	if err != nil && ctx.Err() != nil {
		return "" // ran out of time, so try again on the next refresh
	}
	s.mu.Lock()
	s.leagues[id] = v.Name
	s.mu.Unlock()
	return v.Name
}

func (s *Service) fetchList(ctx context.Context) (liveList, error) {
	var l liveList
	var rows []json.RawMessage
	now, err := s.get(ctx, "/live", &rows)
	l.now = now.Unix()
	for _, row := range rows {
		var e entry
		if steam.Unmarshal(row, &e) == nil && e.MatchID != 0 {
			l.entries = append(l.entries, e) // one odd row must not hide the others
		}
	}
	return l, err
}

// get decodes an OpenDota answer into v and returns the server's time.
func (s *Service) get(ctx context.Context, path string, v any) (time.Time, error) {
	now := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.openDotaURL+path, nil)
	if err != nil {
		return now, err
	}
	req.Header.Set("User-Agent", "drt")
	resp, err := s.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return now, ctx.Err()
		}
		return now, fmt.Errorf("cannot reach OpenDota: %w", err)
	}
	defer resp.Body.Close()
	if t, err := http.ParseTime(resp.Header.Get("Date")); err == nil {
		now = t
	}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return now, errors.New("OpenDota is limiting requests, try again in a minute")
	case resp.StatusCode != http.StatusOK:
		return now, fmt.Errorf("OpenDota answered HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(v); err != nil {
		return now, fmt.Errorf("OpenDota sent an unreadable answer: %w", err)
	}
	return now, nil
}
