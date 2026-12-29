package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ronaudinho/drt/internal/client/opendota"
	"github.com/ronaudinho/drt/internal/game"
)

// job opens one replay. The worker stores its progress and each redraw reads
// it, so neither ever waits for the other.
type job struct {
	id     int
	title  atomic.Pointer[string]
	cancel context.CancelFunc
	stage  atomic.Int32
	done   atomic.Int64
	total  atomic.Int64 // 0 or less when unknown
}

type jobDoneMsg struct {
	id  int
	tl  *game.Timeline
	err error
}

const (
	stageLookup = iota
	stageDownload
	stageParse
)

func (j *job) enter(stage int32, total int64) {
	j.done.Store(0)
	j.total.Store(total)
	j.stage.Store(stage)
}

func (m *Model) open(t target, title string) tea.Cmd {
	r := &m.replays
	if r.job != nil {
		r.cancelJob()
	}
	ctx, cancel := context.WithCancel(context.Background())
	j := &job{id: m.newID(), cancel: cancel}
	j.title.Store(&title)
	r.job, r.err = j, ""
	d := m.deps
	return func() tea.Msg {
		defer cancel()
		tl, err := j.run(ctx, d, t)
		return jobDoneMsg{j.id, tl, err}
	}
}

// cancelJob forgets the job at once; its result, whenever it comes, no
// longer matches and is dropped.
func (r *replaysTab) cancelJob() {
	r.job.cancel()
	r.job = nil
}

// run does the slow part, off the UI goroutine. Its errors are shown as is.
func (j *job) run(ctx context.Context, d Deps, t target) (tl *game.Timeline, err error) {
	// A damaged file must not take the program down with it.
	defer func() {
		if p := recover(); p != nil {
			tl, err = nil, fmt.Errorf("Could not open the match: %s", clean(fmt.Sprint(p)))
		}
	}()
	path := t.path
	var detail opendota.MatchDetail
	if path == "" {
		if f, ok := d.Find(t.id); ok {
			path = f.Path
		}
	}
	if path == "" {
		detail, err = d.Detail(ctx, t.id)
		about := fmt.Sprintf("Match %d", t.id)
		if detail.RadiantName != "" || detail.DireName != "" {
			title := versus(detail.RadiantName, detail.DireName)
			j.title.Store(&title) // the UI reads it from now on, so never change it
			about = title
		}
		if err != nil {
			if detail.Duration > 0 {
				about += fmt.Sprintf(" (%d-%d, %s)", detail.RadiantScore, detail.DireScore, clock(detail.Duration))
			}
			return nil, fmt.Errorf("%s: %s", about, explain(err))
		}
		j.enter(stageDownload, 0)
		path, err = d.Download(ctx, detail.ReplayURL, func(done, total int64) {
			j.done.Store(done)
			j.total.Store(total)
		})
		if err != nil {
			return nil, errors.New(capital(explain(err)))
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	switch st, err := os.Stat(path); {
	case errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("File not found: %s", clean(path))
	case err != nil:
		return nil, fmt.Errorf("Could not open %s: %s", clean(path), explain(err))
	case st.IsDir():
		return nil, fmt.Errorf("That is a folder, not a replay file: %s", clean(path))
	}

	const whole = 1000
	j.enter(stageParse, whole)
	tl, err = d.Parse(ctx, path, func(f float64) { j.done.Store(int64(f * whole)) })
	if err == nil && (tl == nil || tl.Len() == 0) {
		err = errors.New("there is no match in it")
	}
	if err != nil {
		return nil, fmt.Errorf("Could not read the replay: %s. The file may be incomplete: %s. "+
			"Remove it and open the match again to download a new copy.",
			strings.TrimRight(explainFile(err), "."), clean(path))
	}
	nameTeams(tl, detail.RadiantName, detail.DireName, detail.LeagueName)
	return tl, nil
}

func (m *Model) jobDone(msg jobDoneMsg) tea.Cmd {
	r := &m.replays
	if r.job == nil || r.job.id != msg.id {
		return nil // cancelled or replaced
	}
	r.job = nil
	if msg.err != nil {
		if !errors.Is(msg.err, context.Canceled) {
			r.err = msg.err.Error()
		}
		return m.loadFiles() // the download itself may have worked
	}
	r.input.Reset()
	if p := r.proByID(msg.tl.Info().MatchID); p != nil {
		nameTeams(msg.tl, p.RadiantName, p.DireName, p.LeagueName)
	}
	return m.show(msg.tl, msg.id, func() {})
}

// nameTeams fills in what the replay file itself does not say.
func nameTeams(tl *game.Timeline, radiant, dire, league string) {
	info := tl.Info()
	if info.RadiantName == "" && info.DireName == "" {
		info.RadiantName, info.DireName = clean(radiant), clean(dire)
	}
	if info.League == "" {
		info.League = clean(league)
	}
	tl.SetInfo(info)
}

// fileName also understands Windows paths when not on Windows.
func fileName(path string) string {
	return clean(filepath.Base(strings.ReplaceAll(path, `\`, "/")))
}

func (j *job) view(w, h int) []string {
	bw := min(w-4, 60)
	done, total := j.done.Load(), j.total.Load()
	f := 0.0
	if total > 0 {
		f = float64(done) / float64(total)
	}
	what, amount := "Looking up the match", ""
	switch j.stage.Load() {
	case stageDownload:
		what, amount = "Downloading", bytesText(done)
		if total > 0 {
			amount += " of " + bytesText(total)
		}
	case stageParse:
		what, amount = "Reading the replay", fmt.Sprintf("%.0f%%", min(1, f)*100)
	}
	return centered([]string{
		fit(boldStyle.Render(*j.title.Load()), bw), "",
		progressBar(f, bw),
		spread(mutedStyle.Render(what), mutedStyle.Render(amount), bw),
	}, w, h)
}
