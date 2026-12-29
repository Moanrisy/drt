package panels

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

func TestBossExactSize(t *testing.T) {
	for _, e := range []time.Duration{-time.Hour, 0, time.Minute, 9 * time.Hour, math.MaxInt64} {
		for w := -1; w < 150; w += 7 {
			for h := -1; h < 60; h += 4 {
				out := Boss(e, w, h)
				if w <= 0 || h <= 0 {
					if out != "" {
						t.Fatalf("%dx%d: want empty output", w, h)
					}
					continue
				}
				lines := strings.Split(out, "\n")
				if len(lines) != h {
					t.Fatalf("%dx%d: got %d lines", w, h, len(lines))
				}
				for _, l := range lines {
					if lipgloss.Width(l) != w {
						t.Fatalf("%dx%d: line width %d: %q", w, h, lipgloss.Width(l), l)
					}
				}
			}
		}
	}
}

// Scrollback must never be rewritten: each screen is an extension of the last.
func TestBossOnlyAppends(t *testing.T) {
	const w, h = 100, 600
	read := func(e time.Duration) string {
		return strings.TrimRight(ansi.Strip(Boss(e, w, h)), " \n")
	}
	prev := read(0)
	if !strings.HasPrefix(prev, "$ ") {
		t.Fatalf("log should open with a shell prompt: %q", prev[:40])
	}
	for e := 700 * time.Millisecond; e < 12*time.Minute; e += 700 * time.Millisecond {
		cur := read(e)
		if !strings.HasPrefix(cur, prev) {
			t.Fatalf("history changed at %v", e)
		}
		prev = cur
	}
	if read(time.Minute) != read(time.Minute) {
		t.Fatal("not deterministic")
	}
}

func TestBossStartsFullAndMovesSoon(t *testing.T) {
	first := Boss(0, 140, 60)
	for i, l := range strings.Split(first, "\n") {
		if i == 0 && strings.TrimSpace(ansi.Strip(l)) == "" {
			t.Fatal("no history at the top of the first screen")
		}
	}
	if strings.TrimSpace(ansi.Strip(first[strings.LastIndex(first, "\n"):])) == "" {
		t.Fatal("first screen is not full")
	}
	if Boss(3*time.Second, 140, 60) == first {
		t.Fatal("nothing happens in the first three seconds")
	}
}

// Every cycle must finish inside its slot, in order, and look unlike the others.
func TestBossCyclesFitAndDiffer(t *testing.T) {
	seen := map[string]int{}
	for n := int64(0); n < 1000; n++ {
		lines, length := bossCycle(n), bossStart(n+1)-bossStart(n)
		var last time.Duration
		var body strings.Builder
		for _, l := range lines {
			if l.at < last || l.at >= length {
				t.Fatalf("cycle %d: %q at %v (previous %v, slot %v)", n, l.text, l.at, last, length)
			}
			if l.at-last > 3*time.Minute {
				t.Fatalf("cycle %d: silent for %v", n, l.at-last)
			}
			last = l.at
			body.WriteString(l.text + "\n")
			if l.mark != "" && !strings.Contains(l.text, l.mark) {
				t.Fatalf("mark %q missing from %q", l.mark, l.text)
			}
		}
		if m, dup := seen[body.String()]; dup {
			t.Fatalf("cycle %d repeats %d", n, m)
		}
		seen[body.String()] = int(n)
	}
}

func TestBossColourIsSparse(t *testing.T) {
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(old)
	out := Boss(0, 140, 45)
	if !strings.Contains(out, "\x1b[32m") {
		t.Fatal("expected some green")
	}
	if n := len(ansi.Strip(out)); len(out) > n+45*10 {
		t.Fatal("too much colour")
	}
}

func BenchmarkBoss(b *testing.B) {
	for i := 0; i < b.N; i++ {
		Boss(8*time.Hour+time.Duration(i)*100*time.Millisecond, 140, 45)
	}
}
