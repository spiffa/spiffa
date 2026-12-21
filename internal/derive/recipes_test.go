package derive

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"golang.org/x/image/webp"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/layout"
	"github.com/spiffa/spiffa/internal/store"
)

// checkoutTools are the tools a server of this checkout runs: its node and
// derive/, installed by make derive.
func checkoutTools(t *testing.T) Tools {
	t.Helper()
	t.Setenv("SPIFFA_HOME", t.TempDir())
	t.Setenv("SPIFFA_CACHE", testCache)
	t.Setenv("SPIFFA_DERIVE", derivetest.Dir())
	cfg, err := config.Load("test")
	if err != nil {
		t.Fatal(err)
	}
	return ToolsFor(cfg)
}

// recipeNamed is Spiffa's recipe of that name.
func recipeNamed(t *testing.T, name string) Recipe {
	t.Helper()
	for _, r := range Recipes(config.Config{}) {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("Spiffa has no recipe %s", name)
	return Recipe{}
}

// makeOf runs a recipe on the file at source in a folder of its own, as a
// job of the queue does, and returns what it made and its bytes.
func makeOf(t *testing.T, recipe, source string) (Result, []byte) {
	t.Helper()
	res, err := recipeNamed(t, recipe).Run(t.Context(), Job{SourcePath: source, Dir: t.TempDir(), Tools: checkoutTools(t)})
	if err != nil {
		t.Fatalf("%s of %s: %v", recipe, filepath.Base(source), err)
	}
	data, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	return res, data
}

// modelStats is what the derive tests read of stats.mjs's JSON.
type modelStats struct {
	SpiffaStats int `json:"spiffaStats"`
	File        struct {
		Bytes int64 `json:"bytes"`
	} `json:"file"`
	Totals map[string]int64 `json:"totals"`
	Meshes []struct {
		Node, Name, Hash                string
		Primitives, Vertices, Triangles int
	} `json:"meshes"`
	Extensions []string `json:"extensions"`
}

// statsOf are the stats of a fixture.
func statsOf(t *testing.T, fixture string) modelStats {
	t.Helper()
	_, data := makeOf(t, StatsRecipe, filepath.Join(derivetest.Fixtures(t), fixture))
	var s modelStats
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatalf("the stats of %s: %v\n%s", fixture, err, data)
	}
	return s
}

// meshHashes are the stats' mesh hashes by node path.
func (s modelStats) meshHashes() map[string]string {
	out := map[string]string{}
	for _, m := range s.Meshes {
		out[m.Node] = m.Hash
	}
	return out
}

var hexHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

func TestModelStatsBox(t *testing.T) {
	box := filepath.Join(derivetest.Fixtures(t), "box.glb")
	res, data := makeOf(t, StatsRecipe, box)
	var s modelStats
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(box)
	if err != nil {
		t.Fatal(err)
	}
	if s.SpiffaStats != 1 || s.File.Bytes != info.Size() || s.Totals["triangles"] != 12 || s.Totals["meshes"] != 1 || s.Totals["vertices"] != 24 ||
		s.Totals["primitives"] != 1 || s.Totals["materials"] != 1 || s.Totals["textures"] != 0 {
		t.Errorf("the box's stats = %s", data)
	}
	if len(s.Meshes) != 1 || s.Meshes[0].Node != "box" || s.Meshes[0].Name != "box" || s.Meshes[0].Triangles != 12 || !hexHash.MatchString(s.Meshes[0].Hash) {
		t.Errorf("the box's meshes = %+v, want the one mesh box with 12 triangles and a SHA-256", s.Meshes)
	}
	if res.Name != "stats.json" || !strings.Contains(res.ToolVersion, "@gltf-transform/core 4.5.1") || !strings.Contains(res.ToolVersion, "meshoptimizer 1.1.1") {
		t.Errorf("the result = %+v, want stats.json made by the pinned tools", res)
	}
	// the same file gives the same bytes, so the store keeps them once
	if _, again := makeOf(t, StatsRecipe, box); sha256.Sum256(again) != sha256.Sum256(data) {
		t.Errorf("two runs gave other stats:\n%s\n%s", data, again)
	}
}

// Mesh nodes are named by their node paths: a name its siblings share, or
// none, takes the node's index. Only the default scene's nodes have paths,
// so a node in no scene or in another scene is not listed.
func TestStatsNodePaths(t *testing.T) {
	s := statsOf(t, "names.glb")
	type mesh struct {
		node, name string
		primitives int
	}
	var got []mesh
	for _, m := range s.Meshes {
		got = append(got, mesh{m.Node, m.Name, m.Primitives})
	}
	// names.glb's nodes 0 and 2 are both Cube.001, node 1 has no name; node
	// 3, orphan, is in no scene and node 4, elsewhere, in the second
	want := []mesh{{"Cube.001#0", "cube_two_parts", 2}, {"#1", "plain", 1}, {"Cube.001#2", "cube", 1}}
	if !slices.Equal(got, want) {
		t.Errorf("the meshes of names.glb = %+v, want %+v", got, want)
	}
}

func TestMeshHashChangesOnlyForEditedMesh(t *testing.T) {
	v1, v2 := statsOf(t, "parts-v1.glb").meshHashes(), statsOf(t, "parts-v2.glb").meshHashes()
	if len(v1) != 6 || len(v2) != 6 {
		t.Fatalf("mesh hashes %v and %v, want the figure's 6 meshes", v1, v2)
	}
	for node, hash := range v1 {
		if changed := v2[node] != hash; changed != (node == "figure/hand_L") {
			t.Errorf("%s: v1 %s, v2 %s; only figure/hand_L moved", node, hash, v2[node])
		}
	}
}

// glbFacts are what glbfacts.mjs reads of a GLB.
type glbFacts struct {
	Required []string `json:"required"`
	Meshes   []struct {
		Name      string   `json:"name"`
		Triangles int      `json:"triangles"`
		Positions []string `json:"positions"`
	} `json:"meshes"`
	Textures []struct {
		MIME          string `json:"mime"`
		Width, Height int
	} `json:"textures"`
}

// factsOf reads a GLB with the derive tools, apart from the scripts it
// checks.
func factsOf(t *testing.T, glb string) glbFacts {
	t.Helper()
	script, err := os.ReadFile(filepath.Join("testdata", "glbfacts.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(checkoutTools(t).Node, "--input-type=module", "-e", string(script), glb)
	cmd.Dir = derivetest.Dir()
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("the facts of %s: %v", glb, err)
	}
	var f glbFacts
	if err := json.Unmarshal(out, &f); err != nil {
		t.Fatalf("the facts of %s: %v\n%s", glb, err, out)
	}
	return f
}

// viewCopyOf makes the view copy of a fixture, and returns the facts of
// the fixture and of its copy.
func viewCopyOf(t *testing.T, fixture string) (original, copied glbFacts) {
	t.Helper()
	path := filepath.Join(derivetest.Fixtures(t), fixture)
	res, _ := makeOf(t, ViewCopyRecipe, path)
	if res.Name != "view.glb" || !strings.Contains(res.ToolVersion, "sharp 0.35.5") {
		t.Errorf("the view copy's result = %+v", res)
	}
	return factsOf(t, path), factsOf(t, res.Path)
}

func TestViewCopyKeepsEveryTriangleAndExactPositions(t *testing.T) {
	original, copied := viewCopyOf(t, "textured.glb")
	if len(copied.Meshes) != len(original.Meshes) {
		t.Fatalf("the copy's meshes = %+v, want %+v", copied.Meshes, original.Meshes)
	}
	for i, m := range original.Meshes {
		c := copied.Meshes[i]
		if c.Name != m.Name || c.Triangles != m.Triangles || !slices.Equal(c.Positions, m.Positions) {
			t.Errorf("mesh %d of the copy = %+v, want %+v: every triangle, the positions byte for byte", i, c, m)
		}
	}
	if len(copied.Textures) != 1 || copied.Textures[0].Width != 2048 || copied.Textures[0].Height != 2048 {
		t.Errorf("the copy's textures = %+v, want the 4096² one at 2048²", copied.Textures)
	}
	if !slices.Contains(copied.Required, "EXT_meshopt_compression") {
		t.Errorf("the copy requires %v, want EXT_meshopt_compression", copied.Required)
	}
}

// A texture with alpha, or one a blended material uses, stays WebP: JPEG
// would drop its alpha.
func TestViewCopyKeepsAlphaAsWebP(t *testing.T) {
	_, alpha := viewCopyOf(t, "alpha.glb")
	if len(alpha.Textures) != 1 || alpha.Textures[0].MIME != "image/webp" || !slices.Contains(alpha.Required, "EXT_texture_webp") {
		t.Errorf("alpha.glb's copy: textures %+v, requires %v; want WebP", alpha.Textures, alpha.Required)
	}
	_, opaque := viewCopyOf(t, "textured.glb")
	if len(opaque.Textures) != 1 || opaque.Textures[0].MIME != "image/jpeg" || slices.Contains(opaque.Required, "EXT_texture_webp") {
		t.Errorf("textured.glb's copy: textures %+v, requires %v; want JPEG", opaque.Textures, opaque.Required)
	}
}

// writePNG writes a w × h PNG and returns its path.
func writePNG(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.NRGBA{uint8(x), uint8(y), 128, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "picture")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestImageThumb256WebP(t *testing.T) {
	for _, c := range []struct{ w, h, wantW, wantH int }{{1024, 512, 256, 128}, {300, 900, 85, 256}, {100, 50, 100, 50}} {
		res, data := makeOf(t, ThumbRecipe, writePNG(t, c.w, c.h))
		got, err := webp.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("the thumbnail of a %d × %d picture: %v", c.w, c.h, err)
		}
		if got.Width != c.wantW || got.Height != c.wantH || res.Name != "thumb.webp" || !strings.Contains(res.ToolVersion, "sharp 0.35.5") {
			t.Errorf("the thumbnail of a %d × %d picture is %d × %d (%+v), want %d × %d", c.w, c.h, got.Width, got.Height, res, c.wantW, c.wantH)
		}
	}
}

// A picture over sharp's default pixel limit (16383 × 16383) gets its
// thumbnail too, as it gets its tiles and its grid.
func TestImageThumbOfAHugePicture(t *testing.T) {
	_, data := makeOf(t, ThumbRecipe, writeHugePNG(t, 16400, 16400))
	got, err := webp.DecodeConfig(bytes.NewReader(data))
	if err != nil || got.Width != 256 || got.Height != 256 {
		t.Errorf("the thumbnail of a 16400 × 16400 picture is %d × %d (%v), want 256 × 256", got.Width, got.Height, err)
	}
}

// writeHugePNG writes a black w × h PNG of 1 bit a pixel, a row at a time,
// so that a picture of hundreds of megapixels takes little memory, and
// returns its path.
func writeHugePNG(t *testing.T, w, h int) string {
	t.Helper()
	var idat bytes.Buffer
	z, err := zlib.NewWriterLevel(&idat, zlib.BestSpeed)
	if err != nil {
		t.Fatal(err)
	}
	row := make([]byte, 1+(w+7)/8)
	for range h {
		_, _ = z.Write(row)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	out.WriteString("\x89PNG\r\n\x1a\n")
	chunk := func(kind string, data []byte) {
		out.Write(binary.BigEndian.AppendUint32(nil, uint32(len(data))))
		out.WriteString(kind)
		out.Write(data)
		out.Write(binary.BigEndian.AppendUint32(nil, crc32.ChecksumIEEE(append([]byte(kind), data...))))
	}
	header := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, uint32(w)), uint32(h))
	chunk("IHDR", append(header, 1, 0, 0, 0, 0))
	chunk("IDAT", idat.Bytes())
	chunk("IEND", nil)
	path := filepath.Join(t.TempDir(), "huge.png")
	if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// A picture's zoom tiles are its Deep Zoom pyramid in one zip, by sharp:
// image.dzi says the size, the tile size and the overlap, the deepest
// level (12 for 4096 px) has 9 × 9 tiles of at most 512 px, and a tile
// keeps the picture's alpha.
func TestTilesRecipeMakesDZI(t *testing.T) {
	res, data := makeOf(t, TilesRecipe, filepath.Join(derivetest.Fixtures(t), "big.png"))
	if res.Name != "tiles.zip" || !strings.Contains(res.ToolVersion, "sharp 0.35.5") {
		t.Errorf("the tiles = %+v, want tiles.zip by sharp 0.35.5", res)
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("the tiles are no zip: %v", err)
	}
	entries := map[string]*zip.File{}
	for _, f := range z.File {
		entries[f.Name] = f
	}
	read := func(name string) []byte {
		t.Helper()
		f, ok := entries[name]
		if !ok {
			t.Fatalf("the zip has no %s", name)
		}
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	dzi := string(read("image.dzi"))
	for _, want := range []string{`Width="4096"`, `Height="4096"`, `TileSize="510"`, `Overlap="1"`, `Format="webp"`} {
		if !strings.Contains(dzi, want) {
			t.Errorf("image.dzi lacks %s:\n%s", want, dzi)
		}
	}
	for col := range 9 {
		for row := range 9 {
			if _, ok := entries[fmt.Sprintf("image_files/12/%d_%d.webp", col, row)]; !ok {
				t.Errorf("level 12 has no tile %d_%d", col, row)
			}
		}
	}
	if _, ok := entries["image_files/12/9_0.webp"]; ok {
		t.Error("level 12 has a tenth column")
	}
	tile, err := webp.Decode(bytes.NewReader(read("image_files/12/0_0.webp")))
	if err != nil {
		t.Fatal(err)
	}
	if b := tile.Bounds(); b.Dx() != 511 || b.Dy() != 511 {
		t.Errorf("the corner tile is %v, want 511 × 511 (510 and its overlap)", b)
	}
	// big.png's top row has alpha 64
	if _, _, _, a := tile.At(5, 0).RGBA(); a>>8 < 60 || a>>8 > 68 {
		t.Errorf("the corner tile's alpha at (5, 0) = %d, want about 64", a>>8)
	}
}

// A phone photo with an EXIF orientation is cut upright, as its thumbnail
// always was: its zoom tiles say its upright size and show its red block
// where it shows upright (top right for 6, bottom left for 8), its
// placement grid is upright, and a region is cut from the upright picture
// at upright pixels. The three recipes are at rev 2, so the derived files
// made of the stored frame before are made again.
func TestPictureRecipesTurnUpright(t *testing.T) {
	for _, name := range []string{TilesRecipe, GridRecipe, RegionRecipe} {
		if r := recipeNamed(t, name); r.Rev != 2 {
			t.Errorf("%s is at rev %d, want 2", name, r.Rev)
		}
	}
	isRed := func(c color.Color) bool {
		r, g, b, _ := c.RGBA()
		return r>>8 > 160 && g>>8 < 90 && b>>8 < 90
	}
	for _, c := range []struct {
		name  string
		block image.Point // the middle of the red block, upright, in pixels of the 200 × 300 picture
	}{
		{"turned-6.jpg", image.Pt(180, 30)},
		{"turned-8.jpg", image.Pt(20, 270)},
	} {
		source := filepath.Join(derivetest.Fixtures(t), c.name)
		_, data := makeOf(t, TilesRecipe, source)
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatalf("%s's tiles are no zip: %v", c.name, err)
		}
		read := func(name string) []byte {
			t.Helper()
			f, err := z.Open(name)
			if err != nil {
				t.Fatalf("%s's tiles: %v", c.name, err)
			}
			defer f.Close()
			b, err := io.ReadAll(f)
			if err != nil {
				t.Fatal(err)
			}
			return b
		}
		if dzi := string(read("image.dzi")); !strings.Contains(dzi, `Width="200"`) || !strings.Contains(dzi, `Height="300"`) {
			t.Errorf("%s's image.dzi, want 200 × 300:\n%s", c.name, dzi)
		}
		tile, err := webp.Decode(bytes.NewReader(read("image_files/9/0_0.webp"))) // 300 px: level 9 is 1:1, one tile
		if err != nil {
			t.Fatal(err)
		}
		if !isRed(tile.At(c.block.X, c.block.Y)) || isRed(tile.At(200-c.block.X, 300-c.block.Y)) {
			t.Errorf("%s's tile: %v at %v and %v opposite; want red only at %v", c.name, tile.At(c.block.X, c.block.Y), c.block,
				tile.At(200-c.block.X, 300-c.block.Y), c.block)
		}

		_, grid := makeOf(t, GridRecipe, source)
		gw, gh := int(binary.LittleEndian.Uint16(grid[8:])), int(binary.LittleEndian.Uint16(grid[10:]))
		gx, gy := c.block.X*gw/200, c.block.Y*gh/300
		at := 16 + (gy*gw+gx)*4
		if gw != 341 || gh != 512 || !isRed(color.RGBA{grid[at], grid[at+1], grid[at+2], grid[at+3]}) {
			t.Errorf("%s's grid is %d × %d, %v at (%d, %d); want 341 × 512, red there", c.name, gw, gh, grid[at:at+4], gx, gy)
		}

		params, err := json.Marshal(Region{Px: [4]int{c.block.X - 10, c.block.Y - 10, 20, 20}, Format: "raw"})
		if err != nil {
			t.Fatal(err)
		}
		res, err := recipeNamed(t, RegionRecipe).Run(t.Context(), Job{SourcePath: source, Dir: t.TempDir(), Tools: checkoutTools(t),
			Derivative: store.Derivative{Params: params}})
		if err != nil {
			t.Fatalf("%s's region: %v", c.name, err)
		}
		cell, err := os.ReadFile(res.Path)
		if err != nil {
			t.Fatal(err)
		}
		mid := 16 + (10*20+10)*3
		if w, h := binary.LittleEndian.Uint16(cell[8:]), binary.LittleEndian.Uint16(cell[10:]); w != 20 || h != 20 || cell[12] != 3 ||
			!isRed(color.RGBA{cell[mid], cell[mid+1], cell[mid+2], 255}) {
			t.Errorf("%s's region round %v: %d × %d of %d channels, middle %v; want 20 × 20 RGB, red", c.name, c.block, w, h, cell[12], cell[mid:mid+3])
		}
	}
}

// A Draco GLB is refused with words, for good: Spiffa has no Draco decoder.
func TestDracoIsRefused(t *testing.T) {
	// box.glb's JSON with Draco named as required: the tools never read on
	box, err := os.ReadFile(filepath.Join(derivetest.Fixtures(t), "box.glb"))
	if err != nil {
		t.Fatal(err)
	}
	draco := filepath.Join(t.TempDir(), "draco.glb")
	if err := os.WriteFile(draco, withRequired(t, box, "KHR_draco_mesh_compression"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, recipe := range []string{StatsRecipe, ViewCopyRecipe} {
		_, err := recipeNamed(t, recipe).Run(t.Context(), Job{SourcePath: draco, Dir: t.TempDir(), Tools: checkoutTools(t)})
		if err == nil || !strings.Contains(err.Error(), "Draco-compressed GLBs are not supported") || isTransient(err) {
			t.Errorf("%s of a Draco GLB: %v, want Draco-compressed GLBs are not supported", recipe, err)
		}
	}
}

// withRequired is a GLB with ext added to its JSON's extensionsUsed and
// extensionsRequired.
func withRequired(t *testing.T, glb []byte, ext string) []byte {
	t.Helper()
	length := int(uint32(glb[12]) | uint32(glb[13])<<8 | uint32(glb[14])<<16 | uint32(glb[15])<<24)
	var doc map[string]any
	if err := json.Unmarshal(glb[20:20+length], &doc); err != nil {
		t.Fatal(err)
	}
	doc["extensionsUsed"], doc["extensionsRequired"] = []string{ext}, []string{ext}
	chunk, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	for len(chunk)%4 != 0 {
		chunk = append(chunk, ' ')
	}
	rest := glb[20+length:]
	out := append([]byte{}, glb[:20]...)
	out = append(out, chunk...)
	out = append(out, rest...)
	putUint32 := func(at, v int) {
		out[at], out[at+1], out[at+2], out[at+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
	}
	putUint32(8, len(out))
	putUint32(12, len(chunk))
	return out
}

// The tools are installed once npm ci has run in their folder, and no
// longer once their lock file is newer than that run, as after an update.
func TestDeriveToolsStaleAfterLockChange(t *testing.T) {
	dir := t.TempDir()
	lock, packages := filepath.Join(dir, "package-lock.json"), filepath.Join(dir, "node_modules", ".package-lock.json")
	if err := os.Mkdir(filepath.Dir(packages), 0o755); err != nil {
		t.Fatal(err)
	}
	ranAt := time.Now().Add(-time.Hour).Truncate(time.Second)
	write := func(path string, at time.Time) {
		t.Helper()
		if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	refused := func(what string) {
		t.Helper()
		err := Installed(dir)
		if err == nil || !strings.Contains(err.Error(), dir) || !strings.Contains(err.Error(), "run spiffa setup") || isTransient(err) {
			t.Errorf("the tools %s: %v, want refused for good, naming %s and spiffa setup", what, err, dir)
		}
		// so what fails for it is queued again once they are installed
		if got := stamp(dir); got != "none" {
			t.Errorf("the stamp of the tools %s = %q, want none", what, got)
		}
	}
	write(lock, ranAt.Add(-time.Minute))
	refused("with no packages")
	write(packages, ranAt)
	if err := Installed(dir); err != nil {
		t.Errorf("the tools installed from this lock file: %v", err)
	}
	first := stamp(dir)
	if len(first) != 64 {
		t.Errorf("the stamp of the installed tools = %q, want a SHA-256", first)
	}
	// what they failed at is tried again by other scripts, with the same packages
	write(filepath.Join(dir, "stats.mjs"), ranAt)
	if got := stamp(dir); len(got) != 64 || got == first {
		t.Errorf("the stamp of the tools with another script = %q, was %q", got, first)
	}
	write(lock, ranAt)
	if err := Installed(dir); err != nil {
		t.Errorf("the tools installed as their lock file was written: %v", err)
	}
	write(lock, ranAt.Add(time.Minute))
	refused("older than their lock file")
}

// Tools that Spiffa stopped unpacking half-way may be two releases' mixed:
// they are refused for good, and stamped as not installed, so what fails
// meanwhile is made once they are whole.
func TestDeriveToolsUnpackedInPartAreRefused(t *testing.T) {
	home := t.TempDir()
	l := layout.Layout{DeriveDir: filepath.Join(home, "tools", "derive"), ToolsHome: filepath.Join(home, "tools")}
	files := fstest.MapFS{"a.mjs": {Data: []byte("a")}, "package-lock.json": {Data: []byte("{}")}}
	if _, err := l.Unpack(t.Context(), files); err != nil {
		t.Fatal(err)
	}
	packages := filepath.Join(l.DeriveDir, "node_modules", ".package-lock.json")
	if err := os.Mkdir(filepath.Dir(packages), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(packages, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Installed(l.DeriveDir); err != nil || stamp(l.DeriveDir) == "none" {
		t.Fatalf("the tools unpacked whole: %v, stamp %s", err, stamp(l.DeriveDir))
	}

	// the next release does not fit: its last file cannot be written
	files["a.mjs"] = &fstest.MapFile{Data: []byte("b")}
	files[strings.Repeat("z", 300)] = &fstest.MapFile{}
	if _, err := l.Unpack(t.Context(), files); err == nil {
		t.Fatal("unpacking a file with a name too long succeeded")
	}
	if err := Installed(l.DeriveDir); err == nil || isTransient(err) || !strings.Contains(err.Error(), "could not unpack them") || stamp(l.DeriveDir) != "none" {
		t.Errorf("the tools of a release that was not unpacked whole: %v, stamp %s; want them refused for good", err, stamp(l.DeriveDir))
	}
	delete(files, strings.Repeat("z", 300))
	if _, err := l.Unpack(t.Context(), files); err != nil {
		t.Fatal(err)
	}
	if err := Installed(l.DeriveDir); err != nil {
		t.Errorf("the tools once they are whole: %v", err)
	}
}

// A job refused for want of a tool is recorded under the stamp of no tools,
// not under the one the server found as it started: the packages that go and
// come back are the very same, and a server that starts with them makes the
// file. So is a picture whose browser is gone.
func TestAFileRefusedForWantOfToolsIsMadeOnceTheyAreBack(t *testing.T) {
	h := newHome(t)
	tools := checkoutTools(t)
	tools.TmpDir = files.TmpDir(h.dir)
	dir := t.TempDir()
	away := tools
	away.DeriveDir = dir // its stamp is the checkout's, as before its packages went
	src := h.source(t, "glTF")
	q := New(h.st, h.fs, away, recipeNamed(t, StatsRecipe))
	d := request(t, q, Request{Source: src, Recipe: StatsRecipe})
	stop := start(t, q)
	derivetest.Eventually(t, "the stats to fail", func() bool { return h.stateOf(d.DerivativeKey) == "failed" })
	stop()
	if got := h.derivative(t, d.DerivativeKey); got.ToolVersion != "none" || tools.StampOf("gltf") == "none" {
		t.Errorf("the refused stats are recorded under %q, with the tools' stamp %q; want none", got.ToolVersion, tools.StampOf("gltf"))
	}
	start(t, New(h.st, h.fs, tools, Recipe{Name: StatsRecipe, Rev: recipeNamed(t, StatsRecipe).Rev, Lane: "gltf", Timeout: time.Minute,
		Run: func(_ context.Context, j Job) (Result, error) { return output(j, "stats") }}))
	derivetest.Eventually(t, "the stats to be made", func() bool { return h.stateOf(d.DerivativeKey) == "done" })

	gone := tools.stampOfFailure(t.Context(), browserLane, fmt.Errorf("a picture: %w", missingTool{errors.New("no browser")}))
	if failed := tools.stampOfFailure(t.Context(), browserLane, errors.New("the page was empty")); gone != "none" || failed != tools.StampOf(browserLane) {
		t.Errorf("a picture without a browser is recorded under %q, one that failed under %q", gone, failed)
	}
}

// Tools that Spiffa could not unpack at all, so that nothing in their folder
// tells, are refused as the caller says: a job fails for good, and its stamp
// has it made once a start could unpack them.
func TestRefusedToolsRunNoJob(t *testing.T) {
	h := newHome(t)
	tools := checkoutTools(t)
	tools.TmpDir = files.TmpDir(h.dir)
	if err := tools.installed(); err != nil {
		t.Fatal(err)
	}
	refused := tools.Refused()
	if refused.StampOf(StatsRecipe) != "none" || refused.StampOf(FFmpegLane) != tools.StampOf(FFmpegLane) || tools.StampOf("") == "none" {
		t.Errorf("the stamps of refused tools are %v, of the tools before %v", refused.Stamps, tools.Stamps)
	}
	q := New(h.st, h.fs, refused, recipeNamed(t, StatsRecipe))
	d := request(t, q, Request{Source: h.source(t, "glTF"), Recipe: StatsRecipe})
	start(t, q)
	derivetest.Eventually(t, "the stats to fail", func() bool { return h.stateOf(d.DerivativeKey) == "failed" })
	if got := h.derivative(t, d.DerivativeKey); got.Attempts != 1 || !strings.Contains(got.Error, "could not unpack them") || got.ToolVersion != "none" {
		t.Errorf("the stats with refused tools = %+v, want failed once, saying why", got)
	}
}

// Without their packages, a recipe that needs the tools fails at once with
// what to do, and is not tried again.
func TestMissingDeriveToolsIsClearError(t *testing.T) {
	h := newHome(t)
	tools := checkoutTools(t)
	tools.DeriveDir, tools.TmpDir = t.TempDir(), files.TmpDir(h.dir)
	q := New(h.st, h.fs, tools, recipeNamed(t, StatsRecipe))
	q.retryAfter, q.wakeEvery = 10*time.Millisecond, 20*time.Millisecond
	box, err := os.ReadFile(filepath.Join(derivetest.Fixtures(t), "box.glb"))
	if err != nil {
		t.Fatal(err)
	}
	d := request(t, q, Request{Source: h.source(t, string(box)), Recipe: StatsRecipe})
	start(t, q)
	derivetest.Eventually(t, "the stats to fail", func() bool { return h.stateOf(d.DerivativeKey) == "failed" })
	time.Sleep(100 * time.Millisecond) // a few wakes, none of which runs it again
	got := h.derivative(t, d.DerivativeKey)
	if got.State != "failed" || got.Attempts != 1 || !strings.Contains(got.Error, "run spiffa setup (in a checkout: make derive), then retry") {
		t.Errorf("the stats without the tools = %+v, want failed once, saying to run spiffa setup or make derive, then retry", got)
	}
}

// gzip's twin of a stored file is its gzip, made in Spiffa and stored once.
func TestGzipRecipe(t *testing.T) {
	h := newHome(t)
	text := strings.Repeat(`{"the cap": "ochre"}`, 100)
	src := h.source(t, text)
	q := New(h.st, h.fs, h.tools(), recipeNamed(t, GzipRecipe))
	d := request(t, q, Request{Source: src, Recipe: GzipRecipe})
	start(t, q)
	derivetest.Eventually(t, "the gzip twin", func() bool { return h.stateOf(d.DerivativeKey) == "done" })
	got := h.derivative(t, d.DerivativeKey)
	twin, err := h.fs.Open(got.Output)
	if err != nil {
		t.Fatal(err)
	}
	defer twin.Close()
	info, err := twin.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if plain := gunzip(t, twin); plain != text || info.Size() >= int64(len(text)) {
		t.Errorf("the twin is %d bytes of %q, want the gzip of the %d bytes", info.Size(), plain, len(text))
	}
	if left := h.scratch(t); len(left) != 0 {
		t.Errorf("scratch left: %v", left)
	}
	if !strings.HasPrefix(got.ToolVersion, "Go ") {
		t.Errorf("the twin's tool version = %q, want Go's", got.ToolVersion)
	}
}

// A scene's map queued before a restart is drawn by the next queue from
// the params its row holds alone: the version's address on
// that queue's local listener, in capture mode at 512 × 512, its draw list
// on the map's own camera.
func TestSceneMapJobSurvivesRestart(t *testing.T) {
	h := newHome(t)
	before := h.tools()
	before.Port = 1
	d := request(t, New(h.st, h.fs, before, recipeNamed(t, SceneMapRecipe)), Request{Source: h.source(t, `{"scene": "yard-t"}`),
		Recipe: SceneMapRecipe, Params: ScenePicture{Slug: "scene-yard-t", N: 3, Role: "scene:7-rev", Size: "512x512"}})

	// the next start's queue, on another port, whose node writes the
	// address it was asked to draw as the picture
	after := h.tools()
	after.Port, after.Node, after.DeriveDir = 7999, tool(t, "page"), t.TempDir()
	if err := os.MkdirAll(filepath.Join(after.DeriveDir, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(after.DeriveDir, "node_modules", ".package-lock.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	start(t, New(h.st, h.fs, after, recipeNamed(t, SceneMapRecipe)))
	derivetest.Eventually(t, "the map", func() bool { return slices.Contains([]string{"done", "failed"}, h.stateOf(d.DerivativeKey)) })
	got := h.derivative(t, d.DerivativeKey)
	if got.State != "done" {
		t.Fatalf("the map after the restart = %+v, want made", got)
	}
	page, err := os.ReadFile(h.fs.Path(got.Output))
	if err != nil {
		t.Fatal(err)
	}
	if want := "http://127.0.0.1:7999/p/-/a/scene-yard-t/v/3?capture=1&mode=map&preset=map&role=scene%3A7-rev&size=512x512"; string(page) != want {
		t.Errorf("the map was drawn from %s, want %s", page, want)
	}
}

// gunzip is what r's gzip holds.
func gunzip(t *testing.T, r io.Reader) string {
	t.Helper()
	z, err := gzip.NewReader(r)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A picture's page is the version's address in its project, /p/<handle>/,
// and the old /a/ address for an asset in no project.
func TestCaptureURLHasHandle(t *testing.T) {
	for _, c := range []struct {
		url  string
		want string
	}{
		{Picture{Handle: "atlas", Slug: "char/a", N: 2, Role: "model", Size: "64x64"}.URL(8170), "http://127.0.0.1:8170/p/atlas/a/char/a/v/2?"},
		{ScenePicture{Handle: "atlas", Slug: "scene-a", N: 3, Role: "scene", Size: "64x64"}.URL(8170), "http://127.0.0.1:8170/p/atlas/a/scene-a/v/3?"},
		{Picture{Slug: "ref-a", N: 1, Role: "model", Size: "64x64"}.URL(8170), "http://127.0.0.1:8170/p/-/a/ref-a/v/1?"},
	} {
		if !strings.HasPrefix(c.url, c.want) {
			t.Errorf("the picture's page = %s, want %s…", c.url, c.want)
		}
	}
}
