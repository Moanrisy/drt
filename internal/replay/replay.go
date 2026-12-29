// Package replay turns Dota 2 replay files into game timelines.
package replay

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/dotabuff/manta"
	"github.com/dotabuff/manta/dota"

	"github.com/ronaudinho/drt/internal/game"
)

// Load parses the replay at path (.dem, or bzip2/zstd compressed, detected by
// content). onProgress, if not nil, receives 0..1 from the calling goroutine.
//
// A replay that is cut short or damaged part-way still loads, up to the last
// good moment, with an EventOther at the end saying so.
func Load(ctx context.Context, path string, onProgress func(float64)) (*game.Timeline, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open replay: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("open replay: %w", err)
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("open replay: %s is not a file", path)
	}
	return load(ctx, f, filepath.Base(path), st.Size(), onProgress)
}

func load(ctx context.Context, r io.Reader, name string, size int64, onProgress func(float64)) (*game.Timeline, error) {
	in := &countingReader{ctx: ctx, r: r}
	demo, closeDemo, err := openDemo(in, size)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("read replay: %w", err)
	}
	defer closeDemo()

	last := 0.0
	step := func() error {
		if size > 0 && onProgress != nil {
			// Below 1 until the timeline is ready, in steps of half a percent.
			if f := min(float64(in.n.Load())/float64(size), .995); f >= last+.005 {
				last = f
				onProgress(f)
			}
		}
		return ctx.Err()
	}

	c, err := parse(demo, step)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if len(c.snaps) == 0 {
		if err == nil || errors.Is(err, io.ErrUnexpectedEOF) {
			err = errors.New("the file ends before the match starts")
		}
		return nil, fmt.Errorf("read replay: %w", err)
	}
	c.guessMatchID(name)
	tl := c.timeline()
	if onProgress != nil {
		onProgress(1)
	}
	return tl, nil
}

// parse runs the parser over a raw .dem stream. step is called once per
// server tick and stops the parse by returning an error. The collector is
// valid even when err is not nil.
func parse(demo io.Reader, step func() error) (c *collector, err error) {
	c = &collector{tickRate: 30, byEntity: map[*manta.Entity]*building{}}
	// manta recovers its own panics while parsing; this covers the rest.
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("damaged data: %v", r)
		}
	}()
	p, err := manta.NewStreamParser(demo)
	if err != nil {
		return c, err
	}
	c.p = p

	p.Callbacks.OnCSVCMsg_ServerInfo(func(m *dota.CSVCMsg_ServerInfo) error {
		if t := float64(m.GetTickInterval()); t > 0 {
			c.tickRate = 1 / t
		}
		return nil
	})
	p.OnEntity(c.onEntity)
	p.Callbacks.OnCDOTAUserMsg_ChatEvent(c.onChat)
	p.Callbacks.OnCDemoFileInfo(func(m *dota.CDemoFileInfo) error {
		c.info.MatchID = int64(m.GetGameInfo().GetDota().GetMatchId())
		return nil
	})
	// A tick message precedes its entity updates, so at this point the
	// entities hold the complete state of the previous tick.
	p.Callbacks.OnCNETMsg_Tick(func(m *dota.CNETMsg_Tick) error {
		if err := step(); err != nil {
			p.Stop()
			return err
		}
		c.endOfTick()
		c.tick = int(m.GetTick())
		return nil
	})
	if err = p.Start(); err == nil {
		c.eof = true
		c.endOfTick()
	}
	return c, err
}
