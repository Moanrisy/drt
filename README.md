# drt

Watch Dota 2 replays and live matches in a terminal.

## Build

Needs Go 1.26 or newer.

```
go build -o build/drt.exe ./cmd/drt
```

For Linux, from any system (use `arm64` for ARM machines):

```
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o build/drt-linux-amd64 ./cmd/drt
```

In PowerShell, set the three variables first, such as `$env:GOOS = "linux"`.

Use a terminal with 24-bit colour, such as Windows Terminal. 120x40 or larger is comfortable; 80x24 works.

With Windows Terminal 1.22 or newer, or another terminal with sixel graphics, the hero icons are real images; elsewhere they are drawn with
coloured blocks. Colours follow the terminal's light or dark background. To override what was
detected, set `DRT_PICTURES` to `1` or `0` and `DRT_THEME` to `light` or `dark`.

## Use

```
drt                  pick a live match or a replay
drt 9177648978       open a match by ID, downloading it if needed
drt match.dem        open a replay file
drt -demo            made-up match, no network needed
```

Valve deletes old replays, so only recent matches can be downloaded.

### Live matches

Without a key you get teams, heroes, score and gold lead, updated every few minutes.
For positions and player stats, press `k` on the Live tab and add a free
[Steam Web API key](https://steamcommunity.com/dev/apikey), or set `STEAM_API_KEY`.
Live data runs behind the real match: about two minutes for ranked games, up to 15 for some
tournaments. It has no health, mana or GPM/XPM.

### Keys in a match

| Key | Action |
|---|---|
| `b` | hide everything behind a fake build log; again to return |
| `space` | pause |
| `←` `→` / shift | 10 seconds / 1 minute |
| `[` `]` | previous / next kill |
| `+` `-` | speed, 0.5x to 16x |
| `s`, `1`-`7`, `r` | sort column, pick column, reverse |
| `↑` `↓` | select a hero |
| `f` | minimap hero icons or dots |
| `m` `t` `l` | map only, stats only, event log |
| `G` / End | end of replay, or back to live |
| `?` | help |
| `q` | leave the match |

The timeline can also be clicked or dragged.

## Code

- `internal/game`: the recorded match that everything reads or writes
- `internal/replay`: replay files to `game.Timeline`, using [manta](https://github.com/dotabuff/manta)
- `internal/live`, `internal/client`: live feed, match lookup, downloads
- `internal/ui`: the app, with the match screen in `viewer`

`go test ./...` needs no network. Network tests: `go test -tags integration ./internal/...`.
To test against a real replay, set `DRT_TEST_REPLAY` (and `DRT_TEST_MATCH` to its OpenDota JSON).

Hero images belong to Valve. This project is not affiliated with Valve.
