package main

import "testing"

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
