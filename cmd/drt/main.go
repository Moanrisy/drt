// Command drt shows match replays and live matches in the terminal.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/term"

	"github.com/ronaudinho/drt/internal/client/opendota"
	"github.com/ronaudinho/drt/internal/client/valve"
	"github.com/ronaudinho/drt/internal/config"
	"github.com/ronaudinho/drt/internal/game"
	"github.com/ronaudinho/drt/internal/live"
	"github.com/ronaudinho/drt/internal/replay"
	"github.com/ronaudinho/drt/internal/ui"
)

// version can be set with -ldflags "-X main.version=1.2.3".
var version = ""

const usage = `drt shows match replays and live matches in the terminal.

Usage:
  drt                  pick a live match or a replay
  drt 9177648978       open a match by its ID, downloading it if needed
  drt match.dem        open a replay file (.dem, .dem.bz2)
  drt -demo            play a made-up match, no network needed
  drt -version         print the version

Press b at any time to hide the match behind a build log, and b again to
return. While typing in a text field, use ctrl+b.

Settings from the environment:
  STEAM_API_KEY        free key for live positions and stats
  DRT_REPLAY_DIR       folder where replays are kept
  DRT_PICTURES         1 or 0 to force real hero icons on or off
  DRT_THEME            light or dark, if the colours do not suit the terminal
`

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	o, done, err := parseArgs(args, stdout)
	if err != nil {
		fmt.Fprintf(stderr, "drt: %v\nRun \"drt -h\" for help.\n", err)
		return 2
	}
	if done {
		return 0
	}
	if f, ok := stdout.(*os.File); ok && !term.IsTerminal(f.Fd()) {
		// Without this the program would run unseen, for example in Git Bash's
		// own window, which is not a real console on Windows.
		fmt.Fprintln(stderr, "drt: this is not a terminal drt can draw in; try Windows Terminal")
		return 1
	}
	cfg, err := config.Load()
	if err != nil {
		o.Warning = err.Error() // cfg still has usable defaults
	}
	adaptToTerminal()
	// Bubble Tea puts the terminal back on a normal exit, error or panic.
	p := tea.NewProgram(ui.New(deps(cfg), o), tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithOutput(frameWriter{os.Stdout}))
	last, err := p.Run()
	if m, ok := last.(ui.Model); ok {
		m.Close()
	}
	if err != nil && !errors.Is(err, tea.ErrInterrupted) {
		fmt.Fprintf(stderr, "drt: %v\n", err)
		return 1
	}
	return 0
}

// parseArgs reports done when it has already printed all there is to say.
func parseArgs(args []string, stdout io.Writer) (o ui.Options, done bool, err error) {
	fs := flag.NewFlagSet("drt", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	demo := fs.Bool("demo", false, "")
	showVersion := fs.Bool("version", false, "")
	switch err := fs.Parse(args); {
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprint(stdout, usage)
		return o, true, nil
	case err != nil:
		return o, false, err
	}
	switch {
	case *showVersion:
		fmt.Fprintln(stdout, "drt", versionText())
		return o, true, nil
	case fs.NArg() > 1:
		return o, false, errors.New("give one match ID or file; put quotes around a path with spaces")
	case *demo && fs.NArg() > 0:
		return o, false, errors.New("-demo does not take a match")
	case *demo:
		o.Timeline = game.Demo()
	}
	o.Open = fs.Arg(0)
	return o, false, nil
}

func versionText() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		return bi.Main.Version
	}
	return "(devel)"
}

func deps(cfg config.Config) ui.Deps {
	api, files, dir := opendota.NewDefaultAPI(), valve.NewDefaultReplay(), cfg.ReplayDir
	return ui.Deps{
		Live: live.New(cfg.SteamKey),
		SaveKey: func(key string) (ui.LiveService, error) {
			next := cfg
			next.SteamKey = key
			err := config.Save(next)
			// Same rule as config.Load, so that a restart changes nothing.
			if env := strings.TrimSpace(os.Getenv("STEAM_API_KEY")); env != "" && env != key {
				if err == nil {
					err = ui.ErrKeyFromEnv
				}
				return live.New(env), err
			}
			return live.New(key), err
		},
		ReplayDir: dir,
		Files:     func() ([]valve.File, error) { return valve.List(dir) },
		Find:      func(id int64) (valve.File, bool) { return valve.Find(dir, id) },
		RecentPro: api.RecentPro,
		Detail:    api.FetchMatchDetail,
		Download: func(ctx context.Context, url string, onProgress func(done, total int64)) (string, error) {
			return files.Download(ctx, url, dir, onProgress)
		},
		Parse: replay.Load,
	}
}
