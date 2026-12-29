package valve

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListAndFind(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	add := func(name string, age time.Duration) {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte("abc"), 0o600))
		require.NoError(t, os.Chtimes(p, now.Add(-age), now.Add(-age)))
	}
	add("111_2.dem.bz2", 3*time.Hour)
	add("222.dem", time.Hour)
	add("my game.dem.zst", 2*time.Hour)
	add("111.dem", 4*time.Hour)
	add("99999999999999999999999.dem", 5*time.Hour) // too big for an ID
	add("333_1.dem.bz2.123.part", 0)
	add("notes.txt", 0)
	require.NoError(t, os.Mkdir(filepath.Join(dir, "444.dem"), 0o755))

	files, err := List(dir)
	require.NoError(t, err)
	var names []string
	var ids []int64
	for _, f := range files {
		names = append(names, filepath.Base(f.Path))
		ids = append(ids, f.MatchID)
		assert.Equal(t, int64(3), f.Size)
	}
	assert.Equal(t, []string{"222.dem", "my game.dem.zst", "111_2.dem.bz2", "111.dem", "99999999999999999999999.dem"}, names)
	assert.Equal(t, []int64{222, 0, 111, 111, 0}, ids)

	f, ok := Find(dir, 111)
	assert.True(t, ok)
	assert.Equal(t, filepath.Join(dir, "111_2.dem.bz2"), f.Path)
	for _, id := range []int64{0, -1, 11, 333, 444} {
		_, ok = Find(dir, id)
		assert.False(t, ok, "id %d", id)
	}
}

func TestListMissingDir(t *testing.T) {
	files, err := List(filepath.Join(t.TempDir(), "nope"))
	assert.NoError(t, err)
	assert.Empty(t, files)
}
