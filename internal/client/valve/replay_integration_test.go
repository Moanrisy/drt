//go:build integration

package valve

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLiveExpired(t *testing.T) {
	_, err := NewDefaultReplay().Download(context.Background(),
		"http://replay153.valve.net/570/7132230434_1635105612.dem.bz2", t.TempDir(), nil)
	assert.ErrorIs(t, err, ErrReplayExpired)
}

// Stops after the first bytes: the whole file is about 50 MB. If Valve has
// deleted this replay by now, use the replay_url of a recent match.
func TestLiveStartsAndCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	var got, size int64
	_, err := NewDefaultReplay().Download(ctx,
		"http://replay444.valve.net/570/9177648978_729710669.dem.bz2", dir, func(done, total int64) {
			got, size = done, total
			if done > 0 {
				cancel()
			}
		})
	assert.ErrorIs(t, err, context.Canceled)
	assert.Positive(t, got)
	assert.Greater(t, size, int64(1<<20))
	assertEmptyDir(t, dir)
}
