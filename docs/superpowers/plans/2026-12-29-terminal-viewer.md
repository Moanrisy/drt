# Terminal viewer implementation plan

**Goal:** the viewer in `docs/superpowers/specs/2026-12-29-terminal-viewer-design.md`.
**Architecture:** `internal/game.Timeline` is the shared contract. Producers (`replay`, `live`) append snapshots; the UI reads `At(t)`.
**Tech:** Go, Bubble Tea v1, Lip Gloss v1, manta v1.5.2, klauspost/compress.

## Global constraints
- Windows Terminal first; must also work on 80x24. No panic on any size.
- Strings returned by renderers fit exactly the requested width/height in cells.
- Snapshots, item slices and building slices are immutable once appended.
- Unit tests need no network. Network tests use the `integration` build tag.
- API keys never appear in errors, logs or the repo.

## Tasks (parallel; each owns only its directories)
- [ ] 1 Replay parser: `internal/replay`. Checked against OpenDota for match 9177648978.
- [ ] 2 Data clients: `internal/client/*`, `internal/config`, `internal/live`.
- [ ] 3 Map and faces: `internal/ui/mapview`, face assets in `internal/heroes`.
- [ ] 4 Panels: `internal/ui/panels` (header, stats table, detail, timeline bar, events, boss screen).
- [ ] 5 App shell: `internal/ui`, `cmd/drt`.
- [ ] 6 Integration, real-replay run, review, README.

## Review focus
- Bad/expired match ID or missing replay: message, not exit.
- Interrupted download: no partial file mistaken for a replay.
- Truncated/corrupt replay: error, or keep what parsed; never a hang.
- Terminal resized very small: "terminal too small", never a panic.
- Live feed stalls, repeats or goes backwards in time: keeps last state.
