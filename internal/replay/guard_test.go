package replay

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/golang/snappy"
)

// frame is one outer message as it appears in a .dem file.
func frame(kind, tick uint64, size int, body []byte) []byte {
	b := binary.AppendUvarint(nil, kind)
	b = binary.AppendUvarint(b, tick)
	return append(binary.AppendUvarint(b, uint64(size)), body...)
}

func TestFrameGuard(t *testing.T) {
	text := bytes.Repeat([]byte("abcdefgh"), 5000)
	packed := snappy.Encode(nil, text)
	good := bytes.Join([][]byte{header(),
		frame(3, 0xffffffff, 0, nil),
		frame(7, 300, len(text), text),
		frame(7|demCompressed, 301, len(packed), packed),
		frame(5, 302, 3, []byte("end")),
	}, nil)
	bomb := binary.AppendUvarint(nil, 0xfffffff0) // claims to unpack to 4 GB

	for name, c := range map[string]struct {
		tail []byte
		size int64 // 0: the real one
		want error
	}{
		"good":                  {nil, 0, nil},
		"good, size unknown":    {nil, -1, nil},
		"longer than the file":  {frame(7, 1, 1<<20, []byte("x")), 0, io.ErrUnexpectedEOF},
		"huge, size unknown":    {frame(7, 1, 200<<20, []byte("x")), -1, errFrame},
		"unpacks to 4 GB":       {frame(7|demCompressed, 1, len(bomb)+90, append(bomb, make([]byte, 90)...)), 0, errFrame},
		"unpacks to 4 GB, zstd": {frame(7|demCompressed, 1, len(bomb)+90, append(bomb, make([]byte, 90)...)), -1, errFrame},
	} {
		in := append(bytes.Clone(good), c.tail...)
		size := c.size
		if size == 0 {
			size = int64(len(in))
		}
		for how, r := range map[string]io.Reader{
			"whole":   bytes.NewReader(in),
			"bytes":   iotest.OneByteReader(bytes.NewReader(in)),
			"dataerr": iotest.DataErrReader(bytes.NewReader(in)),
		} {
			got, err := io.ReadAll(newFrameGuard(r, size))
			if !errors.Is(err, c.want) {
				t.Errorf("%s, %s: error %v, want %v", name, how, err, c.want)
			}
			if !bytes.HasPrefix(in, got) || len(got) < len(good) {
				t.Errorf("%s, %s: %d bytes came through, want at least %d unchanged", name, how, len(got), len(good))
			}
		}
	}
}

// A few damaged bytes in an uncompressed replay must fail, not eat memory.
func TestLoadHugeSizes(t *testing.T) {
	bomb := append(binary.AppendUvarint(nil, 0xfffffff0), make([]byte, 100)...)
	for name, c := range map[string]struct {
		in   []byte
		want string
	}{
		"frame":  {frame(7, 1, 200<<20, []byte("x")), "ends before the match starts"},
		"unpack": {frame(7|demCompressed, 1, len(bomb), bomb), errFrame.Error()},
	} {
		in := append(header(), c.in...)
		var err error
		// One allocation of the claimed size would show up here.
		got := testing.Benchmark(func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				_, err = load(context.Background(), bytes.NewReader(in), "x", int64(len(in)), nil)
			}
		}).AllocedBytesPerOp()
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want %q", name, err, c.want)
		}
		if got > 32<<20 {
			t.Errorf("%s: allocated %d MB", name, got>>20)
		}
	}
}
