package replay

import (
	"bufio"
	"errors"
	"io"
)

const (
	demHeader     = 16 // magic and two offsets
	demCompressed = 64 // flag in a message's type: the body is snappy data

	// maxFrame is far above any real message, packed or not.
	maxFrame = 64 << 20
	// maxSnappyRatio is just above the best snappy can do, 64 bytes from 3.
	maxSnappyRatio = 22
)

var errFrame = errors.New("damaged data: impossible message size")

// frameGuard passes a .dem stream through and follows its message headers.
// manta allocates whatever a header claims, up to 4 GB, before it reads the
// message, so a few damaged bytes could exhaust memory. The guard fails
// before handing over the last byte of such a claim.
type frameGuard struct {
	r    *bufio.Reader
	left int64 // bytes left in the file, negative when unknown

	skip   int64 // bytes to pass on unread: the file header or a body
	field  int   // which number comes next, see the field constants
	value  uint64
	shift  uint
	packed bool
	size   int64 // of the current body
}

const (
	fieldType = iota
	fieldTick
	fieldSize
	fieldUnpacked // the first number inside a snappy body
)

// newFrameGuard wraps r. size is the length of the stream, or negative when
// it is not known because the stream comes out of a decompressor.
func newFrameGuard(r io.Reader, size int64) *frameGuard {
	b, ok := r.(*bufio.Reader)
	if !ok {
		b = bufio.NewReader(r)
	}
	return &frameGuard{r: b, left: size, skip: demHeader}
}

func (g *frameGuard) Read(p []byte) (int, error) {
	n, err := g.r.Read(p)
	if ok, bad := g.check(p[:n]); bad != nil {
		return ok, bad
	}
	return n, err
}

// ReadByte also keeps manta from adding a buffer of its own.
func (g *frameGuard) ReadByte() (byte, error) {
	b, err := g.r.ReadByte()
	if err != nil {
		return 0, err
	}
	if _, err := g.check([]byte{b}); err != nil {
		return 0, err
	}
	return b, nil
}

// check follows the stream over b and returns how much of it is fine.
func (g *frameGuard) check(b []byte) (int, error) {
	for i := 0; i < len(b); {
		if g.skip > 0 {
			n := min(g.skip, int64(len(b)-i))
			g.skip -= n
			g.pass(n)
			i += int(n)
			continue
		}
		c := b[i]
		g.value |= uint64(c&0x7f) << g.shift
		g.shift += 7
		// Like manta, never read more than five bytes for a number.
		if c&0x80 == 0 || g.shift == 35 {
			if err := g.number(uint64(uint32(g.value))); err != nil {
				return i, err
			}
			g.value, g.shift = 0, 0
		} else if g.field == fieldUnpacked && int64(g.shift/7) == g.size {
			g.field, g.value, g.shift = fieldType, 0, 0 // cut inside the body; snappy will object
		}
		g.pass(1)
		i++
	}
	return len(b), nil
}

func (g *frameGuard) pass(n int64) {
	if g.left >= 0 {
		g.left = max(0, g.left-n)
	}
}

// number takes the next complete number. g.left still counts its last byte.
func (g *frameGuard) number(v uint64) error {
	switch g.field {
	case fieldType:
		g.packed = v&demCompressed != 0
		g.field = fieldTick
	case fieldTick:
		g.field = fieldSize
	case fieldSize:
		if g.left >= 0 && int64(v) > g.left-1 {
			return io.ErrUnexpectedEOF
		}
		if v > maxFrame {
			return errFrame
		}
		g.size = int64(v)
		if g.packed && v > 0 {
			g.field = fieldUnpacked
		} else {
			g.field, g.skip = fieldType, g.size
		}
	case fieldUnpacked:
		if v > maxFrame || int64(v) > g.size*maxSnappyRatio {
			return errFrame
		}
		g.field, g.skip = fieldType, g.size-int64(g.shift/7)
	}
	return nil
}
