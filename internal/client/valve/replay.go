// Package valve downloads replay files from Valve's servers and lists the ones
// already on disk. Files named .dem.bz2 may really hold zstd data, so whoever
// opens one must detect the format from its content.
package valve

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	partSuffix       = ".part"
	stallTimeout     = 30 * time.Second
	checkTimeout     = 4 * time.Second
	progressInterval = 100 * time.Millisecond
	// A .part this old was left by a crash, not by a running download.
	stalePartAge = 24 * time.Hour
	maxRedirects = 5
)

// Errors to test with errors.Is. Their text is meant to be shown to the user.
// A cancelled context is returned as the context's own error instead.
var (
	ErrInvalidURL    = errors.New("not a Valve replay address")
	ErrReplayExpired = errors.New("replay is no longer on Valve's servers: they only keep replays for a limited time")
	ErrStalled       = errors.New("replay download stalled: the server stopped sending data, try again")
	// ErrDownloadReplay covers every other failure, such as a dropped connection.
	ErrDownloadReplay = errors.New("failed to download replay")
)

// Office proxies and Wi-Fi login pages answer 200 with a page of their own.
var errNotReplay = fmt.Errorf("%w: got something else instead of a replay, a proxy or login page may be in the way", ErrDownloadReplay)

// Requiring digits first also rules out Windows device names such as CON.
var replayName = regexp.MustCompile(`^[0-9]{1,20}(_[0-9]{1,20})?\.dem(\.bz2|\.zst)?$`)

type Replay struct {
	httpClient *http.Client
	stall      time.Duration
	check      time.Duration          // most time to spend checking a file on disk
	allowHost  func(host string) bool // tests replace it to reach httptest servers
}

// NewReplay uses a copy of httpClient, so the caller's client is not changed.
func NewReplay(httpClient *http.Client) *Replay {
	r := &Replay{stall: stallTimeout, check: checkTimeout, allowHost: isValveHost}
	client := http.Client{}
	if httpClient != nil {
		client = *httpClient
	}
	// Redirects must stay on allowed hosts too.
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return errors.New("too many redirects")
		}
		return r.checkURL(req.URL)
	}
	r.httpClient = &client
	return r
}

// NewDefaultReplay creates a Replay with default params. It has no overall time
// limit, because a slow download is fine as long as data keeps coming.
func NewDefaultReplay() *Replay {
	return NewReplay(nil)
}

// Download saves the replay at url into dir and returns its path. A replay that
// is already there is kept, unless the server says that its size is wrong and
// sends a complete one. The file only gets its final name when
// it is complete. onProgress may be nil; it is called from this goroutine, and
// total is -1 when the server does not tell the size.
func (r *Replay) Download(ctx context.Context, url, dir string, onProgress func(done, total int64)) (string, error) {
	name, err := r.fileName(url)
	if err != nil {
		return "", err
	}
	dst := filepath.Join(dir, name)
	have := isReplayFile(dst)
	if have && !r.sizeDiffers(ctx, url, dst) {
		return dst, ctx.Err()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("%w: %w", ErrDownloadReplay, err)
	}
	removeStaleParts(dir)

	err = r.fetch(ctx, url, dst, onProgress)
	if err != nil && (!have || ctx.Err() != nil) {
		return "", err
	}
	return dst, nil // an incomplete replay is better than none
}

// sizeDiffers asks the server whether the file on disk is incomplete. Without
// a clear answer, such as when offline or expired, the file is trusted.
func (r *Replay) sizeDiffers(ctx context.Context, url, file string) bool {
	ctx, cancel := context.WithTimeout(ctx, r.check)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return false
	}
	setHeaders(req)
	res, err := r.httpClient.Do(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	info, err := os.Stat(file)
	return err == nil && res.StatusCode == http.StatusOK && !isWebPage(res) &&
		res.ContentLength > 0 && res.ContentLength != info.Size()
}

func setHeaders(req *http.Request) {
	req.Header.Set("User-Agent", "drt")
	// Stops Go from unpacking the body, which would also hide its length.
	req.Header.Set("Accept-Encoding", "identity")
}

func isWebPage(res *http.Response) bool {
	return strings.HasPrefix(res.Header.Get("Content-Type"), "text/html")
}

// looksLikeReplay checks for the first bytes of zstd, bzip2 and both kinds of
// raw replay.
func looksLikeReplay(head []byte) bool {
	for _, magic := range []string{"\x28\xB5\x2F\xFD", "BZh", "PBDEMS2", "PUFDEMS"} {
		if bytes.HasPrefix(head, []byte(magic)) {
			return true
		}
	}
	return false
}

func (r *Replay) fetch(parent context.Context, url, dst string, onProgress func(done, total int64)) error {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	// The watchdog runs only while we wait for the network.
	watchdog := time.AfterFunc(r.stall, func() { cancel(ErrStalled) })
	defer watchdog.Stop()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidURL, err)
	}
	setHeaders(req)

	res, err := r.httpClient.Do(req)
	if err != nil {
		return downloadError(ctx, err)
	}
	defer res.Body.Close()
	watchdog.Stop()

	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return ErrReplayExpired
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("%w: server answered %s", ErrDownloadReplay, res.Status)
	case isWebPage(res):
		return errNotReplay
	}

	// A unique name keeps two downloads of the same match apart.
	file, err := os.CreateTemp(filepath.Dir(dst), filepath.Base(dst)+".*"+partSuffix)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrDownloadReplay, err)
	}
	part := file.Name()
	defer os.Remove(part) // does nothing after a successful rename
	defer file.Close()    // Windows cannot remove an open file, so this runs first

	total := res.ContentLength
	progress := &progressReporter{report: onProgress, total: total}
	progress.update(0, true)

	body := &watchedReader{r: res.Body, watchdog: watchdog, stall: r.stall}
	head := make([]byte, 7)
	n, err := io.ReadFull(body, head)
	head = head[:n]
	if err == nil && !looksLikeReplay(head) {
		return errNotReplay
	}
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return downloadError(ctx, err)
	}
	done, err := io.Copy(io.MultiWriter(file, progress), io.MultiReader(bytes.NewReader(head), body))
	if err != nil {
		return downloadError(ctx, err)
	}
	if done == 0 || (total >= 0 && done != total) {
		return fmt.Errorf("%w: got %d of %d bytes", ErrDownloadReplay, done, total)
	}
	// Otherwise a power cut could leave the final name on missing data.
	if err := file.Sync(); err != nil {
		return fmt.Errorf("%w: %w", ErrDownloadReplay, err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("%w: %w", ErrDownloadReplay, err)
	}
	if err := parent.Err(); err != nil {
		return err
	}
	if err := os.Rename(part, dst); err != nil {
		// Another download of the same match may have finished first.
		if info, statErr := os.Stat(dst); statErr != nil || info.Size() != done {
			return fmt.Errorf("%w: %w", ErrDownloadReplay, err)
		}
	}
	progress.update(done, true)
	return nil
}

// downloadError tells a cancel by the user and a stall apart from other failures.
func downloadError(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	if errors.Is(err, ErrInvalidURL) { // a refused redirect
		return err
	}
	return fmt.Errorf("%w: %w", ErrDownloadReplay, err)
}

// watchedReader arms the watchdog for the length of each read.
type watchedReader struct {
	r        io.Reader
	watchdog *time.Timer
	stall    time.Duration
}

func (w *watchedReader) Read(p []byte) (int, error) {
	w.watchdog.Reset(w.stall)
	defer w.watchdog.Stop()
	return w.r.Read(p)
}

// progressReporter counts written bytes and limits how often it reports them.
type progressReporter struct {
	report      func(done, total int64)
	done, total int64
	last        time.Time
}

func (p *progressReporter) Write(b []byte) (int, error) {
	p.update(p.done+int64(len(b)), false)
	return len(b), nil
}

func (p *progressReporter) update(done int64, force bool) {
	p.done = done
	if p.report == nil || (!force && time.Since(p.last) < progressInterval) {
		return
	}
	p.last = time.Now()
	p.report(p.done, p.total)
}

// fileName checks the address and derives a file name that is safe to create.
func (r *Replay) fileName(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidURL, err)
	}
	if err := r.checkURL(u); err != nil {
		return "", err
	}
	name := path.Base(u.Path)
	if !replayName.MatchString(name) {
		return "", fmt.Errorf("%w: %q does not name a replay file", ErrInvalidURL, rawURL)
	}
	return name, nil
}

func (r *Replay) checkURL(u *url.URL) error {
	if (u.Scheme != "http" && u.Scheme != "https") || !r.allowHost(u.Hostname()) {
		return fmt.Errorf("%w: %q", ErrInvalidURL, u.Redacted())
	}
	return nil
}

func isValveHost(host string) bool {
	host = strings.ToLower(host)
	// The second one is run by Valve's partner in China.
	return strings.HasSuffix(host, ".valve.net") || strings.HasSuffix(host, ".dota2.com.cn")
}

// isReplayFile treats an empty file as missing, so it gets downloaded again.
func isReplayFile(name string) bool {
	info, err := os.Stat(name)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

// removeStaleParts is best effort: leftovers only waste disk space.
func removeStaleParts(dir string) {
	parts, _ := filepath.Glob(filepath.Join(dir, "*.dem*"+partSuffix))
	for _, p := range parts {
		if info, err := os.Stat(p); err == nil && time.Since(info.ModTime()) > stalePartAge {
			os.Remove(p)
		}
	}
}
