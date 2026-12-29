package steam

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const secret = "SECRET+KEY/123"

func serve(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := New(secret)
	c.BaseURL = srv.URL
	return c
}

func TestGetRealtimeStats(t *testing.T) {
	body, err := os.ReadFile("testdata/realtime.json")
	require.NoError(t, err)
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/IDOTA2MatchStats_570/GetRealtimeStats/v1/", r.URL.Path)
		require.Equal(t, secret, r.URL.Query().Get("key"))
		require.Equal(t, "42", r.URL.Query().Get("server_steam_id"))
		w.Write(body)
	})
	s, err := c.GetRealtimeStats(context.Background(), "42")
	require.NoError(t, err)
	require.EqualValues(t, 4631221353, s.Match.ID())
	require.EqualValues(t, 1395, s.Match.GameTime)
	require.Len(t, s.Teams, 2)
	require.Len(t, s.Teams[1].Players, 5)
	require.EqualValues(t, 88, s.Teams[1].Players[0].HeroID)
	require.Len(t, s.Buildings, 36)
	require.NotEmpty(t, s.Graph.Gold)
}

func TestInt(t *testing.T) {
	for in, want := range map[string]Int{
		`90300731779014684`: 90300731779014684, `"90300731779014684"`: 90300731779014684,
		`null`: 0, `""`: 0, `"abc"`: 0, `{}`: 0, `"NaN"`: 0, `1e300`: 0, `-44`: -44, `12.0`: 12,
	} {
		var got Int
		require.NoError(t, json.Unmarshal([]byte(in), &got), in)
		require.Equal(t, want, got, in)
	}
}

func TestErrors(t *testing.T) {
	// Copied from the real server's answer to an invalid key.
	const badKey = `<h1>Forbidden</h1>Access is denied. Retrying will not help. Please verify your <pre>key=</pre> parameter.`
	for _, tc := range []struct {
		code int
		body string
		want error
	}{
		{403, badKey, ErrBadKey},
		{401, "", ErrBadKey},
		{403, "slow down", ErrThrottled},
		{429, "", ErrThrottled},
		{400, "", ErrUnavailable},
		{404, "", ErrUnavailable},
		{200, "", ErrUnavailable},
		{200, "{}", ErrUnavailable},
		{500, "", ErrNetwork},
	} {
		c := serve(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.code)
			io.WriteString(w, tc.body)
		})
		_, err := c.GetRealtimeStats(context.Background(), "1")
		require.ErrorIs(t, err, tc.want, "%d %q", tc.code, tc.body)
	}
	_, err := New(" ").GetRealtimeStats(context.Background(), "1")
	require.ErrorIs(t, err, ErrBadKey)
}

func TestKeyNeverLeaks(t *testing.T) {
	down := serve(t, func(http.ResponseWriter, *http.Request) {})
	down.BaseURL = "http://127.0.0.1:1"
	hangUp := serve(t, func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	echo := serve(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"match":{"game_time":%q}}`, r.URL.Query().Get("key"))
	})
	badURL := New(secret)
	badURL.BaseURL = "http://bad host\x7f"
	slow := serve(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	slow.http.Timeout = 30 * time.Millisecond

	for name, c := range map[string]*Client{"down": down, "hang up": hangUp, "echo": echo, "bad url": badURL, "timeout": slow} {
		_, err := c.GetRealtimeStats(context.Background(), "1")
		require.Error(t, err, name)
		require.NotContains(t, fmt.Sprintf("%v %+v %#v", err, err, err), "SECRET", name)
	}
	_, err := down.GetRealtimeStats(context.Background(), "1")
	require.ErrorIs(t, err, ErrNetwork)
}

func TestRedirectIsNotFollowed(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("followed a redirect, which leaks the key in Referer")
	}))
	defer other.Close()
	c := serve(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, http.StatusFound) })
	_, err := c.GetRealtimeStats(context.Background(), "1")
	require.ErrorIs(t, err, ErrNetwork)
}

func TestCancel(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err := c.GetRealtimeStats(ctx, "1")
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

// One odd field must cost that field only, not the whole answer.
func TestOddFieldsDegrade(t *testing.T) {
	get := func(body string) (*Stats, error) {
		c := serve(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) })
		return c.GetRealtimeStats(context.Background(), "1")
	}
	s, err := get(`{"match":{"match_id":"7","game_time":60,"game_state":"playing","league_id":{}},"buildings":{},"graph_data":[],
		"teams":[{"team_number":"2","team_name":5,"score":null,"players":[{"heroid":8,"level":[],"x":"0.1","y":0.2,"items":null}]}]}`)
	require.NoError(t, err)
	require.EqualValues(t, 7, s.Match.ID())
	require.EqualValues(t, 60, s.Match.GameTime)
	require.Zero(t, s.Match.GameState)
	require.EqualValues(t, 2, s.Teams[0].Number)
	require.EqualValues(t, 8, s.Teams[0].Players[0].HeroID)
	require.Equal(t, .2, s.Teams[0].Players[0].Y)

	// Without game_time a match would stand still at 0:00.
	s, err = get(`{"match":{"timestamp":300},"teams":[{}]}`)
	require.NoError(t, err)
	require.EqualValues(t, 300, s.Match.GameTime)
	for _, body := range []string{`{"match":{},"teams":[{}]}`, `{"match":null,"teams":[{}]}`, `{"teams":[{}]}`, `[]`, `null`} {
		_, err = get(body)
		require.ErrorIs(t, err, ErrUnavailable, body)
	}
}
