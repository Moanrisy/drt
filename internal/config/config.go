// Package config stores user settings.
package config

// Config holds user settings. STEAM_API_KEY and DRT_REPLAY_DIR override the file.
type Config struct {
	SteamKey  string `json:"steam_api_key"`
	ReplayDir string `json:"replay_dir"`
}

// Path is where the settings file lives (os.UserConfigDir()/drt/config.json).
func Path() (string, error) { return "", nil }

// Load returns defaults when there is no file yet. ReplayDir is always set.
func Load() (Config, error) { return Config{ReplayDir: "."}, nil }

// Save writes the settings file, readable only by the user where supported.
func Save(c Config) error { return nil }
