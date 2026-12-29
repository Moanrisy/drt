package ui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/ronaudinho/drt/internal/theme"
)

var (
	textStyle    = lipgloss.NewStyle().Foreground(theme.Text)
	mutedStyle   = lipgloss.NewStyle().Foreground(theme.Muted)
	accentStyle  = lipgloss.NewStyle().Foreground(theme.Accent)
	borderStyle  = lipgloss.NewStyle().Foreground(theme.Border)
	radiantStyle = lipgloss.NewStyle().Foreground(theme.Radiant)
	direStyle    = lipgloss.NewStyle().Foreground(theme.Dire)
	errorStyle   = direStyle
	boldStyle    = textStyle.Bold(true)
)

// clean makes text from the internet safe to print on one line.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || unicode.In(r, unicode.Zl, unicode.Zp):
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r), r == unicode.ReplacementChar:
			return -1
		}
		return r
	}, ansi.Strip(s))
}

// fit cuts or pads one line to exactly w cells.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if ansi.StringWidth(s) > w {
		s = ansi.Truncate(s, w, "…")
	}
	// Cutting a wide rune can leave a gap, so measure again.
	return s + strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))
}

// fitRight is fit with the text aligned right.
func fitRight(s string, w int) string {
	return fit(strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))+s, w)
}

// spread puts left and right at the two ends of a line; left gives way.
func spread(left, right string, w int) string {
	rw := ansi.StringWidth(right)
	if rw+2 > w {
		return fit(left, w)
	}
	return fit(left, w-rw) + right
}

// block joins lines into exactly h lines of w cells.
func block(lines []string, w, h int) string {
	if w <= 0 || h <= 0 {
		return ""
	}
	out := make([]string, h)
	for i := range out {
		if i < len(lines) {
			out[i] = fit(lines[i], w)
		} else {
			out[i] = strings.Repeat(" ", w)
		}
	}
	return strings.Join(out, "\n")
}

// centered places lines in the middle of a w x h area.
func centered(lines []string, w, h int) []string {
	out := make([]string, max(0, (h-len(lines))/2))
	for _, l := range lines {
		out = append(out, strings.Repeat(" ", max(0, (w-ansi.StringWidth(l))/2))+l)
	}
	return out
}

func progressBar(f float64, w int) string {
	w = max(0, w)
	n := int(max(0, min(1, f)) * float64(w))
	return accentStyle.Render(strings.Repeat("━", n)) + borderStyle.Render(strings.Repeat("─", w-n))
}

func clock(sec int) string {
	sign := ""
	if sec < 0 {
		sign, sec = "-", -sec
	}
	return fmt.Sprintf("%s%d:%02d", sign, sec/60, sec%60)
}

func thousands(n int) string {
	if n < 1000 {
		return fmt.Sprint(n)
	}
	return fmt.Sprintf("%.1fk", float64(n)/1000)
}

func bytesText(n int64) string {
	if n < 1<<20 {
		return fmt.Sprintf("%d KB", (n+1023)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

func ago(d time.Duration) string {
	switch {
	case d < 5*time.Second:
		return "just now"
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

// explain turns an error into something a person can act on.
func explain(err error) string {
	var (
		dns     *net.DNSError
		op      *net.OpError
		timeout net.Error
	)
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return "the server took too long to answer"
	case errors.As(err, &dns), errors.As(err, &op) && op.Op == "dial":
		return "cannot reach the server, check your internet connection"
	case errors.Is(err, fs.ErrPermission):
		return "access to the file was denied"
	}
	return siteName.ReplaceAllString(clean(err.Error()), "the stats server")
}

// siteName finds the stats site by name or address. The screen should not say
// what is being watched.
var siteName = regexp.MustCompile(`(?i)"?(https?://)?[a-z0-9.]*opendota[^\s":]*"?`)

func capital(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}
