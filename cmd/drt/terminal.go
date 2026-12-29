package main

import (
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/ronaudinho/drt/internal/theme"
	"github.com/ronaudinho/drt/internal/ui/mapview"
)

// query asks for the background colour and then for the terminal's features.
// Every terminal answers the second, so its answer also ends the first.
const query = "\x1b]11;?\x1b\\\x1b[c"

// adaptToTerminal picks colours and hero icons that suit the terminal.
func adaptToTerminal() {
	pictures, colours := os.Getenv("DRT_PICTURES"), os.Getenv("DRT_THEME")
	answer := askTerminal()
	mapview.EnablePictures(pictures == "1" || pictures != "0" && hasSixel(answer))
	if colours == "light" || colours != "dark" && lightBackground(answer) {
		theme.UseLight()
	}
}

// frameWriter has the terminal show each frame at once, so that nobody sees a
// hero icon half drawn. Terminals that do not know the mode ignore it.
type frameWriter struct{ *os.File }

func (w frameWriter) Write(p []byte) (int, error) {
	const begin, end = "\x1b[?2026h", "\x1b[?2026l"
	if _, err := w.File.Write(slices.Concat([]byte(begin), p, []byte(end))); err != nil {
		return 0, err
	}
	return len(p), nil
}

// WriteString is needed because the embedded one would bypass Write.
func (w frameWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

// lightBackground reads an answer such as "\x1b]11;rgb:ffff/ffff/ffff\x1b\\".
func lightBackground(answer string) bool {
	_, rest, ok := strings.Cut(answer, "]11;rgb:")
	if !ok {
		return false
	}
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) < 3 {
		return false
	}
	var sum float64
	for i, weight := range []float64{.299, .587, .114} {
		hex := parts[i]
		if end := strings.IndexFunc(hex, func(r rune) bool { return !strings.ContainsRune("0123456789abcdefABCDEF", r) }); end >= 0 {
			hex = hex[:end]
		}
		n, err := strconv.ParseUint(hex, 16, 16)
		if err != nil {
			return false
		}
		sum += weight * float64(n) / float64(uint(1)<<(4*len(hex))-1)
	}
	return sum > .5
}

// hasSixel looks for feature 4 in an answer such as "\x1b[?61;4;22c".
func hasSixel(answer string) bool {
	_, rest, ok := strings.Cut(answer, "\x1b[?")
	if !ok {
		return false
	}
	list, _, ok := strings.Cut(rest, "c")
	// The first number is the terminal's class, not a feature.
	return ok && slices.Contains(strings.Split(list, ";")[1:], "4")
}
