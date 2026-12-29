package valve

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const replayPath = "/570/123_456.dem.bz2"

// serve starts a server and a Replay that is allowed to talk to it.
func serve(t *testing.T, h http.HandlerFunc) (*Replay, string) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	r := NewDefaultReplay()
	r.allowHost = func(host string) bool { return host == "127.0.0.1" }
	return r, srv.URL + replayPath
}

func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries, "nothing may be left behind")
}

func TestDownload(t *testing.T) {
	data := bytes.Repeat([]byte("PBDEMS2\x00"), 50_000)
	requests := 0
	r, url := serve(t, func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodGet {
			requests++
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Write(data)
	})
	dir := filepath.Join(t.TempDir(), "new", "dir")

	var calls [][2]int64
	p, err := r.Download(context.Background(), url, dir, func(done, total int64) {
		calls = append(calls, [2]int64{done, total})
	})
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "123_456.dem.bz2"), p)
	got, err := os.ReadFile(p)
	require.NoError(t, err)
	assert.True(t, bytes.Equal(data, got))

	size := int64(len(data))
	assert.Equal(t, [2]int64{0, size}, calls[0])
	assert.Equal(t, [2]int64{size, size}, calls[len(calls)-1])
	entries, _ := os.ReadDir(dir)
	assert.Len(t, entries, 1, "no .part left")

	_, err = r.Download(context.Background(), url, dir, nil)
	assert.NoError(t, err)
	assert.Equal(t, 1, requests, "a replay on disk is not downloaded again")
}

func TestDownloadUnknownSizeIsThrottled(t *testing.T) {
	r, url := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("PBDEMS2"))
		for range 200 {
			w.Write([]byte("chunk"))
			w.(http.Flusher).Flush()
		}
	})
	calls := 0
	start := time.Now()
	_, err := r.Download(context.Background(), url, t.TempDir(), func(_, total int64) {
		calls++
		assert.Equal(t, int64(-1), total)
	})
	require.NoError(t, err)
	assert.LessOrEqual(t, calls, 2+int(time.Since(start)/progressInterval))
}

func TestDownloadFailuresLeaveNothing(t *testing.T) {
	for _, tt := range []struct {
		name string
		h    http.HandlerFunc
		want error
	}{
		{"expired", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(404) }, ErrReplayExpired},
		{"server error", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(502) }, ErrDownloadReplay},
		{"empty", func(http.ResponseWriter, *http.Request) {}, ErrDownloadReplay},
		{"web page", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte("<html>log in</html>"))
		}, ErrDownloadReplay},
		{"login page without a type", func(w http.ResponseWriter, _ *http.Request) {
			w.Header()["Content-Type"] = nil
			w.Write([]byte("<html>log in</html>"))
		}, ErrDownloadReplay},
		{"cut short", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			w.Write([]byte("only this"))
		}, ErrDownloadReplay},
		{"redirect elsewhere", func(w http.ResponseWriter, req *http.Request) {
			http.Redirect(w, req, "http://example.com/1.dem", http.StatusFound)
		}, ErrInvalidURL},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, url := serve(t, tt.h)
			dir := t.TempDir()
			_, err := r.Download(context.Background(), url, dir, nil)
			assert.ErrorIs(t, err, tt.want)
			assertEmptyDir(t, dir)
		})
	}
}

// hang sends a little data and then nothing until the client goes away.
func hang(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Length", "100")
	w.Write([]byte("start"))
	w.(http.Flusher).Flush()
	<-req.Context().Done()
}

func TestDownloadStall(t *testing.T) {
	r, url := serve(t, hang)
	r.stall = 100 * time.Millisecond
	dir := t.TempDir()
	_, err := r.Download(context.Background(), url, dir, nil)
	assert.ErrorIs(t, err, ErrStalled)
	assertEmptyDir(t, dir)
}

func TestSlowDownloadIsNotAStall(t *testing.T) {
	r, url := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("PBDEMS2"))
		for range 8 {
			w.Write([]byte("x"))
			w.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
		}
	})
	r.stall = 500 * time.Millisecond // shorter than the whole download
	_, err := r.Download(context.Background(), url, t.TempDir(), nil)
	assert.NoError(t, err)
}

func TestDownloadCancel(t *testing.T) {
	r, url := serve(t, hang)
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := r.Download(ctx, url, dir, func(int64, int64) { cancel() })
	assert.ErrorIs(t, err, context.Canceled)
	assertEmptyDir(t, dir)
}

func TestStalePartsAreRemoved(t *testing.T) {
	r, url := serve(t, func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("PBDEMS2")) })
	dir := t.TempDir()
	old, fresh := filepath.Join(dir, "1.dem.bz2.1.part"), filepath.Join(dir, "2.dem.bz2.2.part")
	require.NoError(t, os.WriteFile(old, nil, 0o600))
	require.NoError(t, os.WriteFile(fresh, nil, 0o600))
	past := time.Now().Add(-2 * stalePartAge)
	require.NoError(t, os.Chtimes(old, past, past))

	_, err := r.Download(context.Background(), url, dir, nil)
	require.NoError(t, err)
	assert.NoFileExists(t, old)
	assert.FileExists(t, fresh)
}

func TestFileName(t *testing.T) {
	r := NewDefaultReplay()
	for _, good := range []string{
		"http://replay153.valve.net/570/7132230434_1635105612.dem.bz2",
		"http://replay413.dota2.com.cn/570/1_2.dem.bz2",
		"https://REPLAY1.Valve.Net/570/1_2.dem.zst?x=/../a",
	} {
		_, err := r.fileName(good)
		assert.NoError(t, err, good)
	}
	for _, bad := range []string{
		"", "::", "1_2.dem.bz2",
		"ftp://replay1.valve.net/570/1_2.dem.bz2",
		"file:///570/1_2.dem.bz2",
		"http://evildota2.com.cn/570/1_2.dem.bz2",
		"http://valve.net/570/1_2.dem.bz2",
		"http://evilvalve.net/570/1_2.dem.bz2",
		"http://replay1.valve.net.evil.com/570/1_2.dem.bz2",
		"http://replay1.valve.net@evil.com/570/1_2.dem.bz2",
		"http://replay153.valve.net/570",
		"http://replay1.valve.net/570/..",
		"http://replay1.valve.net/570/..%5C1_2.dem.bz2",
		"http://replay1.valve.net/570/1_2.dem.bz2%00",
		"http://replay1.valve.net/570/1:2.dem",
		"http://replay1.valve.net/570/CON.dem",
		"http://replay1.valve.net/570/1_2.exe",
	} {
		_, err := r.fileName(bad)
		assert.ErrorIs(t, err, ErrInvalidURL, bad)
	}
}

// A file someone copied here half finished, or that a crash left unwritten.
func TestIncompleteFileOnDisk(t *testing.T) {
	full := []byte("BZh the whole replay")
	for _, tt := range []struct {
		name  string
		h     http.HandlerFunc
		fresh bool
	}{
		{"replaced", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", strconv.Itoa(len(full)))
			w.Write(full)
		}, true},
		{"expired", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(404) }, false},
		{"size unknown", func(w http.ResponseWriter, _ *http.Request) { w.(http.Flusher).Flush(); w.Write(full) }, false},
		{"login page", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Length", "6")
			w.Write([]byte("<html>"))
		}, false},
		{"download fails", func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("Content-Length", strconv.Itoa(len(full)))
			w.Write(full[:5])
		}, false},
		{"hangs", func(_ http.ResponseWriter, req *http.Request) { <-req.Context().Done() }, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, url := serve(t, tt.h)
			r.check = 200 * time.Millisecond
			dir := t.TempDir()
			dst := filepath.Join(dir, "123_456.dem.bz2")
			require.NoError(t, os.WriteFile(dst, []byte("BZh half"), 0o600))
			p, err := r.Download(context.Background(), url, dir, nil)
			require.NoError(t, err)
			require.Equal(t, dst, p)
			b, err := os.ReadFile(p)
			require.NoError(t, err)
			assert.Equal(t, tt.fresh, bytes.Equal(b, full))
			entries, _ := os.ReadDir(dir)
			assert.Len(t, entries, 1)
		})
	}

	r, url := serve(t, hang)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "123_456.dem.bz2"), []byte("BZh half"), 0o600))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := r.Download(ctx, url, dir, nil)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestFindSkipsEmptyFiles(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "5_1.dem.bz2"), nil, 0o600))
	_, ok := Find(dir, 5)
	assert.False(t, ok)
}
