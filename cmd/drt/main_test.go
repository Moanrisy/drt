package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/ronaudinho/drt/internal/config"
	"github.com/ronaudinho/drt/internal/ui"
)

func TestSaveKey(t *testing.T) {
	dir := t.TempDir()
	// UserConfigDir reads one of these, depending on the system.
	t.Setenv("AppData", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("STEAM_API_KEY", "")
	key := strings.Repeat("a", 32)
	d := deps(config.Config{ReplayDir: dir})
	if d.Live.HasKey() {
		t.Fatal("starts without a key")
	}
	if svc, err := d.SaveKey(key); err != nil || !svc.HasKey() {
		t.Fatal("key does not take effect", err)
	}
	if c, err := config.Load(); err != nil || c.SteamKey != key {
		t.Fatal("key not stored", err)
	}
	t.Setenv("STEAM_API_KEY", strings.Repeat("b", 32))
	if _, err := d.SaveKey(key); !errors.Is(err, ui.ErrKeyFromEnv) {
		t.Fatal("must say that the environment wins, got", err)
	}
}

func TestArgs(t *testing.T) {
	var out, errOut bytes.Buffer
	for arg, want := range map[string]string{"-h": "Usage:", "-version": "drt "} {
		out.Reset()
		if code := run([]string{arg}, &out, &errOut); code != 0 || !strings.Contains(out.String(), want) {
			t.Errorf("%s: %d %q", arg, code, out.String())
		}
	}
	for _, bad := range [][]string{{"-nope"}, {"a", "b"}, {"-demo", "1"}} {
		errOut.Reset()
		if code := run(bad, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "drt -h") {
			t.Errorf("%v: %d %q", bad, code, errOut.String())
		}
	}
	if o, done, err := parseArgs([]string{"-demo"}, &out); done || err != nil || o.Timeline == nil {
		t.Error("-demo should give a match")
	}
	if o, done, err := parseArgs([]string{"123"}, &out); done || err != nil || o.Open != "123" {
		t.Error("match ID not passed on")
	}
}
