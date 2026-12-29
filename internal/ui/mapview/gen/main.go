//go:build ignore

// Command gen rebuilds the hero face sheets in ../assets. Run it from the
// repository root after adding heroes to internal/heroes/heroes.json:
//
//	go run internal/ui/mapview/gen/main.go -cache <folder for downloads>
//
// It writes icons.png (minimap heads, transparent), portraits.png (landscape
// art cropped around the face) and index.json (hero order and face position).
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	cdn       = "https://cdn.cloudflare.steamstatic.com/apps/dota2/images/dota_react/heroes/"
	columns   = 16
	iconSize  = 32
	portraitW = 72
	portraitH = 48
)

// faceX is how far across the landscape art the face sits, in percent. The
// art is composed freely, so this was read off by eye. Default: the middle.
var faceX = map[string]int{
	"antimage": 68, "axe": 66, "bane": 58, "bloodseeker": 55, "crystal_maiden": 53, "drow_ranger": 42, "earthshaker": 50, "juggernaut": 47,
	"mirana": 38, "morphling": 33, "nevermore": 50, "phantom_lancer": 40, "puck": 55, "pudge": 37, "razor": 72, "sand_king": 55,
	"storm_spirit": 50, "sven": 60, "tiny": 50, "vengefulspirit": 48, "windrunner": 52, "zuus": 55, "kunkka": 38, "lina": 30,
	"lion": 43, "shadow_shaman": 30, "slardar": 45, "tidehunter": 33, "witch_doctor": 42, "lich": 38, "riki": 54, "enigma": 64,
	"tinker": 56, "sniper": 45, "necrolyte": 66, "warlock": 45, "beastmaster": 57, "queenofpain": 50, "venomancer": 58, "faceless_void": 55,
	"skeleton_king": 43, "death_prophet": 72, "phantom_assassin": 57, "pugna": 50, "templar_assassin": 40, "viper": 54, "luna": 48, "dragon_knight": 73,
	"dazzle": 60, "rattletrap": 58, "leshrac": 65, "furion": 47, "life_stealer": 62, "dark_seer": 51, "clinkz": 50, "omniknight": 41,
	"enchantress": 54, "huskar": 38, "night_stalker": 64, "broodmother": 50, "bounty_hunter": 42, "weaver": 56, "jakiro": 42, "batrider": 64,
	"chen": 50, "spectre": 63, "ancient_apparition": 48, "doom_bringer": 48, "ursa": 30, "spirit_breaker": 44, "gyrocopter": 43, "alchemist": 25,
	"invoker": 56, "silencer": 55, "obsidian_destroyer": 55, "lycan": 55, "brewmaster": 60, "shadow_demon": 52, "lone_druid": 72, "chaos_knight": 43,
	"meepo": 64, "treant": 46, "ogre_magi": 45, "undying": 45, "rubick": 55, "disruptor": 46, "nyx_assassin": 48, "naga_siren": 40,
	"keeper_of_the_light": 36, "wisp": 37, "visage": 48, "slark": 43, "medusa": 48, "troll_warlord": 40, "centaur": 50, "magnataur": 42,
	"shredder": 64, "bristleback": 36, "tusk": 33, "skywrath_mage": 40, "abaddon": 48, "elder_titan": 40, "legion_commander": 38, "techies": 70,
	"ember_spirit": 35, "earth_spirit": 49, "abyssal_underlord": 43, "terrorblade": 50, "phoenix": 50, "oracle": 60, "winter_wyvern": 56, "arc_warden": 50,
	"monkey_king": 37, "dark_willow": 38, "pangolier": 66, "grimstroke": 73, "hoodwink": 54, "void_spirit": 40, "snapfire": 54, "mars": 50,
	"ringmaster": 58, "dawnbreaker": 54, "marci": 36, "primal_beast": 55, "muerta": 48, "kez": 56, "bex": 56, "largo": 47,
}

type hero struct {
	ID  int    `json:"id"`
	Key string `json:"key"`
}

type indexEntry struct {
	ID    int     `json:"id"`
	FaceX float64 `json:"x"` // face position across the stored portrait, 0-1
}

func main() {
	log.SetFlags(0)
	heroesPath := flag.String("heroes", "internal/heroes/heroes.json", "hero list")
	cache := flag.String("cache", "", "folder for downloaded art (required)")
	out := flag.String("out", "internal/ui/mapview/assets", "output folder")
	flag.Parse()
	if *cache == "" {
		log.Fatal("-cache is required")
	}
	raw, err := os.ReadFile(*heroesPath)
	check(err)
	var hs []hero
	check(json.Unmarshal(raw, &hs))
	check(download(hs, *cache))

	rows := (len(hs) + columns - 1) / columns
	icons := image.NewNRGBA(image.Rect(0, 0, columns*iconSize, rows*iconSize))
	portraits := image.NewRGBA(image.Rect(0, 0, columns*portraitW, rows*portraitH))
	draw.Draw(portraits, portraits.Bounds(), image.Black, image.Point{}, draw.Src)
	index := make([]indexEntry, len(hs))
	for i, h := range hs {
		cx, cy := i%columns, i/columns
		icon, err := load(filepath.Join(*cache, "icons", h.Key+".png"))
		check(err)
		b := icon.Bounds()
		if b.Dx() > iconSize || b.Dy() > iconSize {
			log.Fatalf("%s: icon is %v, expected at most %d px", h.Key, b, iconSize)
		}
		at := image.Pt(cx*iconSize, cy*iconSize)
		draw.Draw(icons, b.Sub(b.Min).Add(at), icon, b.Min, draw.Src)

		art, err := load(filepath.Join(*cache, "img", h.Key+".png"))
		check(err)
		x, ok := faceX[h.Key]
		if !ok {
			log.Printf("%s: no face position, using the middle", h.Key)
			x = 50
		}
		face := placePortrait(portraits, image.Pt(cx*portraitW, cy*portraitH), art, float64(x)/100)
		index[i] = indexEntry{h.ID, math.Round(face*100) / 100}
	}
	check(writePNG(filepath.Join(*out, "icons.png"), icons))
	check(writePNG(filepath.Join(*out, "portraits.png"), portraits))
	js, err := json.Marshal(index)
	check(err)
	check(os.WriteFile(filepath.Join(*out, "index.json"), append(js, '\n'), 0o644))
	log.Printf("%d heroes", len(hs))
}

// placePortrait scales the part of art around face onto dst at p and returns
// where the face ended up across that part. Art too close to an edge cannot be
// centred on the face, hence the return value.
func placePortrait(dst *image.RGBA, p image.Point, art image.Image, face float64) float64 {
	b := art.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	cw := math.Min(w, h*portraitW/portraitH)
	x0 := math.Max(0, math.Min(w-cw, face*w-cw/2))
	for y := 0; y < portraitH; y++ {
		for x := 0; x < portraitW; x++ {
			dst.SetRGBA(p.X+x, p.Y+y, average(art,
				x0+float64(x)*cw/portraitW, x0+float64(x+1)*cw/portraitW,
				float64(y)*h/portraitH, float64(y+1)*h/portraitH))
		}
	}
	return (face*w - x0) / cw
}

// average is the area-weighted mean in linear light, over black.
func average(im image.Image, x0, x1, y0, y1 float64) color.RGBA {
	var sum [3]float64
	b := im.Bounds()
	for y := int(y0); y < b.Dy() && float64(y) < y1; y++ {
		wy := math.Min(y1, float64(y+1)) - math.Max(y0, float64(y))
		for x := int(x0); x < b.Dx() && float64(x) < x1; x++ {
			w := wy * (math.Min(x1, float64(x+1)) - math.Max(x0, float64(x)))
			r, g, bl, _ := im.At(b.Min.X+x, b.Min.Y+y).RGBA()
			for i, v := range [3]uint32{r, g, bl} {
				sum[i] += w * math.Pow(float64(v)/65535, 2.2)
			}
		}
	}
	area := (x1 - x0) * (y1 - y0)
	var out [3]uint8
	for i, v := range sum {
		out[i] = uint8(math.Min(255, math.Pow(v/area, 1/2.2)*255+0.5))
	}
	return color.RGBA{out[0], out[1], out[2], 255}
}

// download fetches missing art, a few files at a time to be polite.
func download(hs []hero, cache string) error {
	client := &http.Client{Timeout: 20 * time.Second}
	slots := make(chan struct{}, 4)
	var wg sync.WaitGroup
	errs := make([]error, 2*len(hs))
	for _, dir := range []string{"icons", "img"} {
		if err := os.MkdirAll(filepath.Join(cache, dir), 0o755); err != nil {
			return err
		}
	}
	for i, h := range hs {
		for j, src := range [][2]string{{"icons", "icons/" + h.Key + ".png"}, {"img", h.Key + ".png"}} {
			path := filepath.Join(cache, src[0], h.Key+".png")
			if _, err := os.Stat(path); err == nil {
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				slots <- struct{}{}
				defer func() { <-slots }()
				errs[2*i+j] = fetch(client, cdn+src[1], path)
			}()
		}
	}
	wg.Wait()
	return errors.Join(errs...)
}

func fetch(client *http.Client, url, path string) error {
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 5<<20))
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func load(path string) (image.Image, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	im, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return im, nil
}

func writePNG(path string, im image.Image) error {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, im); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
