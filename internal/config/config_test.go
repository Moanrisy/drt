package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// sandbox points every per-user folder at a temp dir on all platforms.
func sandbox(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, k := range []string{"AppData", "LocalAppData", "HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(k, dir)
	}
	t.Setenv(envKey, "")
	t.Setenv(envDir, "")
	p, err := Path()
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(p, dir), "test would touch real settings: %s", p)
	return p
}

func TestLoadWithoutFile(t *testing.T) {
	sandbox(t)
	c, err := Load()
	require.NoError(t, err)
	require.Empty(t, c.SteamKey)
	require.Equal(t, filepath.Join("drt", "replays"), lastTwo(c.ReplayDir))
}

func lastTwo(p string) string {
	return filepath.Join(filepath.Base(filepath.Dir(p)), filepath.Base(p))
}

func TestSaveThenLoad(t *testing.T) {
	path := sandbox(t)
	require.NoError(t, Save(Config{SteamKey: "one", ReplayDir: "a"}))
	want := Config{SteamKey: "two", ReplayDir: "b"}
	require.NoError(t, Save(Config{SteamKey: " two\n", ReplayDir: "b"}))
	got, err := Load()
	require.NoError(t, err)
	require.Equal(t, want, got)

	files, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	require.Len(t, files, 1, "temp file left behind")
	if runtime.GOOS != "windows" {
		st, err := os.Stat(path)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), st.Mode().Perm())
	}
}

func TestDamagedFile(t *testing.T) {
	path := sandbox(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(`{"steam_api_key":"SECRET", oops`), 0o600))
	c, err := Load()
	require.ErrorContains(t, err, "damaged")
	require.ErrorContains(t, err, path)
	require.NotContains(t, err.Error(), "SECRET")
	require.NotEmpty(t, c.ReplayDir)
	require.NoError(t, Save(Config{SteamKey: "k"}))
	c, err = Load()
	require.NoError(t, err)
	require.Equal(t, "k", c.SteamKey)
}

func TestEnvOverridesAreNotSaved(t *testing.T) {
	path := sandbox(t)
	require.NoError(t, Save(Config{SteamKey: "file", ReplayDir: "filedir"}))
	t.Setenv(envKey, "envkey")
	t.Setenv(envDir, "envdir")
	c, err := Load()
	require.NoError(t, err)
	require.Equal(t, Config{SteamKey: "envkey", ReplayDir: "envdir"}, c)

	require.NoError(t, Save(c))
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NotContains(t, string(b), "env")
	require.Contains(t, string(b), "filedir")
}

// Windows editors and PowerShell put a byte order mark in front.
func TestFileWithByteOrderMark(t *testing.T) {
	path := sandbox(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte("\ufeff"+`{"steam_api_key":"k","replay_dir":"d"}`), 0o600))
	c, err := Load()
	require.NoError(t, err)
	require.Equal(t, Config{SteamKey: "k", ReplayDir: "d"}, c)
}
