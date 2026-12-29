// Package config stores user settings.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	envKey = "STEAM_API_KEY"
	envDir = "DRT_REPLAY_DIR"
)

// Config holds user settings. STEAM_API_KEY and DRT_REPLAY_DIR override the file.
type Config struct {
	SteamKey  string `json:"steam_api_key"`
	ReplayDir string `json:"replay_dir"`
}

// Path is where the settings file lives (os.UserConfigDir()/drt/config.json).
func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("find settings folder: %w", err)
	}
	return filepath.Join(dir, "drt", "config.json"), nil
}

// Load returns defaults when there is no file yet. ReplayDir is always set,
// even when the file cannot be read and an error is returned.
func Load() (Config, error) {
	c, err := readFile()
	if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
		c.SteamKey = v
	}
	if v := strings.TrimSpace(os.Getenv(envDir)); v != "" {
		c.ReplayDir = v
	}
	if c.ReplayDir == "" {
		c.ReplayDir = defaultReplayDir()
	}
	return c, err
}

// readFile returns only what the file says, and a zero Config on any error.
func readFile() (Config, error) {
	path, err := Path()
	if err != nil {
		return Config{}, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("read settings: %w", err)
	}
	b = bytes.TrimPrefix(b, []byte("\ufeff")) // Windows editors add it
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return Config{}, fmt.Errorf("settings file %s is damaged, using defaults: %w", path, err)
	}
	c.SteamKey = strings.TrimSpace(c.SteamKey)
	c.ReplayDir = strings.TrimSpace(c.ReplayDir)
	return c, nil
}

func defaultReplayDir() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "drt", "replays")
}

// Save writes the settings file, readable only by the user where supported.
// A value that merely repeats an environment override is not written: the
// key someone chose to pass by environment should not end up on disk.
func Save(c Config) error {
	path, err := Path()
	if err != nil {
		return err
	}
	c.SteamKey = strings.TrimSpace(c.SteamKey)
	old, _ := readFile() // a damaged file is replaced
	if v := strings.TrimSpace(os.Getenv(envKey)); v != "" && v == c.SteamKey {
		c.SteamKey = old.SteamKey
	}
	if v := strings.TrimSpace(os.Getenv(envDir)); v != "" && v == c.ReplayDir {
		c.ReplayDir = old.ReplayDir
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := writeAtomic(path, append(b, '\n')); err != nil {
		return fmt.Errorf("save settings: %w", err)
	}
	return nil
}

// writeAtomic replaces path in one step, so a crash cannot leave half a file.
func writeAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".config-*.tmp") // created with mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // no effect once renamed
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
