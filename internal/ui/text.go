package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/ronaudinho/drt/internal/client/opendota"
	"github.com/ronaudinho/drt/internal/client/steam"
	"github.com/ronaudinho/drt/internal/client/valve"
	"github.com/ronaudinho/drt/internal/theme"
)

var textStyle, mutedStyle, accentStyle, borderStyle, radiantStyle, direStyle, errorStyle, boldStyle lipgloss.Style

func init() {
	theme.Styles(func() {
		textStyle = lipgloss.NewStyle().Foreground(theme.Text)
		mutedStyle = lipgloss.NewStyle().Foreground(theme.Muted)
		accentStyle = lipgloss.NewStyle().Foreground(theme.Accent)
		borderStyle = lipgloss.NewStyle().Foreground(theme.Border)
		radiantStyle = lipgloss.NewStyle().Foreground(theme.Radiant)
		direStyle = lipgloss.NewStyle().Foreground(theme.Dire)
		errorStyle = direStyle
		boldStyle = textStyle.Bold(true)
	})
}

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
		request *url.Error
		syntax  *json.SyntaxError
	)
	noRoute := errors.As(err, &dns) || errors.As(err, &op) && (op.Op == "dial" || op.Op == "proxyconnect") ||
		// Steam's errors hide the cause, but one with an HTTP answer did get through.
		errors.Is(err, steam.ErrNetwork) && !strings.Contains(err.Error(), "it answered")
	cut := errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || op != nil && !noRoute
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return "the server took too long to answer"
	case noRoute:
		return "no network connection, check your internet or proxy"
	case errors.Is(err, valve.ErrDownloadReplay) && (cut || shortDownload.MatchString(err.Error())):
		return "download was interrupted, press enter to try again"
	case cut:
		return "the connection was lost, try again"
	case errors.Is(err, opendota.ErrFetchMatchDetail), errors.As(err, &syntax):
		return "the stats server gave an unusable answer, try again later"
	case errors.As(err, &request):
		return "cannot reach the server, a proxy or login page may be in the way"
	case errors.Is(err, fs.ErrPermission):
		return "access to the file was denied"
	}
	return siteName.ReplaceAllString(clean(err.Error()), "the stats server")
}

// explainFile is explain for a file on disk, where an early end has nothing to
// do with the network.
func explainFile(err error) string {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "the file ends too early"
	}
	return explain(err)
}

var shortDownload = regexp.MustCompile(`got \d+ of \d+ bytes`)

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
