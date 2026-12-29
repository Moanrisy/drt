package ui

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// target is what the user asked to open: a match ID or a file.
type target struct {
	id   int64
	path string
}

var (
	matchLink = regexp.MustCompile(`(?i)^(?:https?://)?(?:[a-z0-9-]+\.)*(?:dotabuff|opendota|stratz)\.com/(?:[a-z-]+/)?match(?:es)?/(\d+)(?:[/?#].*)?$`)

	errNoTarget  = errors.New("enter a match ID, a match link or the path to a replay file")
	errBadID     = errors.New("that match ID is not valid")
	errBadLink   = errors.New("that link does not point to a match")
	errNotTarget = errors.New("that is not a match ID, a match link or a file path")
)

// parseTarget reads what was typed or pasted. It does not touch the disk.
func parseTarget(s string) (target, error) {
	s = strings.TrimSpace(clean(s))
	// Windows' "Copy as path" adds double quotes.
	for _, q := range []string{`"`, `'`} {
		if len(s) >= 2 && strings.HasPrefix(s, q) && strings.HasSuffix(s, q) {
			s = strings.TrimSpace(s[1 : len(s)-1])
			break
		}
	}
	if s == "" {
		return target{}, errNoTarget
	}
	if strings.Trim(s, "0123456789") == "" {
		return idTarget(s)
	}
	if m := matchLink.FindStringSubmatch(s); m != nil {
		return idTarget(m[1])
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "file://") {
		return fileURL(s)
	}
	if strings.Contains(s, "://") || strings.HasPrefix(low, "www.") {
		return target{}, errBadLink
	}
	if strings.ContainsAny(s, `/\.`) {
		return target{path: s}, nil
	}
	return target{}, errNotTarget
}

func idTarget(s string) (target, error) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		return target{}, errBadID
	}
	return target{id: id}, nil
}

func fileURL(s string) (target, error) {
	u, err := url.Parse(s)
	if err != nil || u.Path == "" {
		return target{}, errBadLink
	}
	p := u.Path
	if len(p) > 2 && p[0] == '/' && p[2] == ':' { // file:///C:/x
		p = p[1:]
	}
	return target{path: p}, nil
}
