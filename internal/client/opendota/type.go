package opendota

import "github.com/ronaudinho/drt/internal/client/steam"

// MatchDetail is what the viewer needs to know about one match. Text fields are
// empty when OpenDota has no value, which is normal outside league games.
type MatchDetail struct {
	MatchID    int64
	ReplayURL  string
	Region     int32
	Cluster    int64
	ReplaySalt int64

	StartTime int64 // unix seconds
	Duration  int   // seconds

	RadiantName  string
	DireName     string
	LeagueName   string
	RadiantScore int
	DireScore    int
	RadiantWin   bool
}

// ProMatch is one finished professional match.
type ProMatch struct {
	MatchID      int64  `json:"match_id"`
	StartTime    int64  `json:"start_time"` // unix seconds
	Duration     int    `json:"duration"`   // seconds
	RadiantName  string `json:"radiant_name"`
	DireName     string `json:"dire_name"`
	LeagueName   string `json:"league_name"`
	RadiantScore int    `json:"radiant_score"`
	DireScore    int    `json:"dire_score"`
	RadiantWin   bool   `json:"radiant_win"`
}

// proResponse mirrors one row of OpenDota's /proMatches.
type proResponse struct {
	MatchID      steam.Int `json:"match_id"`
	StartTime    steam.Int `json:"start_time"`
	Duration     steam.Int `json:"duration"`
	RadiantName  string    `json:"radiant_name"`
	DireName     string    `json:"dire_name"`
	LeagueName   string    `json:"league_name"`
	RadiantScore steam.Int `json:"radiant_score"`
	DireScore    steam.Int `json:"dire_score"`
	RadiantWin   bool      `json:"radiant_win"`
}

type named struct {
	Name string `json:"name"`
}

// matchResponse mirrors the parts of OpenDota's /matches/{id} that we read.
// Steam.Int takes numbers and strings.
type matchResponse struct {
	MatchID      steam.Int `json:"match_id"`
	ReplayURL    string    `json:"replay_url"`
	Region       steam.Int `json:"region"`
	Cluster      steam.Int `json:"cluster"`
	ReplaySalt   steam.Int `json:"replay_salt"`
	StartTime    steam.Int `json:"start_time"`
	Duration     steam.Int `json:"duration"`
	RadiantName  string    `json:"radiant_name"`
	DireName     string    `json:"dire_name"`
	RadiantTeam  named     `json:"radiant_team"`
	DireTeam     named     `json:"dire_team"`
	League       named     `json:"league"`
	RadiantScore steam.Int `json:"radiant_score"`
	DireScore    steam.Int `json:"dire_score"`
	RadiantWin   bool      `json:"radiant_win"`
}
