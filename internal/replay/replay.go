// Package replay turns Dota 2 replay files into game timelines.
package replay

import (
	"context"
	"errors"

	_ "github.com/dotabuff/manta"
	_ "github.com/klauspost/compress/zstd"

	"github.com/ronaudinho/drt/internal/game"
)

// Load parses the replay at path (.dem, or bzip2/zstd compressed, detected by
// content). onProgress, if not nil, receives 0..1 from the calling goroutine.
func Load(ctx context.Context, path string, onProgress func(float64)) (*game.Timeline, error) {
	return nil, errors.New("not implemented")
}
