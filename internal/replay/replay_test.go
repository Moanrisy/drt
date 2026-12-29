package replay

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/ronaudinho/drt/internal/game"
)

// bz2Demo is bzip2 of a bare replay header: PBDEMS2, a zero byte and eight more.
const bz2Demo = "425a68393141592653591710465e0000054e004200100016024800200021a01b50832622a520de6cf1772453850901710465e0"

func header() []byte { return append(bytes.Clone(magicSource2), make([]byte, 8)...) }

func zst(t *testing.T, b []byte) []byte {
	t.Helper()
	w, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	return w.EncodeAll(b, nil)
}

func bz2(t *testing.T) []byte {
	t.Helper()
	b, err := hex.DecodeString(bz2Demo)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestOpenDemoDetectsByContent(t *testing.T) {
	for name, in := range map[string][]byte{"raw": header(), "zstd": zst(t, header()), "bzip2": bz2(t)} {
		r, done, err := openDemo(bytes.NewReader(in), int64(len(in)))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		got, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(got, header()) {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
		done()
	}
}

// loadBytes writes b under a misleading name and loads it, failing on a hang.
func loadBytes(t *testing.T, ctx context.Context, b []byte) error {
	t.Helper()
	path := filepath.Join(t.TempDir(), "x.dem.bz2")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	res := make(chan error, 1)
	go func() {
		tl, err := Load(ctx, path, func(float64) {})
		if err == nil || tl != nil {
			err = errors.New("BUG: loaded without error")
		}
		res <- err
	}()
	select {
	case err := <-res:
		if strings.HasPrefix(err.Error(), "BUG") {
			t.Fatal(err)
		}
		return err
	case <-time.After(20 * time.Second):
		t.Fatal("Load hangs")
		return nil
	}
}

func TestLoadBadInput(t *testing.T) {
	noise := make([]byte, 100_000)
	rand.New(rand.NewSource(1)).Read(noise)
	packed := zst(t, append(header(), noise...))
	for name, c := range map[string]struct {
		in   []byte
		want string
	}{
		"empty":           {nil, "empty"},
		"one byte":        {[]byte{0}, "not a Dota 2 replay"},
		"html error page": {[]byte("<html>404 not found</html>"), "not a Dota 2 replay"},
		"noise":           {noise, "not a Dota 2 replay"},
		"old engine":      {append(bytes.Clone(magicSource1), noise...), "not supported"},
		"zstd non-replay": {zst(t, noise), "not a Dota 2 replay"},
		"zstd magic only": {magicZstd, "not a Dota 2 replay"},
		"bzip2 cut":       {bz2(t)[:20], "not a Dota 2 replay"},
		"header only":     {header(), "ends before the match starts"},
		"bzip2 header":    {bz2(t), "ends before the match starts"},
		"header cut":      {header()[:10], "read replay"},
		"header + noise":  {append(header(), noise...), "read replay"},
		"zstd cut":        {packed[:len(packed)/2], "read replay"},
	} {
		t.Run(name, func(t *testing.T) {
			if err := loadBytes(t, context.Background(), c.in); !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q does not mention %q", err, c.want)
			}
		})
	}
}

func TestLoadCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := loadBytes(t, ctx, zst(t, header())); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

func TestLoadMissing(t *testing.T) {
	dir := t.TempDir()
	if _, err := Load(context.Background(), filepath.Join(dir, "none"), nil); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
	if _, err := Load(context.Background(), dir, nil); err == nil {
		t.Error("a directory must not load")
	}
}

func TestBuildingText(t *testing.T) {
	for _, c := range []struct {
		kind game.BuildingKind
		team game.Team
		name string
		want string
	}{
		{game.Tower, game.Dire, "dota_badguys_tower2_top", "Dire top tier 2 tower destroyed"},
		{game.Barracks, game.Radiant, "good_rax_range_mid", "Radiant mid ranged barracks destroyed"},
		{game.Ancient, game.Dire, "dota_badguys_fort", "Dire ancient destroyed"},
		{game.Tower, game.Radiant, "", "Radiant tower destroyed"},
	} {
		if got := buildingText(c.kind, c.team, c.name); got != c.want {
			t.Errorf("%q: got %q", c.name, got)
		}
	}
}

func TestLeagueName(t *testing.T) {
	for in, want := range map[string]string{"CIS BATTLE 5 | A vs B": "CIS BATTLE 5", "A vs B": "League 7", "": "League 7"} {
		if got := leagueName(in, 7); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestGuessMatchID(t *testing.T) {
	const id = 9177648978
	for name, want := range map[string]int64{"9177648978_729710669.dem.bz2": id, "9177648978.dem": id, "9177648979.dem": 0, "game.dem": 0, "": 0} {
		c := collector{idLow: uint32(id & 0xffffffff)}
		if c.guessMatchID(name); c.info.MatchID != want {
			t.Errorf("%q: got %d, want %d", name, c.info.MatchID, want)
		}
	}
}

type props map[string]int32

func (p props) GetInt32(key string) (int32, bool) { v, ok := p[key]; return v, ok }

// Replays from before 2025 spell the property differently.
func TestNameIndex(t *testing.T) {
	for _, c := range []struct {
		in   props
		want int32
		ok   bool
	}{
		{props{"m_pEntity.m_nameStringTableIndex": 7}, 7, true},
		{props{"m_pEntity.m_nameStringableIndex": 8}, 8, true},
		{props{}, 0, false},
	} {
		if got, ok := nameIndex(c.in); got != c.want || ok != c.ok {
			t.Errorf("%v: got %d, %v", c.in, got, ok)
		}
	}
}

func TestGoldLead(t *testing.T) {
	ps := []game.Player{{Team: game.Radiant, NetWorth: 900}, {Team: game.Dire, NetWorth: 600}}
	if got := goldLead(ps); got != 300 {
		t.Errorf("lead = %d, want 300", got)
	}
	ps[1].NetWorth = 0
	if got := goldLead(ps); got != 0 {
		t.Errorf("lead with a missing value = %d, want 0", got)
	}
}
