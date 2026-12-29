package main

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/ronaudinho/drt/internal/theme"
	"github.com/ronaudinho/drt/internal/ui/mapview"
)

// query asks for the background colour, the size of a cell in pixels, and the
// terminal's features. Every terminal answers the last one, which shows that
// no more answers will come.
const query = "\x1b]11;?\x1b\\\x1b[16t\x1b[c"

// answered reports whether the answer to the last question has arrived.
func answered(s string) bool {
	_, rest, ok := strings.Cut(s, "\x1b[?")
	return ok && strings.Contains(rest, "c")
}

// adaptToTerminal picks colours and hero icons that suit the terminal.
func adaptToTerminal() {
	pictures, colours := os.Getenv("DRT_PICTURES"), os.Getenv("DRT_THEME")
	answer := askTerminal()
	w, h, known := cellSize(answer)
	windowsTerminal := os.Getenv("WT_SESSION") != "" // set in WSL too
	if runtime.GOOS == "windows" || windowsTerminal {
		// Windows Terminal scales sixels as if cells always had this size.
		w, h, known = 10, 20, true
	}
	if known {
		mapview.SetCellSize(w, h)
	}
	// Without the size of a cell, images would not line up with the map.
	mapview.EnablePictures(pictures == "1" || pictures != "0" && known && hasSixel(answer))
	lipgloss.SetColorProfile(colourProfile(lipgloss.ColorProfile(), windowsTerminal || hasSixel(answer)))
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

// colourProfile corrects a detected profile. WSL and ssh do not pass on that
// the terminal has all colours, and with 256 the map loses its terrain. A
// terminal that draws images has them; no colour at all is the user's choice.
func colourProfile(detected termenv.Profile, capable bool) termenv.Profile {
	if capable && (detected == termenv.ANSI256 || detected == termenv.ANSI) {
		return termenv.TrueColor
	}
	return detected
}

// cellSize reads an answer such as "\x1b[6;20;10t", height first.
func cellSize(answer string) (w, h int, ok bool) {
	_, rest, found := strings.Cut(answer, "\x1b[6;")
	if !found {
		return 0, 0, false
	}
	if n, err := fmt.Sscanf(rest, "%d;%dt", &h, &w); err != nil || n != 2 {
		return 0, 0, false
	}
	return w, h, w >= 4 && h >= 8 && w <= 100 && h <= 200
}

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
