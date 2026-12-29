package panels

import (
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// The log is a chain of cycles: a change, a rebuild, tests, then a quiet wait.
// Everything in cycle n derives from n alone, so any moment can be drawn
// without keeping state or replaying the hours before it.
const (
	bossSlot   = 230 * time.Second         // average cycle length
	bossJitter = 100 * time.Second         // how far a cycle's start may drift
	bossMax    = 10 * 365 * 24 * time.Hour // keeps the arithmetic from overflowing
)

// bossLead is how much of the log has already happened at elapsed 0. It lands
// in the middle of the second cycle's build, so the screen opens in motion.
var bossLead = bossStart(1) + 4*time.Second

type bossLine struct {
	at   time.Duration // since the start of the cycle
	text string
	mark string // the part of text to colour, if any
	warn bool   // yellow instead of green
}

var (
	bossGood = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	bossWarn = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
)

// Boss is a believable build log that grows with elapsed time.
func Boss(elapsed time.Duration, w, h int) string {
	if w <= 0 || h <= 0 {
		return ""
	}
	now := min(max(elapsed, 0), bossMax) + bossLead
	n := int64(now / bossSlot)
	if bossStart(n) > now {
		n--
	}

	// Walk back from the newest line until the screen is full.
	rows := make([]string, 0, h)
	for ; n >= 0 && len(rows) < h; n-- {
		lines, start := bossCycle(n), bossStart(n)
		for i := len(lines) - 1; i >= 0 && len(rows) < h; i-- {
			if start+lines[i].at <= now {
				rows = append(rows, bossRender(lines[i], w))
			}
		}
	}
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	for len(rows) < h {
		rows = append(rows, strings.Repeat(" ", w))
	}
	return strings.Join(rows, "\n")
}

func bossRender(l bossLine, w int) string {
	text := l.text
	pad := max(w-len(text), 0) // the log is plain ASCII
	if l.mark != "" {
		style := bossGood
		if l.warn {
			style = bossWarn
		}
		text = strings.Replace(text, l.mark, style.Render(l.mark), 1)
	}
	return ansi.Truncate(text, w, "") + strings.Repeat(" ", pad)
}

// bossStart is when cycle n begins, counted from the start of the log.
func bossStart(n int64) time.Duration {
	if n <= 0 {
		return 0
	}
	drift := time.Duration(bossHash(fmt.Sprint("start", n))%1000) * bossJitter / 1000
	return time.Duration(n)*bossSlot + drift
}

func bossHash(s string) uint64 {
	f := fnv.New64a()
	f.Write([]byte(s))
	// FNV mixes its last bytes poorly, and our keys differ only there.
	x := f.Sum64()
	x = (x ^ x>>31) * 0x9E3779B97F4A7C15
	return x ^ x>>29
}

type bossModule struct {
	name  string
	files []string
	users []int // modules that include this one's headers
}

var bossModules = []bossModule{
	{"service", []string{"main", "config", "server", "router", "lifecycle", "health"}, nil},
	{"handlers", []string{"session", "upload", "query", "export", "errors", "limits", "paging"}, []int{0}},
	{"storage", []string{"segment", "index", "compact", "journal", "snapshot", "cache", "bloom", "reader"}, []int{1, 3, 7}},
	{"scheduler", []string{"queue", "worker", "retry", "cron", "lease", "backoff"}, []int{0, 7}},
	{"transport", []string{"conn", "frame", "stream", "listener", "pool", "timeout"}, []int{0, 1}},
	{"codec", []string{"varint", "record", "checksum", "compress", "schema"}, []int{2, 4}},
	{"metrics", []string{"counter", "histogram", "registry", "exporter"}, []int{0, 3}},
	{"reports", []string{"summary", "layout", "csv", "rollup", "template"}, []int{1}},
	{"common", []string{"arena", "clock", "logging", "result", "strings", "paths", "flags"}, []int{2, 3, 4, 5, 6}},
}

type bossUnit struct {
	mod  int
	path string // module/file, no extension
	test bool   // has a test suite
}

var bossUnits = func() (all []bossUnit) {
	for m, mod := range bossModules {
		for i, f := range mod.files {
			all = append(all, bossUnit{m, mod.name + "/" + f, i%3 == 0 || i == 4})
		}
	}
	return all
}()

// Diagnostics as a compiler prints them: message, source line, and the
// identifier the caret points at.
var (
	bossWarnings = [][3]string{
		{"unused variable 'offset' [-Wunused-variable]", "const size_t offset = header.size();", "offset"},
		{"comparison of integers of different signs [-Wsign-compare]", "for (int i = 0; i < items.size(); ++i) {", "<"},
		{"unused parameter 'flags' [-Wunused-parameter]", "Result open(const Path& path, uint32_t flags) {", "flags"},
		{"'remaining' may be used uninitialized [-Wmaybe-uninitialized]", "return remaining > limit ? limit : remaining;", "remaining"},
		{"unused variable 'started' [-Wunused-variable]", "auto started = clock.now();", "started"},
	}
	bossErrors = [][3]string{
		{"'deadline' was not declared in this scope", "if (clock.now() >= deadline) {", "deadline"},
		{"expected ';' before 'return'", "return Result::ok();", "return"},
		{"no member named 'reserve_exact' in 'Buffer'", "out.reserve_exact(count * kEntrySize);", "reserve_exact"},
		{"too few arguments to function 'append'", "out.append(entry);", "append"},
		{"cannot convert 'Duration' to 'int64_t' in assignment", "entry.expires_ms = ttl;", "ttl"},
	}
	bossFailures = [][2]string{
		{"expected: 4096", "  actual: 4032"},
		{"expected: Status::kOk", "  actual: Status::kTimedOut"},
		{"expected: 3 retries", "  actual: 4 retries"},
		{"expected: size() == 128", "  actual: size() == 127"},
		{"expected: is_sorted(keys)", "  actual: false"},
	}
)

// bossScript writes one cycle, moving a clock forward as it goes.
type bossScript struct {
	r     *rand.Rand
	now   time.Duration
	lines []bossLine
}

func (s *bossScript) say(format string, args ...any) {
	s.lines = append(s.lines, bossLine{at: s.now, text: fmt.Sprintf(format, args...)})
}

func (s *bossScript) good(mark, format string, args ...any) {
	s.say(format, args...)
	s.lines[len(s.lines)-1].mark = mark
}

func (s *bossScript) warn(mark, format string, args ...any) {
	s.good(mark, format, args...)
	s.lines[len(s.lines)-1].warn = true
}

// wait advances the clock by a random time between lo and hi milliseconds.
func (s *bossScript) wait(lo, hi int) {
	s.now += time.Duration(lo+s.r.IntN(hi-lo+1)) * time.Millisecond
}

func (s *bossScript) pct(p int) bool { return s.r.IntN(100) < p }

// Outcomes of one build and test run.
const (
	bossPasses = iota
	bossBreaksBuild
	bossBreaksTest
)

// bossCycle is the whole of cycle n, in time order.
func bossCycle(n int64) []bossLine {
	s := &bossScript{r: rand.New(rand.NewPCG(uint64(n), 0x5eed))}
	length := bossStart(n+1) - bossStart(n)

	if n == 0 {
		s.say("$ make watch")
		s.wait(200, 300)
		s.say("config: debug, 8 jobs, output in ./out")
		s.wait(300, 500)
		s.say("scanning sources: %d units, 0 up to date", len(bossUnits))
		s.wait(100, 200)
		s.run(n, nil, bossPasses)
		s.idle(n, length)
		return s.lines
	}

	edited, header := bossEdit(n, s.r)
	outcome := bossPasses
	// A mistake needs time for a second run that fixes it.
	// Cycle 1 is what the user sees first, so keep it busy and uneventful.
	if n == 1 {
		header = true
	} else if length > 215*time.Second {
		if p := s.r.IntN(100); p < 14 {
			outcome = bossBreaksBuild
		} else if p < 32 {
			outcome = bossBreaksTest
		}
	}
	s.changed(edited, header)
	left := s.run(n, bossAffected(edited, header, s.r), outcome)
	if outcome != bossPasses {
		s.wait(18000, 45000)
		s.changed(edited[:1], false)
		s.run(n, append(edited[:1:1], left...), bossPasses)
	}
	s.idle(n, length)
	return s.lines
}

// bossEdit picks the files saved in cycle n. Several cycles in a row stay in
// one module, the way a person works through a change.
func bossEdit(n int64, r *rand.Rand) (units []int, header bool) {
	mod := int(bossHash(fmt.Sprint("focus", n/4)) % uint64(len(bossModules)))
	var own []int
	for i, u := range bossUnits {
		if u.mod == mod {
			own = append(own, i)
		}
	}
	units = []int{own[int(n)%len(own)]}
	if r.IntN(100) < 35 {
		if other := r.IntN(len(bossUnits)); other != units[0] {
			units = append(units, other)
		}
	}
	return units, r.IntN(100) < 55
}

// bossAffected lists what must be recompiled: the edited files and, when a
// header changed, some of the files that include it.
func bossAffected(edited []int, header bool, r *rand.Rand) []int {
	units := append([]int(nil), edited...)
	if !header {
		return units
	}
	mod := bossUnits[edited[0]].mod
	near := map[int]bool{mod: true}
	for _, m := range bossModules[mod].users {
		near[m] = true
	}
	for i, u := range bossUnits {
		taken := i == edited[0] || i == edited[len(edited)-1]
		if near[u.mod] && !taken && r.IntN(100) < 60 {
			units = append(units, i)
		}
	}
	return units
}

func (s *bossScript) changed(edited []int, header bool) {
	s.say("")
	for i, u := range edited {
		ext := ".cc"
		if i == 0 && header {
			ext = ".h"
		}
		s.say("changed: %s%s", bossUnits[u].path, ext)
	}
	s.wait(250, 600) // let a burst of saves settle
}

type bossJob struct {
	unit int
	took time.Duration
	end  time.Duration
}

// bossSchedule runs units on a few parallel workers and returns them in the
// order they finish, which gives the log its natural uneven rhythm. A unit
// costs roughly the same every time it runs.
func bossSchedule(kind string, units []int, workers int, r *rand.Rand) []bossJob {
	free := make([]time.Duration, workers)
	jobs := make([]bossJob, 0, len(units))
	for _, u := range units {
		x := float64(bossHash(kind+bossUnits[u].path)%1000) / 1000
		secs := 0.4 + 3*x + 6*x*x*x*x*x*x // mostly quick, a few slow ones
		if kind == "test" {
			secs = 0.05 + 2*x*x + 9*x*x*x*x*x*x*x*x
		}
		took := time.Duration(secs * (0.9 + 0.2*r.Float64()) * float64(time.Second))
		w := 0
		for i := range free {
			if free[i] < free[w] {
				w = i
			}
		}
		free[w] += took
		jobs = append(jobs, bossJob{u, took, free[w]})
	}
	sort.SliceStable(jobs, func(i, j int) bool { return jobs[i].end < jobs[j].end })
	return jobs
}

// run prints one build and, if it compiles, its tests. nil units means all.
// It returns the units a broken build never got to.
func (s *bossScript) run(n int64, units []int, outcome int) (left []int) {
	full := units == nil
	if full {
		for i := range bossUnits {
			units = append(units, i)
		}
	}
	first := units[0] // the edited file: any mistake is in it
	left, ok := s.build(units, full, outcome == bossBreaksBuild, first)
	if !ok {
		return left
	}
	s.wait(150, 400)
	if !s.test(units, outcome == bossBreaksTest, first) {
		return nil
	}
	s.wait(300, 700)
	s.say("service: started, pid %d, listening on 127.0.0.1:8080", 21000+(n*137+int64(s.r.IntN(90)))%40000)
	s.wait(50, 150)
	s.say("watching for changes")
	return nil
}

func (s *bossScript) build(units []int, full, broken bool, first int) (left []int, ok bool) {
	begin, total := s.now, len(units)+1 // +1 for the link step
	digits := len(fmt.Sprint(total))
	jobs := bossSchedule("cc", units, 8, s.r)
	for i, j := range jobs {
		s.now = begin + j.end
		path := bossUnits[j.unit].path
		if broken && j.unit == first {
			s.warn("FAILED", "[%*d/%d] cc    %s.cc  FAILED", digits, i+1, total, path)
			s.diagnostic(path, "error", bossErrors[s.r.IntN(len(bossErrors))])
			s.wait(80, 300)
			s.say("build stopped after %s: 1 error", bossSecs(s.now-begin))
			s.say("watching for changes")
			for _, rest := range jobs[i+1:] {
				left = append(left, rest.unit)
			}
			return left, false
		}
		s.say("[%*d/%d] cc    %s.cc", digits, i+1, total, path)
		if (full && s.pct(4)) || (!full && j.unit == first && s.pct(22)) {
			s.diagnostic(path, "warning", bossWarnings[s.r.IntN(len(bossWarnings))])
		}
	}
	s.wait(900, 2600)
	s.say("[%d/%d] link  out/service", total, total)
	s.wait(60, 200)
	s.good("build ok", "build ok in %s", bossSecs(s.now-begin))
	return nil, true
}

func (s *bossScript) diagnostic(path, level string, d [3]string) {
	line := 24 + s.r.IntN(380)
	code := "    " + d[1]
	col := strings.Index(code, d[2])
	s.warn(level+":", "%s.cc:%d:%d: %s: %s", path, line, col+1, level, d[0])
	s.say("%5d | %s", line, code)
	s.say("      | %s^%s", strings.Repeat(" ", col), strings.Repeat("~", len(d[2])-1))
}

// test runs the suites of every module that was rebuilt.
func (s *bossScript) test(units []int, broken bool, first int) bool {
	touched := map[int]bool{}
	for _, u := range units {
		touched[bossUnits[u].mod] = true
	}
	var suites []int
	culprit, all := -1, 0
	for i, u := range bossUnits {
		if !u.test {
			continue
		}
		all++
		if touched[u.mod] {
			suites = append(suites, i)
			// Prefer the edited file's own suite, else a neighbour's.
			if u.mod == bossUnits[first].mod && (culprit < 0 || i == first) {
				culprit = i
			}
		}
	}

	begin, cases := s.now, 0
	s.say("")
	s.say("running %d of %d test suites", len(suites), all)
	for _, j := range bossSchedule("test", suites, 4, s.r) {
		s.now = begin + j.end
		path := bossUnits[j.unit].path
		count := 6 + int(bossHash("cases"+path)%48)
		cases += count
		status := "ok  "
		if broken && j.unit == culprit {
			status = "FAIL"
		}
		s.say("  %s  %-24s %3d tests  %7s", status, path, count, bossSecs(j.took))
		if status == "FAIL" {
			l := &s.lines[len(s.lines)-1]
			l.mark, l.warn = "FAIL", true
			f := bossFailures[s.r.IntN(len(bossFailures))]
			s.say("        %s_test.cc:%d", path, 30+s.r.IntN(300))
			s.say("        %s", f[0])
			s.say("        %s", f[1])
		}
	}
	s.wait(20, 90)
	if broken {
		s.warn("1 failed", "%d tests, 1 failed in %s", cases, bossSecs(s.now-begin))
		s.say("watching for changes")
		return false
	}
	s.good("all passed", "%d tests, all passed in %s", cases, bossSecs(s.now-begin))
	return true
}

// idle fills the wait before the next change with a little service output.
func (s *bossScript) idle(n int64, length time.Duration) {
	paths := []string{"/records", "/records/recent", "/sessions", "/reports/daily", "/health", "/uploads"}
	snapshot := 1200 + n*3
	for {
		s.wait(7000, 48000)
		// Stay clear of the next cycle so its first line never collides.
		if s.now > length-6*time.Second {
			return
		}
		switch s.r.IntN(6) {
		case 0, 1:
			for i := 1 + s.r.IntN(4); i > 0; i-- {
				s.say("service: GET %s 200 %d.%dms", paths[s.r.IntN(len(paths))], 1+s.r.IntN(18), s.r.IntN(10))
				s.wait(15, 900)
			}
		case 2:
			s.say("scheduler: %d jobs run, 0 failed, %dms", 2+s.r.IntN(17), 30+s.r.IntN(900))
		case 3:
			was := 60 + s.r.IntN(240)
			s.say("storage: compacted %d segments, %d.%d MB to %d.%d MB in %dms", 2+s.r.IntN(6),
				was/10, was%10, was*6/100, s.r.IntN(10), 40+s.r.IntN(420))
		case 4:
			snapshot++
			s.say("storage: snapshot %d written in %dms", snapshot, 12+s.r.IntN(80))
		case 5:
			s.say("scheduler: lease renewed for worker-%d", 1+s.r.IntN(4))
		}
	}
}

func bossSecs(d time.Duration) string { return fmt.Sprintf("%.2fs", d.Seconds()) }
