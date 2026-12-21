package service_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/service"
)

// orientationOf is a file's meta.orientation, 0 when it has none.
func orientationOf(t *testing.T, meta json.RawMessage) int {
	t.Helper()
	var m struct {
		Orientation int `json:"orientation"`
	}
	if len(meta) > 0 {
		if err := json.Unmarshal(meta, &m); err != nil {
			t.Fatalf("meta %s: %v", meta, err)
		}
	}
	return m.Orientation
}

// redAt tells whether the colour is the turned-* fixtures' red block's.
func redAt(c color.Color) bool {
	r, g, b, _ := c.RGBA()
	return r>>8 > 160 && g>>8 < 90 && b>>8 < 90
}

// A phone photo with an EXIF orientation is Spiffa's upright picture: its
// size is the upright one (200 × 300 for turned-6.jpg and turned-8.jpg,
// stored 300 × 200), its orientation is recorded, it gets zoom tiles
// however small it is (the page never draws such a picture's original, as
// browsers turn it or not by its type), a region at upright pixels holds
// what shows there upright, and a note's spot is upright: its size, and
// its crop.
func TestTurnedPictureIsUpright(t *testing.T) {
	d := newDeriving(t, "20971520")
	v := d.publishPictures(t, "phone", map[string]string{"image": "turned-6.jpg", "variant:eight": "turned-8.jpg", "variant:flat": "small.png"})
	for _, c := range []struct {
		name        string
		pixels      []int
		orientation int
		tiled       bool
	}{
		{"turned-6.jpg", []int{200, 300}, 6, true},
		{"turned-8.jpg", []int{200, 300}, 8, true},
		{"small.png", []int{800, 600}, 1, false},
	} {
		f := fileNamed(t, v, c.name)
		if got := pixelsOf(t, f.Meta); !slices.Equal(got, c.pixels) || orientationOf(t, f.Meta) != c.orientation {
			t.Errorf("%s's meta %s, want pixels %v and orientation %d", c.name, f.Meta, c.pixels, c.orientation)
		}
		if tiled := len(d.rows(t, f.Hash, derive.TilesRecipe)) == 1 && f.Tiles != nil; tiled != c.tiled {
			t.Errorf("%s: tiles %+v, rows %+v; want tiles %v", c.name, f.Tiles, d.rows(t, f.Hash, derive.TilesRecipe), c.tiled)
		}
	}

	d.run(t)
	for _, c := range []struct {
		role, name string
		px         [4]int
	}{
		{"image", "turned-6.jpg", [4]int{170, 20, 20, 20}},
		{"variant:eight", "turned-8.jpg", [4]int{10, 260, 20, 20}},
	} {
		r := d.region(t, "phone", service.RegionInput{Role: c.role, Name: c.name, Px: c.px, Format: "raw"})
		cell := parseRawCell(t, d.blob(t, r.Hash))
		mid := cell.at(10, 10)
		if r.State != "done" || r.Size != [2]int{200, 300} || !redAt(color.RGBA{uint8(mid[0]), uint8(mid[1]), uint8(mid[2]), 255}) {
			t.Errorf("%s's region %v = %+v, middle %v; want it done, of a 200 × 300 picture, red", c.name, c.px, r, mid)
		}
	}

	th, err := d.svc.NewThread(t.Context(), owner, "", "phone", service.NewThreadInput{Body: "the red block", FileRole: "image",
		Anchor: json.RawMessage(`{"kind": "image", "name": "turned-6.jpg", "point": [0.9, 0.1]}`)})
	if err != nil {
		t.Fatal(err)
	}
	if got := sizeOf(t, th.Anchor); !slices.Equal(got, []int{200, 300}) {
		t.Errorf("the note's anchor %s, want size [200,300]", th.Anchor)
	}
	p := d.preview(t, th.ID)
	eventually(t, "the note's crop", func() bool {
		p = d.preview(t, th.ID)
		return p.State == "done"
	})
	crop, err := png.Decode(bytes.NewReader(d.blob(t, p.Hash)))
	if err != nil {
		t.Fatal(err)
	}
	if b := crop.Bounds(); b != image.Rect(0, 0, 200, 300) || !redAt(crop.At(180, 30)) || redAt(crop.At(20, 270)) {
		t.Errorf("the note's crop is %v, %v at (180, 30); want 200 × 300, red top right only", b, crop.At(180, 30))
	}
}

// An existing home, as the release before wrote it, keeps phone photos in
// the stored frame: their size is the stored one (300 × 200), with no
// orientation, and their tiles, grid and regions are of rev 1, as stored.
// Its notes were pinned in the frame the page or the agent saw: the
// stored one on the picture's zoom tiles (the tiles done before the note),
// on a WebP (which browsers do not turn) and by an agent (Spiffa's sizes
// and crops were stored), the upright one on a JPEG or PNG the page drew
// whole (browsers turn those). TurnPicturesUpright records each picture's
// orientation and its upright size, turns the stored-frame notes' spots
// and views upright and gives every note on a turned picture its upright
// size, and drops the turned pictures' derived files of rev 1, so they
// are made again upright, never shown stale. It runs once: a second run
// changes nothing.
func TestTurnPicturesUpright(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.upgrade(func(r *derive.Recipe) {
		if slices.Contains(derive.UprightRecipes, r.Name) {
			r.Rev = 1
		}
	})
	tiled := d.publishPictures(t, "tiled", map[string]string{"image": "turned-6.jpg"}).Files[0]
	whole := d.publishPictures(t, "whole", map[string]string{"image": "turned-8.jpg"}).Files[0]
	webp := d.publishPictures(t, "webp", map[string]string{"image": "turned-6.webp"}).Files[0]
	flat := d.publishPictures(t, "flat", map[string]string{"image": "small.png"}).Files[0]
	db, err := sql.Open("sqlite", "file:"+filepath.Join(d.home, "spiffa.db")+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// as the release before recorded them: the stored size, no orientation
	for _, f := range []string{tiled.Name, whole.Name, webp.Name} {
		if _, err := db.ExecContext(t.Context(), `UPDATE version_files SET meta = json_remove(json_set(meta, '$.pixels', json_array(300, 200)),
			'$.orientation') WHERE name = ?`, f); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE version_files SET meta = json_remove(meta, '$.orientation') WHERE name = 'small.png'`); err != nil {
		t.Fatal(err)
	}

	note := func(who service.Who, slug, name, spot string) string {
		t.Helper()
		th, err := d.svc.NewThread(t.Context(), who, "", slug, service.NewThreadInput{Body: "here", FileRole: "image",
			Anchor: json.RawMessage(`{"kind": "image", "name": "` + name + `", ` + spot + `,
				"view": {"rect": [0, 0, 0.5, 0.5], "channel": "rgb", "tile": false}}`)})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond) // the store's times are in milliseconds
		return th.ID
	}
	// on turned-6.jpg before its tiles were made, the page drew it whole,
	// upright: the block top right
	beforeTiles := note(owner, "tiled", tiled.Name, `"point": [0.9, 0.1]`)
	if got := d.rows(t, tiled.Hash, derive.TilesRecipe); len(got) != 1 || got[0].Rev != 1 {
		t.Fatalf("turned-6.jpg's tiles: %+v, want one of rev 1", got)
	}
	derivetest.FinishDerived(t, d.home, tiled.Hash, derive.TilesRecipe, []byte("the tiles, as stored"))
	time.Sleep(5 * time.Millisecond)
	// on its tiles, stored: the block top left
	onTiles := note(owner, "tiled", tiled.Name, `"rect": [0, 0, 0.2, 0.2]`)
	// v2 of the asset, the same blob: its note on the tiles too
	d.publishPictures(t, "tiled", map[string]string{"image": "turned-6.jpg"})
	if _, err := db.ExecContext(t.Context(), `UPDATE version_files SET meta = json_remove(json_set(meta, '$.pixels', json_array(300, 200)),
		'$.orientation') WHERE name = ?`, tiled.Name); err != nil {
		t.Fatal(err)
	}
	onTilesV2 := note(owner, "tiled", tiled.Name, `"point": [0.1, 0.1]`)
	byPage := note(owner, "whole", whole.Name, `"point": [0.1, 0.9]`)
	byAgent := note(agent, "whole", whole.Name, `"point": [0.1, 0.1]`)
	onWebP := note(owner, "webp", webp.Name, `"point": [0.1, 0.1]`)
	onFlat := note(owner, "flat", flat.Name, `"point": [0.25, 0.5]`)
	// Screenshots on the tiles: each pin is a point on its panel's
	// picture, in the frame that panel drew; panels may show other assets
	panel := func(label, slug, name string, x float64) string {
		return `{"label": "` + label + `", "asset": "` + slug + `", "version": 1, "role": "image", "name": "` + name +
			`", "rect": [` + strconv.FormatFloat(x, 'f', -1, 64) + `, 0, 0.25, 1]}`
	}
	shotNote := func(slug, name, panels, pins string) string {
		t.Helper()
		th, err := d.svc.NewThread(t.Context(), owner, "", slug, service.NewThreadInput{Body: "look", FileRole: "image",
			Anchor: json.RawMessage(`{"kind": "image", "name": "` + name + `", "view": {"rect": [0, 0, 0.5, 0.5], "channel": "rgb",
				"tile": false}, "screenshot": {"image": [1600, 400], "panels": [` + panels + `]}}`),
			Data: json.RawMessage(`{"pins": [` + pins + `], "shapes": []}`)})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
		return th.ID
	}
	// on the tiled JPEG: its own panel (turned), a plain PNG (kept), the
	// WebP (turned) and a pin off the picture
	shotOnTiles := shotNote("tiled", tiled.Name,
		panel("A", "tiled", tiled.Name, 0)+", "+panel("B", "flat", flat.Name, 0.25)+", "+panel("C", "webp", webp.Name, 0.5),
		`{"n": 1, "screen": [10, 10], "text": "", "panel": 0, "pin": {"point": [0.1, 0.1]}},
		{"n": 2, "screen": [500, 10], "text": "", "panel": 1, "pin": {"point": [0.25, 0.5]}},
		{"n": 3, "screen": [900, 10], "text": "", "panel": 2, "pin": {"point": [0.1, 0.2]}},
		{"n": 4, "screen": [1500, 10], "text": "", "panel": 3, "pin": null}`)
	// on the plain PNG, a panel of the tiled JPEG beside it: that pin turns
	shotOnFlat := shotNote("flat", flat.Name, panel("A", "flat", flat.Name, 0)+", "+panel("B", "tiled", tiled.Name, 0.25),
		`{"n": 1, "screen": [10, 10], "text": "", "panel": 0, "pin": {"point": [0.25, 0.5]}},
		{"n": 2, "screen": [500, 10], "text": "", "panel": 1, "pin": {"point": [0.1, 0.1]}}`)
	if got := d.rows(t, tiled.Hash, derive.RegionRecipe); len(got) == 0 {
		t.Fatal("turned-6.jpg has no crops of rev 1")
	}

	d.upgrade(nil)
	if err := d.svc.TurnPicturesUpright(t.Context()); err != nil {
		t.Fatal(err)
	}
	anchorOf := func(id string) (a struct {
		Size  []int     `json:"size"`
		Point []float64 `json:"point"`
		Rect  []float64 `json:"rect"`
		View  struct {
			Rect []float64 `json:"rect"`
		} `json:"view"`
	}) {
		t.Helper()
		th, err := d.st.FindThread(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(th.Anchor, &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	near := func(got, want []float64) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range got {
			if math.Abs(got[i]-want[i]) > 1e-9 {
				return false
			}
		}
		return true
	}
	for _, c := range []struct {
		why         string
		id          string
		size        []int
		point, rect []float64
		view        []float64
	}{
		{"a pin made before the tiles", beforeTiles, []int{200, 300}, []float64{0.9, 0.1}, nil, []float64{0, 0, 0.5, 0.5}},
		{"a rect on the tiles", onTiles, []int{200, 300}, nil, []float64{0.8, 0, 0.2, 0.2}, []float64{0.5, 0, 0.5, 0.5}},
		{"a pin on v2's tiles, the same blob", onTilesV2, []int{200, 300}, []float64{0.9, 0.1}, nil, []float64{0.5, 0, 0.5, 0.5}},
		{"a pin on a JPEG drawn whole", byPage, []int{200, 300}, []float64{0.1, 0.9}, nil, []float64{0, 0, 0.5, 0.5}},
		{"an agent's pin", byAgent, []int{200, 300}, []float64{0.1, 0.9}, nil, []float64{0, 0.5, 0.5, 0.5}},
		{"a pin on a WebP", onWebP, []int{200, 300}, []float64{0.9, 0.1}, nil, []float64{0.5, 0, 0.5, 0.5}},
		{"a pin on a picture with no orientation", onFlat, []int{800, 600}, []float64{0.25, 0.5}, nil, []float64{0, 0, 0.5, 0.5}},
	} {
		a := anchorOf(c.id)
		if !slices.Equal(a.Size, c.size) || !near(a.Point, c.point) || !near(a.Rect, c.rect) || !near(a.View.Rect, c.view) {
			t.Errorf("%s: size %v, point %v, rect %v, view %v; want %v, %v, %v, %v", c.why, a.Size, a.Point, a.Rect, a.View.Rect,
				c.size, c.point, c.rect, c.view)
		}
	}
	// the database as it was is kept, so a wrong turn can be undone
	snaps, _ := filepath.Glob(filepath.Join(d.home, "snapshots", "spiffa-*-before-upright.db"))
	if len(snaps) != 1 {
		t.Errorf("snapshots before the turn: %v, want one", snaps)
	}
	pinsOf := func(id string) (pins [][]float64, words string) {
		t.Helper()
		th, err := d.st.FindThread(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		var data struct {
			Pins []struct {
				Pin *struct {
					Point []float64 `json:"point"`
				} `json:"pin"`
			} `json:"pins"`
		}
		if err := json.Unmarshal(th.Comments[0].Data, &data); err != nil {
			t.Fatal(err)
		}
		for _, p := range data.Pins {
			if p.Pin == nil {
				pins = append(pins, nil)
				continue
			}
			pins = append(pins, p.Pin.Point)
		}
		return pins, service.AnchorWords(th.FileRole, th.Anchor, th.Comments[0].Data)
	}
	for _, c := range []struct {
		why   string
		id    string
		pins  [][]float64
		words string
	}{
		{"a Screenshot on the tiles", shotOnTiles, [][]float64{{0.9, 0.1}, {0.25, 0.5}, {0.8, 0.1}, nil},
			"turned-6.jpg screenshot 1600×400 of 100,0–200,150, 4 pins: 1 at 180,30, "},
		{"a Screenshot on a plain PNG with a panel of the tiles", shotOnFlat, [][]float64{{0.25, 0.5}, {0.9, 0.1}}, ""},
	} {
		pins, words := pinsOf(c.id)
		ok := len(pins) == len(c.pins)
		for i := 0; ok && i < len(pins); i++ {
			ok = (pins[i] == nil) == (c.pins[i] == nil) && (pins[i] == nil || near(pins[i], c.pins[i]))
		}
		if !ok || !strings.HasPrefix(words, c.words) {
			t.Errorf("%s: pins %v, words %q; want %v, %q…", c.why, pins, words, c.pins, c.words)
		}
	}
	for slug, want := range map[string][2]int{"tiled": {200, 300}, "whole": {200, 300}, "webp": {200, 300}, "flat": {800, 600}} {
		f := d.version(t, slug, 1).Files[0]
		orientation := map[string]int{"tiled": 6, "whole": 8, "webp": 6, "flat": 1}[slug]
		if got := pixelsOf(t, f.Meta); !slices.Equal(got, want[:]) || orientationOf(t, f.Meta) != orientation {
			t.Errorf("%s's row: %s, want pixels %v, orientation %d", slug, f.Meta, want, orientation)
		}
	}
	for _, recipe := range derive.UprightRecipes {
		for _, row := range d.rows(t, tiled.Hash, recipe) {
			if row.Rev != derive.UprightRev {
				t.Errorf("turned-6.jpg keeps %s of rev %d (%s)", recipe, row.Rev, row.State)
			}
		}
	}

	// a second run changes nothing
	before := anchorOf(onTiles)
	if err := d.svc.TurnPicturesUpright(t.Context()); err != nil {
		t.Fatal(err)
	}
	if after := anchorOf(onTiles); !near(after.Rect, before.Rect) {
		t.Errorf("a second run moved the rect from %v to %v", before.Rect, after.Rect)
	}
	if pins, _ := pinsOf(shotOnTiles); !near(pins[0], []float64{0.9, 0.1}) {
		t.Errorf("a second run moved the Screenshot's pin to %v", pins[0])
	}
	if again, _ := filepath.Glob(filepath.Join(d.home, "snapshots", "*.db")); len(again) != 1 {
		t.Errorf("a second run snapshotted again: %v", again)
	}
}
