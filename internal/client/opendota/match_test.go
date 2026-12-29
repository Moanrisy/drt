package opendota

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func serve(t *testing.T, status int, body string) *API {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return NewAPI(srv.Client(), srv.URL)
}

func TestFetchMatchDetail(t *testing.T) {
	api := serve(t, 200, `{"match_id":42,"replay_url":"http://replay1.valve.net/570/42_7.dem.bz2",
		"region":3,"cluster":1,"replay_salt":7,"start_time":100,"duration":2004,
		"radiant_name":"A","radiant_team":{"name":"ignored"},"dire_team":{"name":" B "},
		"league":{"name":"L"},"radiant_score":32,"dire_score":17,"radiant_win":true}`)
	d, err := api.FetchMatchDetail(context.Background(), 42)
	require.NoError(t, err)
	assert.Equal(t, MatchDetail{
		MatchID: 42, ReplayURL: "http://replay1.valve.net/570/42_7.dem.bz2", Region: 3, Cluster: 1, ReplaySalt: 7,
		StartTime: 100, Duration: 2004, RadiantName: "A", DireName: "B", LeagueName: "L",
		RadiantScore: 32, DireScore: 17, RadiantWin: true,
	}, d)
}

func TestFetchMatchDetailReplayURL(t *testing.T) {
	d, err := serve(t, 200, `{"match_id":42,"replay_url":null,"cluster":153,"replay_salt":9}`).
		FetchMatchDetail(context.Background(), 42)
	require.NoError(t, err)
	assert.Equal(t, "http://replay153.valve.net/570/42_9.dem.bz2", d.ReplayURL)

	d, err = serve(t, 200, `{"match_id":42,"cluster":153,"replay_salt":null,"league":null}`).
		FetchMatchDetail(context.Background(), 42)
	assert.ErrorIs(t, err, ErrReplayNotAvailable)
	assert.Equal(t, int64(42), d.MatchID)
}

func TestFetchMatchDetailErrors(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"not found", 404, `{"error":"Not Found"}`, ErrMatchNotFound},
		{"not found as 200", 200, `{"error":"Not Found"}`, ErrMatchNotFound},
		{"rate limited", 429, `{}`, ErrRateLimited},
		{"server error", 500, ``, ErrFetchMatchDetail},
		{"not json", 200, `<html>`, ErrFetchMatchDetail},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := serve(t, tt.status, tt.body).FetchMatchDetail(context.Background(), 42)
			assert.ErrorIs(t, err, tt.want)
		})
	}

	_, err := NewDefaultAPI().FetchMatchDetail(context.Background(), 0)
	assert.ErrorIs(t, err, ErrMatchNotFound)
}

func TestResponseSizeLimit(t *testing.T) {
	api := serve(t, 200, `{"match_id":42,"pad":"`+strings.Repeat("x", 100)+`"}`)
	api.maxSize = 50
	_, err := api.FetchMatchDetail(context.Background(), 42)
	assert.ErrorIs(t, err, ErrFetchMatchDetail)
}

func TestNetworkErrors(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	_, err := NewAPI(nil, srv.URL).RecentPro(context.Background())
	assert.ErrorIs(t, err, ErrNetwork)

	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer slow.Close()
	defer close(release)

	_, err = NewAPI(&http.Client{Timeout: 50 * time.Millisecond}, slow.URL).RecentPro(context.Background())
	assert.ErrorIs(t, err, ErrNetwork, "our own timeout is a network problem")

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err = NewAPI(nil, slow.URL).RecentPro(ctx)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.NotErrorIs(t, err, ErrNetwork)
}

func TestRecentPro(t *testing.T) {
	got, err := serve(t, 200, `[{"match_id":9,"start_time":5,"duration":60,"radiant_name":"A","dire_name":null,
		"league_name":"EPL ","radiant_score":1,"dire_score":2,"radiant_win":false}]`).RecentPro(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []ProMatch{{MatchID: 9, StartTime: 5, Duration: 60, RadiantName: "A",
		LeagueName: "EPL", RadiantScore: 1, DireScore: 2}}, got)
}

func TestOddTypes(t *testing.T) {
	d, err := serve(t, 200, `{"match_id":"42","cluster":"413","replay_salt":9,"region":"eu","radiant_name":5,"radiant_win":null,"dire_name":"B"}`).
		FetchMatchDetail(context.Background(), 42)
	require.NoError(t, err)
	assert.Equal(t, int64(42), d.MatchID)
	assert.Equal(t, "B", d.DireName)
	assert.Equal(t, "http://replay413.dota2.com.cn/570/42_9.dem.bz2", d.ReplayURL, "clusters in China")

	_, err = serve(t, 200, `[]`).FetchMatchDetail(context.Background(), 42)
	assert.ErrorIs(t, err, ErrFetchMatchDetail)

	got, err := serve(t, 200, `[{"match_id":"9","duration":"60","radiant_name":7},"odd",{},null,{"match_id":8}]`).RecentPro(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []ProMatch{{MatchID: 9, Duration: 60}, {MatchID: 8}}, got)
	_, err = serve(t, 200, `{"error":"x"}`).RecentPro(context.Background())
	assert.ErrorIs(t, err, ErrFetchMatchDetail)
}
