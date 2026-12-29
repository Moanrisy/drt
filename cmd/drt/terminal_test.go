package main

import (
	"testing"

	"github.com/muesli/termenv"
)

func TestColourProfile(t *testing.T) {
	for _, c := range []struct {
		detected termenv.Profile
		capable  bool
		want     termenv.Profile
	}{
		{termenv.ANSI256, true, termenv.TrueColor},
		{termenv.ANSI256, false, termenv.ANSI256},
		{termenv.TrueColor, false, termenv.TrueColor},
		{termenv.Ascii, true, termenv.Ascii}, // NO_COLOR
	} {
		if got := colourProfile(c.detected, c.capable); got != c.want {
			t.Errorf("%v, %v: %v", c.detected, c.capable, got)
		}
	}
}

func TestLightBackground(t *testing.T) {
	for answer, want := range map[string]bool{
		"\x1b]11;rgb:ffff/ffff/ffff\x1b\\\x1b[?61;4c": true,
		"\x1b]11;rgb:fa/fa/f0\x07\x1b[?61c":           true,
		"\x1b]11;rgb:0c0c/0c0c/0c0c\x1b\\\x1b[?61;4c": false,
		"\x1b]11;rgb:ffff/ff":                         false,
		"\x1b]11;rgb://\x1b\\":                        false,
		"\x1b[?61;4c":                                 false,
	} {
		if got := lightBackground(answer); got != want {
			t.Errorf("lightBackground(%q) = %v", answer, got)
		}
	}
}

func TestCellSize(t *testing.T) {
	for answer, want := range map[string][2]int{
		"\x1b]11;rgb:0/0/0\x07\x1b[6;18;9t\x1b[?62;4c": {9, 18},
		"\x1b[6;36;17t": {17, 36},
		"\x1b[6;0;0t":   {},
		"\x1b[6;18":     {},
		"\x1b[?62;4c":   {},
	} {
		w, h, ok := cellSize(answer)
		if ok != (want != [2]int{}) || ok && (w != want[0] || h != want[1]) {
			t.Errorf("cellSize(%q) = %d, %d, %v", answer, w, h, ok)
		}
	}
}

func TestAnswered(t *testing.T) {
	if answered("\x1b]11;rgb:cccc/cccc/cccc") || answered("\x1b[?62;4") {
		t.Error("stopped too early")
	}
	if !answered("\x1b]11;rgb:c/c/c\x07\x1b[?62;4cj") {
		t.Error("a key typed meanwhile must not hide the end")
	}
}

func TestHasSixel(t *testing.T) {
	for answer, want := range map[string]bool{
		"\x1b[?61;4;6;7;14;21;22;23;24;28;32;42c": true,
		"\x1b[?61;6;7;14;21;22c":                  false,
		"\x1b[?4c":                                false, // a class, not a feature
		"\x1b[?64;14;24c":                         false,
		"x\x1b[?62;4c":                            true,
		"\x1b[?62;4":                              false,
		"":                                        false,
	} {
		if got := hasSixel(answer); got != want {
			t.Errorf("hasSixel(%q) = %v", answer, got)
		}
	}
}
