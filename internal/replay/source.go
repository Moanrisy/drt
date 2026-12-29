package replay

import (
	"bufio"
	"bytes"
	"compress/bzip2"
	"context"
	"errors"
	"fmt"
	"io"
	"sync/atomic"

	"github.com/klauspost/compress/zstd"
)

var (
	magicZstd    = []byte{0x28, 0xB5, 0x2F, 0xFD}
	magicBzip2   = []byte("BZh")
	magicSource1 = []byte("PUFDEMS\x00")
	magicSource2 = []byte("PBDEMS2\x00")
)

var errNotReplay = errors.New("not a Dota 2 replay file")

// maxZstdWindow caps what a corrupt zstd header can make us allocate.
const maxZstdWindow = 256 << 20

// countingReader counts compressed bytes for the progress display and fails
// once ctx is cancelled. The decoder may read it from its own goroutine.
type countingReader struct {
	ctx context.Context
	r   io.Reader
	n   atomic.Int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}

// openDemo returns the uncompressed .dem stream inside r, which holds size
// bytes, guarded against damaged message sizes. Compression is detected by
// content because Valve serves zstd data under a .bz2 name.
// The returned func releases the decoder.
func openDemo(r io.Reader, size int64) (io.Reader, func(), error) {
	closer := func() {}
	in := bufio.NewReaderSize(r, 256<<10)
	head, err := in.Peek(4)
	if len(head) == 0 {
		if err == nil || err == io.EOF {
			err = errors.New("replay file is empty")
		}
		return nil, closer, err
	}

	out := in
	demoSize := int64(-1)
	switch {
	case bytes.HasPrefix(head, magicZstd):
		z, err := zstd.NewReader(in, zstd.WithDecoderMaxWindow(maxZstdWindow))
		if err != nil {
			return nil, closer, fmt.Errorf("open zstd data: %w", err)
		}
		closer = z.Close
		out = bufio.NewReaderSize(z, 256<<10)
	case bytes.HasPrefix(head, magicBzip2):
		out = bufio.NewReaderSize(bzip2.NewReader(in), 256<<10)
	default:
		demoSize = size
	}

	head, err = out.Peek(len(magicSource2))
	switch {
	case bytes.Equal(head, magicSource2):
		return newFrameGuard(out, demoSize), closer, nil
	case bytes.Equal(head, magicSource1):
		err = errors.New("replay is from before Dota 2 Reborn (2015), which is not supported")
	case err == nil || err == io.EOF:
		err = errNotReplay
	default:
		err = fmt.Errorf("%w: %w", errNotReplay, err)
	}
	closer()
	return nil, func() {}, err
}
