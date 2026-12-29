// Package opendota looks up finished matches in the public OpenDota API.
package opendota

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ronaudinho/drt/internal/client/steam"
)

const (
	DefaultBaseURL = "https://api.opendota.com/api"

	requestTimeout = 30 * time.Second
	// A fully parsed match is a few MB at most.
	maxResponseSize = 32 << 20
	userAgent       = "drt"
)

// Errors to test with errors.Is. Their text is meant to be shown to the user.
// A cancelled context is returned as the context's own error instead.
var (
	ErrMatchNotFound      = errors.New("match not found on OpenDota: check the match ID (a match that just ended can take a few minutes to appear)")
	ErrReplayNotAvailable = errors.New("replay is not available yet: try again in a few minutes")
	ErrRateLimited        = errors.New("too many requests to OpenDota: wait a minute and try again")
	ErrNetwork            = errors.New("could not reach OpenDota: check your internet connection")
	// ErrFetchMatchDetail covers every other bad answer, such as a server error.
	ErrFetchMatchDetail = errors.New("OpenDota gave an unusable answer")
)

type API struct {
	httpClient *http.Client
	BaseURL    string
	maxSize    int64
}

func NewAPI(httpClient *http.Client, BaseURL string) *API {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: requestTimeout}
	}
	return &API{
		httpClient: httpClient,
		BaseURL:    strings.TrimRight(BaseURL, "/"),
		maxSize:    maxResponseSize,
	}
}

// NewDefaultAPI creates an API for the public OpenDota server.
func NewDefaultAPI() *API {
	return NewAPI(nil, DefaultBaseURL)
}

// FetchMatchDetail looks up one match. When the match exists but its replay
// does not yet, it returns the filled detail together with ErrReplayNotAvailable.
func (api *API) FetchMatchDetail(ctx context.Context, matchID int64) (MatchDetail, error) {
	if matchID <= 0 {
		return MatchDetail{}, ErrMatchNotFound
	}

	var fields map[string]json.RawMessage // refuses anything but an object
	if err := api.get(ctx, fmt.Sprintf("/matches/%d", matchID), &fields); err != nil {
		return MatchDetail{}, err
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return MatchDetail{}, fmt.Errorf("%w: %w", ErrFetchMatchDetail, err)
	}
	var m matchResponse
	if err := steam.Unmarshal(body, &m); err != nil {
		return MatchDetail{}, fmt.Errorf("%w: %w", ErrFetchMatchDetail, err)
	}
	// OpenDota sometimes reports a missing match as 200 with an error body.
	if m.MatchID == 0 {
		return MatchDetail{}, ErrMatchNotFound
	}

	d := MatchDetail{
		MatchID:      int64(m.MatchID),
		ReplayURL:    m.ReplayURL,
		Region:       int32(m.Region),
		Cluster:      int64(m.Cluster),
		ReplaySalt:   int64(m.ReplaySalt),
		StartTime:    int64(m.StartTime),
		Duration:     int(m.Duration),
		RadiantName:  firstName(m.RadiantName, m.RadiantTeam.Name),
		DireName:     firstName(m.DireName, m.DireTeam.Name),
		LeagueName:   firstName(m.League.Name),
		RadiantScore: int(m.RadiantScore),
		DireScore:    int(m.DireScore),
		RadiantWin:   m.RadiantWin,
	}
	if d.ReplayURL == "" && d.Cluster > 0 && d.ReplaySalt > 0 {
		domain := "valve.net"
		switch d.Cluster {
		case 413, 415, 417: // in China, as in OpenDota's own buildReplayUrl
			domain = "dota2.com.cn"
		}
		d.ReplayURL = fmt.Sprintf("http://replay%d.%s/570/%d_%d.dem.bz2", d.Cluster, domain, d.MatchID, d.ReplaySalt)
	}
	if d.ReplayURL == "" {
		return d, ErrReplayNotAvailable
	}
	return d, nil
}

// RecentPro lists the latest finished professional matches, newest first.
func (api *API) RecentPro(ctx context.Context) ([]ProMatch, error) {
	var rows []json.RawMessage
	if err := api.get(ctx, "/proMatches", &rows); err != nil {
		return nil, err
	}
	var matches []ProMatch
	for _, row := range rows {
		var m proResponse
		if err := steam.Unmarshal(row, &m); err != nil || m.MatchID == 0 {
			continue // one odd row must not hide the others
		}
		matches = append(matches, ProMatch{
			MatchID:      int64(m.MatchID),
			StartTime:    int64(m.StartTime),
			Duration:     int(m.Duration),
			RadiantName:  firstName(m.RadiantName),
			DireName:     firstName(m.DireName),
			LeagueName:   firstName(m.LeagueName),
			RadiantScore: int(m.RadiantScore),
			DireScore:    int(m.DireScore),
			RadiantWin:   m.RadiantWin,
		})
	}
	return matches, nil
}

func (api *API) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api.BaseURL+path, nil)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrFetchMatchDetail, err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")

	res, err := api.httpClient.Do(req)
	if err != nil {
		return networkError(ctx, err)
	}
	defer res.Body.Close()

	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return ErrMatchNotFound
	case http.StatusTooManyRequests:
		return ErrRateLimited
	default:
		return fmt.Errorf("%w: %s", ErrFetchMatchDetail, res.Status)
	}

	// Read one byte past the limit so that "too big" differs from "just fits".
	body, err := io.ReadAll(io.LimitReader(res.Body, api.maxSize+1))
	if err != nil {
		return networkError(ctx, err)
	}
	if int64(len(body)) > api.maxSize {
		return fmt.Errorf("%w: response is larger than %d bytes", ErrFetchMatchDetail, api.maxSize)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%w: %w", ErrFetchMatchDetail, err)
	}
	return nil
}

// networkError keeps "the user cancelled" apart from "the network failed".
func networkError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("%w: %w", ErrNetwork, err)
}

// firstName returns the first name that is not blank, trimmed.
func firstName(names ...string) string {
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			return n
		}
	}
	return ""
}
