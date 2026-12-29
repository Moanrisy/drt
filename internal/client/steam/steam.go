// Package steam reads live match stats from the Steam Web API.
//
// Valve does not document the response. The shape here comes from:
//   - CMsgDOTARealtimeGameStatsTerse in dota_gcmessages_common.proto
//     (github.com/SteamTracking/GameTracking-Dota2), the message Steam
//     renders as JSON
//   - recorded responses in github.com/HouPoc/DOTA2_VisLive (data.json, 2019)
//     and github.com/Droeftoeter/Dotapi2 (tests/Responses, 2016)
//   - current users of it: github.com/Noxville/datdota-frontend
//     (GcLiveMatch.tsx, game states and building types) and
//     github.com/dotabod/backend (packages/steam, meaning of 400/403/429)
//
// IDOTA2Match_570/GetTopLiveGame needs a key too and returns what OpenDota's
// /live already gives for free. GetLiveLeagueGames covers league matches only.
// Neither is used.
package steam

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var (
	ErrBadKey      = errors.New("steam rejected the API key")
	ErrThrottled   = errors.New("steam is limiting requests, slowing down")
	ErrUnavailable = errors.New("steam has no live data for this match (finished or not started)")
	ErrNetwork     = errors.New("cannot reach steam")
)

const (
	defaultBaseURL = "https://api.steampowered.com"
	maxBody        = 8 << 20
)

// Client calls the Steam Web API with one key.
type Client struct {
	BaseURL string // replaced in tests
	key     string
	http    *http.Client
}

func New(key string) *Client {
	return &Client{
		BaseURL: defaultBaseURL,
		key:     strings.TrimSpace(key),
		http: &http.Client{
			Timeout: 10 * time.Second,
			// Following a redirect would send the key on in the Referer header.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// Int is an integer that Steam may send as a number or a string. Anything
// else reads as 0, so that one odd field does not cost the whole answer.
type Int int64

func (i *Int) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*i = 0
		return nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		*i = Int(n)
		return nil
	}
	*i = 0
	if f, err := strconv.ParseFloat(s, 64); err == nil && math.Abs(f) < 1<<62 {
		*i = Int(f)
	}
	return nil
}

// Game states that matter here (DOTA_GameState). 0 means not sent. All others,
// such as 8 (team showcase) and 10 (loading the map), come before the match.
const (
	StatePreGame    = 4
	StateInProgress = 5
	StatePostGame   = 6
	StateDisconnect = 7
)

// Building types.
const (
	TypeTower    = 0
	TypeBarracks = 1
	TypeAncient  = 2
)

// Team numbers.
const (
	TeamRadiant = 2
	TeamDire    = 3
)

type Stats struct {
	Match     Match      `json:"match"`
	Teams     []Team     `json:"teams"`
	Buildings []Building `json:"buildings"`
	Graph     struct {
		Gold []Int `json:"graph_gold"` // Radiant's lead over time
	} `json:"graph_data"`
}

type Match struct {
	// The ID has been spelt both ways. It can be 0 while the broadcast is delayed.
	MatchID    Int `json:"match_id"`
	OldMatchID Int `json:"matchid"`
	GameTime   Int `json:"game_time"` // the game clock, negative before the horn
	GameState  Int `json:"game_state"`
	LeagueID   Int `json:"league_id"`

	hasClock bool
}

// UnmarshalJSON notices a missing game_time, which would otherwise look like a
// match that stands still at 0:00. The server's own clock, which also counts
// the draft, then has to do.
func (m *Match) UnmarshalJSON(b []byte) error {
	type plain Match
	var v struct {
		plain
		GameTime  *Int `json:"game_time"`
		Timestamp *Int `json:"timestamp"`
	}
	if err := Unmarshal(b, &v); err != nil {
		return err
	}
	*m = Match(v.plain)
	for _, clock := range []*Int{v.GameTime, v.Timestamp} {
		if clock != nil {
			m.GameTime, m.hasClock = *clock, true
			break
		}
	}
	return nil
}

// Unmarshal is json.Unmarshal, except that a value of the wrong type leaves
// its field zero instead of failing.
func Unmarshal(b []byte, v any) error {
	err := json.Unmarshal(b, v)
	var wrongType *json.UnmarshalTypeError
	if errors.As(err, &wrongType) {
		return nil
	}
	return err
}

func (m Match) ID() int64 {
	if m.MatchID != 0 {
		return int64(m.MatchID)
	}
	return int64(m.OldMatchID)
}

type Team struct {
	Number   Int      `json:"team_number"`
	Name     string   `json:"team_name"`
	Score    Int      `json:"score"`
	NetWorth Int      `json:"net_worth"`
	Players  []Player `json:"players"`
}

type Player struct {
	PlayerID Int     `json:"playerid"`
	TeamSlot *Int    `json:"team_slot"` // 0-4; missing in older responses
	Name     string  `json:"name"`
	HeroID   Int     `json:"heroid"`
	Level    Int     `json:"level"`
	Kills    Int     `json:"kill_count"`
	Deaths   Int     `json:"death_count"`
	Assists  Int     `json:"assists_count"`
	Denies   Int     `json:"denies_count"`
	LastHits Int     `json:"lh_count"`
	Gold     Int     `json:"gold"`
	NetWorth Int     `json:"net_worth"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	Items    []Int   `json:"items"` // six main slots, then the backpack; 0 or -1 when empty
}

// Building is all zero except Destroyed once it has fallen; only its place
// in the list still says which one it was.
type Building struct {
	Team      Int     `json:"team"`
	Type      Int     `json:"type"`
	Lane      Int     `json:"lane"` // 1 top, 2 mid, 3 bottom
	Tier      Int     `json:"tier"`
	X         float64 `json:"x"`
	Y         float64 `json:"y"`
	Destroyed bool    `json:"destroyed"`
}

// GetRealtimeStats returns the state of the match on a game server. Errors
// wrap one of the Err values above (or the context's) and never hold the key.
func (c *Client) GetRealtimeStats(ctx context.Context, serverSteamID string) (*Stats, error) {
	if c.key == "" {
		return nil, ErrBadKey
	}
	q := url.Values{"key": {c.key}, "server_steam_id": {serverSteamID}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.BaseURL+"/IDOTA2MatchStats_570/GetRealtimeStats/v1/?"+q.Encode(), nil)
	if err != nil {
		return nil, errors.New("cannot build steam request") // err would quote the URL
	}
	req.Header.Set("User-Agent", "drt")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.networkError(ctx, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, c.networkError(ctx, err)
	}

	switch code := resp.StatusCode; {
	case code == http.StatusOK:
	case code == http.StatusUnauthorized,
		// Steam's page for a bad key says "Please verify your key=
		// parameter". Dotabod also sees 403 when sending too much.
		code == http.StatusForbidden && strings.Contains(string(body), "key="):
		return nil, ErrBadKey
	case code == http.StatusForbidden, code == http.StatusTooManyRequests:
		return nil, ErrThrottled
	case code == http.StatusBadRequest, code == http.StatusNotFound:
		return nil, ErrUnavailable
	default:
		return nil, fmt.Errorf("%w: it answered HTTP %d", ErrNetwork, code)
	}

	if strings.TrimSpace(string(body)) == "" {
		return nil, ErrUnavailable
	}
	var s Stats
	if err := Unmarshal(body, &s); err != nil {
		return nil, fmt.Errorf("steam sent an unreadable answer: %s", c.scrub(err.Error()))
	}
	if len(s.Teams) == 0 || !s.Match.hasClock {
		return nil, ErrUnavailable
	}
	return &s, nil
}

func (c *Client) networkError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// *url.Error prints the whole URL, key included. Keep only its cause.
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return fmt.Errorf("%w: %s", ErrNetwork, c.scrub(err.Error()))
}

func (c *Client) scrub(s string) string {
	s = strings.ReplaceAll(s, url.QueryEscape(c.key), "***")
	return strings.ReplaceAll(s, c.key, "***")
}
