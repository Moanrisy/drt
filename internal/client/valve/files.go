package valve

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// File is a replay on disk.
type File struct {
	Path    string
	MatchID int64 // 0 when the name does not start with one
	Size    int64
	ModTime time.Time
}

// List returns the replays in dir, newest first. A missing dir has no replays.
func List(dir string) ([]File, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var files []File
	for _, e := range entries {
		if !hasReplayExt(e.Name()) {
			continue
		}
		p := filepath.Join(dir, e.Name())
		info, err := os.Stat(p) // follows links, unlike e.Info
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		files = append(files, File{Path: p, MatchID: leadingID(e.Name()), Size: info.Size(), ModTime: info.ModTime()})
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].ModTime.After(files[j].ModTime) })
	return files, nil
}

// Find returns the newest replay of a match in dir. Empty files do not count.
func Find(dir string, matchID int64) (File, bool) {
	if matchID <= 0 {
		return File{}, false
	}
	files, _ := List(dir)
	for _, f := range files {
		if f.MatchID == matchID && f.Size > 0 {
			return f, true
		}
	}
	return File{}, false
}

func hasReplayExt(name string) bool {
	name = strings.ToLower(name)
	return strings.HasSuffix(name, ".dem") || strings.HasSuffix(name, ".dem.bz2") || strings.HasSuffix(name, ".dem.zst")
}

func leadingID(name string) int64 {
	end := 0
	for end < len(name) && name[end] >= '0' && name[end] <= '9' {
		end++
	}
	id, err := strconv.ParseInt(name[:end], 10, 64)
	if err != nil {
		return 0
	}
	return id
}
