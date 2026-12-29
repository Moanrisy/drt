# Terminal Dota 2 viewer: design

**Why:** watch Dota 2 at work in a terminal without it looking like a game.
**Goals:** one Bubble Tea app, tabs Live and Replays, sharing one viewer: map with 10 heroes, sortable stats like the Dota client, timeline, boss key.
**Non-goals:** spells/creep simulation, launching the Dota client, audio.
**Anti-goals:** flashy by default; crashing or hanging on a bad match ID, network failure or small terminal.

## Behaviour (approved)
- Map: heroes as coloured dots with initials by default; one key switches to hero faces. Towers, dead heroes, team colours, hero selection with details.
- Stats: net worth, K/D/A, gold, last hits/denies, GPM/XPM, level, items; a key sorts, another reverses.
- Replays: enter a match ID or open a local file. Pause, speed, seek along the timeline, jump to next/previous kill.
- Live: list of top matches without a key (OpenDota). With a free Steam key: positions and full stats, about 2 minutes behind, updates every few seconds; heroes glide between updates. Without a key: basic scoreboard only, and the app says so.
- Boss key: instantly shows a fake build log; pressing it again returns.

## Approaches
1. **One recorded timeline fed by both replay and live (picked).** Viewer is written once; seeking is free. Costs parsing a replay up front.
2. Stream-parse replays while watching: starts sooner, but seeking backwards needs a re-parse.
3. Read from the running Dota client: richest live data, but the game must be open on screen, which defeats the purpose.

## Found while building
- Valve's `.dem.bz2` files now contain zstd data. Detect compression by content, never by name.
- Go is installed per-user from the official zip (the installer needs admin approval).
