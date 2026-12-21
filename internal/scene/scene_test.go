package scene_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/scene"
)

// testScene is the tests' draw list: a straight 100 m path along +z, from
// z = -50 to 50 at x = 0 and 4 m wide, on flat ground (n = 21, size 120,
// so a grid point every 6 m), with barn-3 at (10, 0, 4) and pine-1 at
// (-20, 0, 30). change, when given, edits it before it is parsed.
func testScene(t *testing.T, change func(*scene.DrawList)) *scene.DrawList {
	t.Helper()
	dl := scene.DrawList{
		Format: "spiffa-scene/3", Scene: "test-straight", Seed: 7, Size: 120, N: 21,
		Heights: make([]float64, 21*21),
		Path:    &scene.Path{Width: 4},
		Props: []scene.Prop{
			{ID: "barn-3", Kind: "barn", Asset: "barn", Kit: "architecture-kit.glb", Position: [3]float64{10, 0, 4}, Scale: 1},
			{ID: "pine-1", Kind: "pine", Asset: "pine-mature", Kit: "trees-kit.glb", Position: [3]float64{-20, 0, 30}, Yaw: 1.2, Scale: 1},
		},
	}
	for z := -50.0; z <= 50; z += 10 {
		dl.Path.Points = append(dl.Path.Points, [3]float64{0, 0, z})
	}
	if change != nil {
		change(&dl)
	}
	return reparse(t, dl)
}

// reparse is dl written as JSON and read back with Parse.
func reparse(t *testing.T, dl scene.DrawList) *scene.DrawList {
	t.Helper()
	if dl.Format == "" {
		dl.Format = "spiffa-scene/3"
	}
	raw, err := json.Marshal(dl)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := scene.Parse(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return parsed
}

// gridIndex is the index in Heights of the test scene's grid point nearest
// (x, z).
func gridIndex(x, z float64) int {
	return int(math.Round((x/120+0.5)*20))*21 + int(math.Round((z/120+0.5)*20))
}

// anchor is a scene anchor ParseAnchor accepts.
func anchor(t *testing.T, raw string) scene.Anchor {
	t.Helper()
	a, err := scene.ParseAnchor(json.RawMessage(raw))
	if err != nil {
		t.Fatalf("ParseAnchor(%s): %v", raw, err)
	}
	return a
}

func near(a, b, within float64) bool { return math.Abs(a-b) <= within }

const withPath = `{"format": "spiffa-scene/3", "scene": "yard-t", "seed": 1234, "request": {"kind": "yard-t", "seed": 7, "size": 8},
	"path": {"points": [[0, 0, 0], [3, 0, 4], [3, 0, 10]], "distances": [0, 5, 11], "width": 4}, "size": 120, "n": 2, "heights": [%s],
	"marks": {"poi": 5}, "overlays": [],
	"props": [
		{"id": "seat-0", "kind": "chair", "asset": "folding-chair", "kit": "props-kit.glb", "position": [1, 2, 3], "yaw": 0.5, "scale": 1, "tilt": 0, "fit": null, "quat": null},
		{"id": "yard-planter-0-0", "kind": "planter", "asset": null, "kit": null, "position": [4, 5, 6], "yaw": 0, "scale": 1, "tilt": 0, "fit": [0.9, 0.9, 0.9], "quat": null}]}`

// A draw list keeps its request, its path with the distances it gives and
// its props, whichever family of the format it names; a file Parse cannot
// draw is refused, saying why.
func TestParse(t *testing.T) {
	file := fmt.Sprintf(withPath, "0, 0, 0, 0")
	dl, err := scene.Parse(strings.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	if dl.Format != "spiffa-scene/3" || dl.Scene != "yard-t" || dl.Seed != 1234 || dl.Size != 120 || dl.N != 2 || dl.Path == nil ||
		dl.Path.Width != 4 || !reflect.DeepEqual(dl.Path.Distances, []float64{0, 5, 11}) {
		t.Errorf("draw list = %+v", dl)
	}
	want := []scene.Prop{
		{ID: "seat-0", Kind: "chair", Asset: "folding-chair", Kit: "props-kit.glb", Position: [3]float64{1, 2, 3}, Yaw: 0.5, Scale: 1},
		{ID: "yard-planter-0-0", Kind: "planter", Position: [3]float64{4, 5, 6}, Scale: 1},
	}
	if !reflect.DeepEqual(dl.Props, want) {
		t.Errorf("props = %+v, want %+v", dl.Props, want)
	}
	if other, err := scene.Parse(strings.NewReader(strings.Replace(file, "spiffa-scene/3", "game-scene/3", 1))); err != nil || other.Format != "game-scene/3" {
		t.Errorf("another family's format 3: %+v, %v", other, err)
	}
	var request map[string]any
	if err := json.Unmarshal(dl.Request, &request); err != nil || request["size"] != 8.0 {
		t.Errorf("request = %s (%v)", dl.Request, err)
	}

	for _, c := range []struct{ name, from, to, want string }{
		{"no format", `"format": "spiffa-scene/3", `, ``, `format: want "spiffa-scene/3", have ""`},
		{"an earlier format", `"format": "spiffa-scene/3"`, `"format": "spiffa-scene/2"`, `format: want "spiffa-scene/3", have "spiffa-scene/2"`},
		{"another family's later format", `"format": "spiffa-scene/3"`, `"format": "game-scene/4"`, `format: want "spiffa-scene/3", have "game-scene/4"`},
		{"a format of no family", `"format": "spiffa-scene/3"`, `"format": "-scene/3"`, `format: want "spiffa-scene/3", have "-scene/3"`},
		{"distances short of the path", `"distances": [0, 5, 11]`, `"distances": [0, 5]`, "path: distances: want 3 values, have 2"},
		{"distances that fall", `"distances": [0, 5, 11]`, `"distances": [0, 5, 4]`, "path: distances: they fall at point 2"},
		{"a path of one point", `[[0, 0, 0], [3, 0, 4], [3, 0, 10]], "distances": [0, 5, 11]`, `[[0, 0, 0]]`, "path: want at least 2 points, have 1"},
		{"a path below no width", `"width": 4`, `"width": -1`, "path: width: want 0 or more, have -1"},
		{"no size", `"size": 120`, `"size": -1`, "size: want more than 0, have -1"},
		{"a grid of one point", `"n": 2, "heights": [0, 0, 0, 0]`, `"n": 1, "heights": [0]`, "n: want at least 2, have 1"},
		{"heights short of the grid", `"heights": [0, 0, 0, 0]`, `"heights": [0, 0, 0]`, "heights: want 4 values, have 3"},
		{"not a draw list", `"points": [[`, `"points": [`, "draw list: "},
	} {
		changed := strings.Replace(file, c.from, c.to, 1)
		if changed == file {
			t.Fatalf("%s: the case changes nothing", c.name)
		}
		if _, err := scene.Parse(strings.NewReader(changed)); err == nil || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}

// A scene need not have a path, nor a path a width: one without a path has
// no place along it, and a line of no width has its edge on its centre.
func TestParseWithoutPath(t *testing.T) {
	dl, err := scene.Parse(strings.NewReader(`{"format": "spiffa-scene/3", "scene": "plaza", "size": 40, "n": 2, "heights": [0, 0, 0, 0], "props": []}`))
	if err != nil {
		t.Fatal(err)
	}
	if dl.Path != nil || dl.Seed != 0 {
		t.Errorf("draw list = %+v", dl)
	}
	if place, ok := dl.PathPlace(1, 0, 1); ok {
		t.Errorf("a place on no path: %+v", place)
	}
	line := reparse(t, scene.DrawList{Path: &scene.Path{Points: [][3]float64{{0, 0, 0}, {0, 0, 10}}}, Size: 40, N: 2, Heights: make([]float64, 4)})
	if place, ok := line.PathPlace(2, 0, 5); !ok || place.FromEdge != 2 || place.Side != "left" || place.Along != 5 {
		t.Errorf("on a line: %+v, %v", place, ok)
	}
}

// A path's distances, when it gives none, are its length on the ground
// from its first point: a climb adds nothing.
func TestDistancesAreGroundLength(t *testing.T) {
	dl := reparse(t, scene.DrawList{Path: &scene.Path{Points: [][3]float64{{0, 0, 0}, {3, 0, 4}, {3, 12, 9}}, Width: 4}, Size: 120, N: 2, Heights: make([]float64, 4)})
	if want := []float64{0, 5, 10}; !reflect.DeepEqual(dl.Path.Distances, want) {
		t.Errorf("distances = %v, want %v", dl.Path.Distances, want)
	}
	straight := testScene(t, nil)
	if got := straight.Path.Distances; len(got) != 11 || got[0] != 0 || got[5] != 50 || got[10] != 100 {
		t.Errorf("the test path's distances = %v", got)
	}
}

// pathCases is testdata/pathplace.json, the path rules the page's
// drawlist.js checks too.
type pathCases struct {
	Tolerance float64                    `json:"tolerance"`
	DrawLists map[string]json.RawMessage `json:"drawLists"`
	Distances []struct {
		Case, DrawList string
		Want           []float64
	} `json:"distances"`
	PathPlace []struct {
		Case, DrawList string
		At             [3]float64
		Want           struct {
			Along, FromEdge, Above float64
			Side                   string
		}
	} `json:"pathPlace"`
	PointAt []struct {
		Case, DrawList, Side string
		Along, FromEdge      float64
		Want                 [3]float64
	} `json:"pointAt"`
	HeightAt []struct {
		Case, DrawList string
		At             [2]float64
		Want           float64
	} `json:"heightAt"`
}

// Every case in testdata/pathplace.json holds.
func TestPathPlaceCases(t *testing.T) {
	raw, err := os.ReadFile("testdata/pathplace.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases pathCases
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if cases.Tolerance <= 0 || len(cases.PathPlace) == 0 {
		t.Fatalf("pathplace.json has no tolerance or no path places: %+v", cases)
	}
	lists := map[string]*scene.DrawList{}
	for name, file := range cases.DrawLists {
		dl, err := scene.Parse(bytes.NewReader(file))
		if err != nil {
			t.Fatalf("draw list %s: %v", name, err)
		}
		lists[name] = dl
	}
	list := func(name string) *scene.DrawList {
		t.Helper()
		dl, ok := lists[name]
		if !ok {
			t.Fatalf("no draw list %q", name)
		}
		return dl
	}
	agree := func(a, b float64) bool { return near(a, b, cases.Tolerance) }
	for _, c := range cases.Distances {
		got := list(c.DrawList).Path.Distances
		if len(got) != len(c.Want) {
			t.Errorf("distances, %s: %v, want %v", c.Case, got, c.Want)
			continue
		}
		for i := range got {
			if !agree(got[i], c.Want[i]) {
				t.Errorf("distances, %s: %v, want %v", c.Case, got, c.Want)
				break
			}
		}
	}
	for _, c := range cases.PathPlace {
		got, ok := list(c.DrawList).PathPlace(c.At[0], c.At[1], c.At[2])
		want := c.Want
		if !ok || got.Side != want.Side || !agree(got.Along, want.Along) || !agree(got.FromEdge, want.FromEdge) || got.Above == nil || !agree(*got.Above, want.Above) {
			t.Errorf("pathPlace, %s: PathPlace%v = %+v, want %+v", c.Case, c.At, got, want)
		}
	}
	for _, c := range cases.PointAt {
		got := list(c.DrawList).PointAt(c.Along, c.Side, c.FromEdge)
		if !agree(got[0], c.Want[0]) || !agree(got[1], c.Want[1]) || !agree(got[2], c.Want[2]) {
			t.Errorf("pointAt, %s: PointAt(%v, %s, %v) = %v, want %v", c.Case, c.Along, c.Side, c.FromEdge, got, c.Want)
		}
	}
	for _, c := range cases.HeightAt {
		if got := list(c.DrawList).HeightAt(c.At[0], c.At[1]); !agree(got, c.Want) {
			t.Errorf("heightAt, %s: HeightAt%v = %v, want %v", c.Case, c.At, got, c.Want)
		}
	}
}

// PointAt gives back the point a path place was taken from, on the ground,
// wherever the nearest path point is inside a segment.
func TestPointAtInvertsPathPlace(t *testing.T) {
	sloped := testScene(t, func(dl *scene.DrawList) {
		for i := range dl.Heights {
			dl.Heights[i] = float64(i%21) * 0.3 // rising along +z
		}
	})
	bent := reparse(t, scene.DrawList{Path: &scene.Path{Points: [][3]float64{{0, 0, 0}, {0, 1, 40}, {30, 2, 70}}, Width: 5}, Size: 120, N: 2, Heights: []float64{0, 1, 2, 3}})
	for _, c := range []struct {
		dl     *scene.DrawList
		points [][3]float64
	}{
		{sloped, [][3]float64{{-20, 0, -42}, {-3, 1, 0}, {3, 0, 13.3}, {7.5, 2, 49}, {14, 0, -0.5}, {0.4, 0, 22}}},
		{bent, [][3]float64{{-5, 0, 20}, {4, 0, 33}, {20, 0, 50}, {10, 3, 62}}},
	} {
		for _, p := range c.points {
			place, _ := c.dl.PathPlace(p[0], p[1], p[2])
			got := c.dl.PointAt(place.Along, place.Side, place.FromEdge)
			if !near(got[0], p[0], 1e-9) || !near(got[2], p[2], 1e-9) || !near(got[1], c.dl.HeightAt(p[0], p[2]), 1e-9) {
				t.Errorf("PointAt(PathPlace%v = %+v) = %v", p, place, got)
			}
		}
	}
}

const (
	mapCamera   = `"camera": {"projection": "orthographic", "position": [0, 300, 0], "target": [0, 0, 0], "fov": 50, "height": 120}`
	pointAnchor = `{"kind": "scene", "shape": "point", "point": [12.3, 0.4, -18], "normal": [0, 1, 0], "target": {"kind": "ground", "id": null},
		"path": {"along": 54.2, "side": "left", "fromEdge": 2.1, "above": 0.4}, "near": {"id": "barn-3", "kind": "barn", "distance": 4.2}, ` + mapCamera + `, "view": {"role": "scene:7", "mode": "map"}}`
)

// ParseAnchor takes each shape with what it needs and refuses the rest.
func TestParseAnchorShapes(t *testing.T) {
	const (
		path   = `"path": {"along": 54.2, "side": "left", "fromEdge": 2.1}`
		point  = `"point": [12.3, 0.4, -18]`
		camera = `"camera": {"projection": "perspective", "position": [30, 20, -10], "target": [0, 0, 0], "fov": 50}`
		shot   = `"screenshot": {"image": [1400, 900], "panels": [{"label": "A", "asset": "scene-yard-t", "version": 7, "role": "scene:7"}]}`
	)
	obj := func(fields ...string) string {
		return `{"kind": "scene", ` + strings.Join(fields, ", ") + `}`
	}
	for _, c := range []struct {
		name, anchor, err string // err: "" when it passes, else a part of the refusal
	}{
		{"a point", pointAnchor, ""},
		{"a point on a scene without a path", obj(`"shape": "point"`, point, `"target": {"kind": "ground"}`), ""},
		{"a point with the prop nearest it", obj(`"shape": "point"`, point, `"near": {"id": "pine-1", "kind": "pine", "distance": 0}`), ""},
		{"an adjust on a scene without a path", obj(`"shape": "adjust"`, point, `"adjust": {"id": "barn-3", "move": [1, 0, 0]}`), ""},
		{"a point in a compare panel", obj(`"shape": "point"`, point, path, camera, `"page": {"asset": "scene-yard-t", "version": 3}`), ""},
		{"a point on a prop", obj(`"shape": "point"`, point, path, `"target": {"kind": "barn", "id": "barn-3"}`), ""},
		{"a span", obj(`"shape": "span"`, `"span": {"from": 40, "to": 75, "side": "left"}`), ""},
		{"a span on both sides", obj(`"shape": "span"`, `"span": {"from": 0, "to": 0.5, "side": "both"}`, camera), ""},
		{"an area", obj(`"shape": "area"`, `"area": [[0, 0], [10, 0], [10, 10]]`), ""},
		{"an adjust", obj(`"shape": "adjust"`, point, path, `"adjust": {"id": "barn-3", "move": [-2, 0, 0.5], "yaw": -30}`), ""},
		{"an adjust that only turns", obj(`"shape": "adjust"`, point, path, `"adjust": {"id": "barn-3", "yaw": 15}`), ""},
		{"an adjust that only moves", obj(`"shape": "adjust"`, point, path, `"adjust": {"id": "barn-3", "move": [0, 0, 2]}`), ""},
		{"a screenshot", obj(`"shape": "screenshot"`, mapCamera, `"view": {"mode": "map"}`, shot), ""},
		{"a screenshot of no panel", obj(`"shape": "screenshot"`, camera, `"screenshot": {"image": [800, 600], "panels": []}`), ""},
		{"a screenshot with its panel's size", obj(`"shape": "screenshot"`, mapCamera, `"view": {"role": "scene:7", "mode": "map", "size": [700, 600]}`, shot), ""},

		{"another kind", `{"kind": "model", "shape": "point", ` + point + `, ` + path + `}`, `kind`},
		{"no kind", `{"shape": "point", ` + point + `, ` + path + `}`, `kind`},
		{"not an object", `[1, 2]`, `scene anchor`},
		{"null", `null`, `kind`},
		{"another shape", obj(`"shape": "line"`, point, path), `shape`},
		{"a point without its point", obj(`"shape": "point"`, path), `"point"`},
		{"a path place without its point", obj(`"shape": "point"`, path, camera), `"point"`},
		{"a near without its kind", obj(`"shape": "point"`, point, `"near": {"id": "pine-1", "distance": 3}`), `near`},
		{"a near of a negative distance", obj(`"shape": "point"`, point, `"near": {"id": "pine-1", "kind": "pine", "distance": -1}`), `near`},
		{"a point of 2 numbers", obj(`"shape": "point"`, `"point": [1, 2]`, path), `point`},
		{"a point of 4 numbers", obj(`"shape": "point"`, `"point": [1, 2, 3, 4]`, path), `point`},
		{"a normal of 2 numbers", obj(`"shape": "point"`, point, path, `"normal": [0, 1]`), `normal`},
		{"a number out of range", obj(`"shape": "point"`, `"point": [1e999, 0, 0]`, path), `scene anchor`},
		{"a path place without a side", obj(`"shape": "point"`, point, `"path": {"along": 5, "fromEdge": 1}`), `side`},
		{"a path side of neither", obj(`"shape": "point"`, point, `"path": {"along": 5, "side": "both", "fromEdge": 1}`), `side`},
		{"a path place without fromEdge", obj(`"shape": "point"`, point, `"path": {"along": 5, "side": "left"}`), `fromEdge`},
		{"a path place without along", obj(`"shape": "point"`, point, `"path": {"side": "left", "fromEdge": 1}`), `along`},
		{"a target without a kind", obj(`"shape": "point"`, point, path, `"target": {"id": "barn-3"}`), `target`},
		{"a span without its span", obj(`"shape": "span"`), `"span"`},
		{"a span of no length", obj(`"shape": "span"`, `"span": {"from": 40, "to": 40, "side": "left"}`), `from`},
		{"a span backwards", obj(`"shape": "span"`, `"span": {"from": 75, "to": 40, "side": "left"}`), `from`},
		{"a span without its end", obj(`"shape": "span"`, `"span": {"from": 40, "side": "left"}`), `"to"`},
		{"a span without its start", obj(`"shape": "span"`, `"span": {"to": 40, "side": "left"}`), `"from"`},
		{"a span on no side", obj(`"shape": "span"`, `"span": {"from": 40, "to": 75}`), `side`},
		{"an area of 2 corners", obj(`"shape": "area"`, `"area": [[0, 0], [10, 0]]`), `3 corners`},
		{"an area corner of 3 numbers", obj(`"shape": "area"`, `"area": [[0, 0], [10, 0], [10, 10, 1]]`), `area`},
		{"an adjust without its point", obj(`"shape": "adjust"`, path, `"adjust": {"id": "barn-3", "yaw": 15}`), `"point"`},
		{"an adjust without its adjust", obj(`"shape": "adjust"`, point, path), `"adjust"`},
		{"an adjust without an id", obj(`"shape": "adjust"`, point, path, `"adjust": {"yaw": 15}`), `id`},
		{"an adjust that does nothing", obj(`"shape": "adjust"`, point, path, `"adjust": {"id": "barn-3"}`), `move`},
		{"an adjust move of 2 numbers", obj(`"shape": "adjust"`, point, path, `"adjust": {"id": "barn-3", "move": [1, 2]}`), `move`},
		{"a screenshot with a point", obj(`"shape": "screenshot"`, point, mapCamera, shot), `point`},
		{"a screenshot without a camera", obj(`"shape": "screenshot"`, shot), `"camera"`},
		{"a screenshot without its picture", obj(`"shape": "screenshot"`, mapCamera), `"screenshot"`},
		{"a screenshot image of 1 number", obj(`"shape": "screenshot"`, mapCamera, `"screenshot": {"image": [1400], "panels": []}`), `image`},
		{"a projection named ortho", obj(`"shape": "point"`, point, path, `"camera": {"projection": "ortho", "position": [0, 300, 0], "target": [0, 0, 0], "height": 90}`), `projection`},
		{"a fisheye", obj(`"shape": "point"`, point, path, `"camera": {"projection": "fisheye", "position": [0, 300, 0], "target": [0, 0, 0]}`), `projection`},
		{"orthographic without a height", obj(`"shape": "point"`, point, path, `"camera": {"projection": "orthographic", "position": [0, 300, 0], "target": [0, 0, 0]}`), `height`},
		{"a camera without a target", obj(`"shape": "point"`, point, path, `"camera": {"projection": "perspective", "position": [0, 30, 0]}`), `camera`},
		{"a view in another mode", obj(`"shape": "point"`, point, path, `"view": {"mode": "top"}`), `mode`},
		{"a view size of 1 number", obj(`"shape": "point"`, point, path, `"view": {"size": [700]}`), `size`},
		{"a view size of no width", obj(`"shape": "point"`, point, path, `"view": {"size": [0, 600]}`), `size`},
		{"a page without its version", obj(`"shape": "point"`, point, path, `"page": {"asset": "scene-yard-t"}`), `page`},
		{"an unknown key", obj(`"shape": "point"`, point, path, `"import": {"batch": 2}`), `"import"`},
		{"an unknown key in the path place", obj(`"shape": "point"`, point, `"path": {"along": 1, "side": "left", "fromPathEdge": 1}`), `"fromPathEdge"`},
		{"an unknown key in the camera", obj(`"shape": "point"`, point, path, `"camera": {"projection": "orthographic", "position": [0, 300, 0], "target": [0, 0, 0], "halfHeight": 90}`), `"halfHeight"`},
		{"an unknown key in a panel", obj(`"shape": "screenshot"`, mapCamera, `"screenshot": {"image": [1400, 900], "panels": [{"label": "A", "zoom": 2}]}`), `"zoom"`},
		{"white space after the anchor", pointAnchor + " \n", ""},
		{"a word after a point", pointAnchor + ` x`, `follows`},
		{"a bracket after a span", obj(`"shape": "span"`, `"span": {"from": 40, "to": 75, "side": "left"}`) + `]`, `follows`},
		{"a second anchor", pointAnchor + ` {}`, `follows`},
	} {
		_, err := scene.ParseAnchor(json.RawMessage(c.anchor))
		switch {
		case c.err == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.err != "" && err == nil:
			t.Errorf("%s: passed, want a refusal about %s", c.name, c.err)
		case c.err != "" && !strings.Contains(err.Error(), c.err):
			t.Errorf("%s: %q, want a refusal about %s", c.name, err, c.err)
		}
	}
}

// A pin made in Map carries the camera the viewer's rig gives there, and it
// goes back out as JSON that reads the same.
func TestMapPinPasses(t *testing.T) {
	a := anchor(t, pointAnchor)
	if a.Camera == nil || a.Camera.Projection != "orthographic" || a.Camera.Height == nil || *a.Camera.Height != 120 {
		t.Fatalf("camera = %+v", a.Camera)
	}
	out, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	again, err := scene.ParseAnchor(out)
	if err != nil || !reflect.DeepEqual(again, a) {
		t.Errorf("written as %s and read back: %+v, %v", out, again, err)
	}
}

func TestWordsPoint(t *testing.T) {
	want := "scene:7 at (12.3, 0.4, -18.0), 54.2 m along the path, 2.1 m off its left edge, on ground, near barn-3 (barn) 4.2 m away; camera map"
	if got := scene.Words("scene:7", anchor(t, pointAnchor), nil); got != want {
		t.Errorf("Words = %q\n         want %q", got, want)
	}
}

// A note on a scene without a path, made on a version whose file may be
// missing: its words need neither.
func TestWordsWithoutPath(t *testing.T) {
	a := anchor(t, `{"kind": "scene", "shape": "point", "point": [-15.94, -0.21, 13.5], "target": {"kind": "ground"},
		"near": {"id": "well-1", "kind": "well", "distance": 3.04},
		"camera": {"projection": "perspective", "position": [30, 20, -10], "target": [-15.9, 0, 13.5], "fov": 50}}`)
	want := "scene:7 at (-15.9, -0.2, 13.5), on ground, near well-1 (well) 3.0 m away; camera 3D"
	if got := scene.Words("scene:7", a, nil); got != want {
		t.Errorf("Words = %q\n         want %q", got, want)
	}
}

func TestWordsSpanAreaAdjustScreenshot(t *testing.T) {
	const shot = `{"kind": "scene", "shape": "screenshot", ` + mapCamera + `, "screenshot": {"image": [1400, 900], "panels": [{"label": "A", "asset": "scene-yard-t", "version": 7, "role": "scene:7"}]}}`
	for _, c := range []struct {
		name, role, anchor, data, want string
	}{
		{"span", "scene:7", `{"kind": "scene", "shape": "span", "span": {"from": 40, "to": 75, "side": "left"}}`, ``,
			"scene:7 along the path 40.0–75.0 m, left side"},
		{"span on both sides", "scene:7", `{"kind": "scene", "shape": "span", "span": {"from": 40, "to": 75, "side": "both"}}`, ``,
			"scene:7 along the path 40.0–75.0 m, both sides"},
		{"area", "scene:7", `{"kind": "scene", "shape": "area", "area": [[2, -27], [22, -27], [22, -14], [12, -8], [2, -14]]}`, ``,
			"scene:7 area of 5 corners around (12.0, -18.0), 320 m²"},
		{"adjust", "scene:7", `{"kind": "scene", "shape": "adjust", "point": [10, 0, 4], "target": {"kind": "barn", "id": "barn-3"},
			"path": {"along": 54.2, "side": "left", "fromEdge": 6}, "adjust": {"id": "barn-3", "move": [-2, 0, 0.5], "yaw": -30}}`, ``,
			"scene:7 adjust barn-3 (barn) at 54.2 m along the path, left: 2.0 m toward the path, 0.5 m along it, turn -30°"},
		{"adjust away, back and up, on the right", "scene:7", `{"kind": "scene", "shape": "adjust", "point": [-10, 0, 4],
			"path": {"along": 54, "side": "right", "fromEdge": 8}, "adjust": {"id": "p1", "move": [-1.5, 0.4, -3]}}`, ``,
			"scene:7 adjust p1 at 54.0 m along the path, right: 1.5 m away from the path, 3.0 m back along it, 0.4 m up"},
		{"adjust on a scene without a path", "scene:7", `{"kind": "scene", "shape": "adjust", "point": [10, 0, 4], "target": {"kind": "shed", "id": "shed-3"},
			"adjust": {"id": "shed-3", "move": [2, 0, -0.5], "yaw": 15}}`, ``,
			"scene:7 adjust shed-3 (shed) at (10.0, 0.0, 4.0): 2.0 m toward +x, 0.5 m toward -z, turn 15°"},
		{"a pin inside the path's edge", "scene:7", `{"kind": "scene", "shape": "point", "point": [0.5, 0, 3], "target": {"kind": "path"},
			"path": {"along": 12.3, "side": "left", "fromEdge": -1.5}}`, ``,
			"scene:7 at (0.5, 0.0, 3.0), 12.3 m along the path, 1.5 m inside its left edge, on path"},
		{"screenshot", "scene:7", shot, `{"pins": [
				{"n": 1, "screen": [700, 450], "text": "here", "panel": 0, "pin": {"point": [12.3, 0.4, -18], "target": {"kind": "ground"}, "path": {"along": 54.2, "side": "left", "fromEdge": 2.1}}},
				{"n": 2, "screen": [10, 10], "text": "the sky", "panel": 0, "pin": null}],
			"shapes": [{"type": "arrow", "points": [[1, 2], [3, 4]]}]}`,
			"scene:7 screenshot 1400×900, 2 pins: 1 54.2 m along the path, left, 2 off the scene; camera map"},
		{"screenshot of one pin on a scene without a path", "scene:7", shot, `{"pins": [{"n": 1, "pin": {"point": [1, 0, 3], "target": {"kind": "ground"}}}]}`,
			"scene:7 screenshot 1400×900, 1 pin: 1 at (1.0, 0.0, 3.0); camera map"},
		{"screenshot with no pins, by a named camera", "scene:7",
			`{"kind": "scene", "shape": "screenshot", "camera": {"name": "entry", "projection": "perspective", "position": [0, 1.6, -58], "target": [0, 1.2, -30], "fov": 50},
			"screenshot": {"image": [1280, 720], "panels": []}}`, ``,
			"scene:7 screenshot 1280×720; camera entry"},
		{"a pin on a prop, on no file, with no camera", "", `{"kind": "scene", "shape": "point", "point": [10.5, 2, 4.2],
			"target": {"kind": "barn", "id": "barn-3"}, "path": {"along": 54.2, "side": "left", "fromEdge": 8.5}}`, ``,
			"scene at (10.5, 2.0, 4.2), 54.2 m along the path, 8.5 m off its left edge, on barn-3 (barn)"},
	} {
		if got := scene.Words(c.role, anchor(t, c.anchor), json.RawMessage(c.data)); got != c.want {
			t.Errorf("%s: Words = %q\n%*s want %q", c.name, got, len(c.name)+9, "", c.want)
		}
	}
}

// On a scene without a path every spot stays at its world point, a span
// has nowhere to be, and a moved note names the prop nearest it.
func TestReanchorWithoutPath(t *testing.T) {
	plain := func(change func(*scene.DrawList)) *scene.DrawList {
		return testScene(t, func(dl *scene.DrawList) {
			dl.Path = nil
			if change != nil {
				change(dl)
			}
		})
	}
	same, raised := plain(nil), plain(func(dl *scene.DrawList) { dl.Heights[gridIndex(6, 0)] = 0.3 })
	barnMoved := plain(func(dl *scene.DrawList) { dl.Props[0].Position[0] = 12 })
	ground := anchor(t, `{"kind": "scene", "shape": "point", "point": [6, 0, 0], "target": {"kind": "ground"}}`)
	onBarn := anchor(t, `{"kind": "scene", "shape": "point", "point": [10.5, 2, 4.2], "target": {"kind": "barn", "id": "barn-3"}}`)
	span := anchor(t, `{"kind": "scene", "shape": "span", "span": {"from": 20, "to": 60, "side": "left"}}`)
	withPlace := anchor(t, `{"kind": "scene", "shape": "point", "point": [6, 0, 0], "target": {"kind": "ground"}, "path": {"along": 50, "side": "left", "fromEdge": 4}}`)
	for _, c := range []struct {
		name     string
		a        scene.Anchor
		old, new *scene.DrawList
		want     string
	}{
		{"a spot, the same file", ground, same, same, "current"},
		{"a spot, the ground raised by it", ground, same, raised, "outdated"},
		{"a spot, no old file", ground, nil, same, "current"},
		{"a spot whose path is gone", withPlace, testScene(t, nil), same, "current"},
		{"a spot whose path is gone, no old file", withPlace, nil, same, "current"},
		{"a pin on a prop, the same file", onBarn, same, same, "current"},
		{"a span", span, same, same, "outdated"},
		{"a span whose path is gone", span, testScene(t, nil), same, "outdated"},
	} {
		if got := scene.Reanchor(c.a, c.old, c.new); got.State != c.want {
			t.Errorf("%s: %s, want %s", c.name, got.State, c.want)
		}
	}
	moved := scene.Reanchor(onBarn, same, barnMoved)
	if moved.State != "moved" || moved.Anchor.Path != nil || moved.Anchor.Near == nil || moved.Anchor.Near.ID != "pine-1" {
		t.Errorf("a pin on a moved prop: %+v %+v", moved, moved.Anchor)
	}
	shifted := testScene(t, func(dl *scene.DrawList) {
		for i := range dl.Path.Points {
			dl.Path.Points[i][0] = 1
		}
	})
	if got := scene.Reanchor(withPlace, testScene(t, nil), shifted); got.State != "moved" || got.Anchor.Near == nil ||
		got.Anchor.Near.ID != "barn-3" || got.Anchor.Near.Distance != 5 {
		t.Errorf("a spot carried by its path: %+v", got.Anchor)
	}
}

// Reanchor carries a note to a new version's draw list: current, moved
// (with its anchor at the new place) or outdated.
func TestReanchor(t *testing.T) {
	same := testScene(t, nil)
	shifted := testScene(t, func(dl *scene.DrawList) { // the path 1 m to +x
		for i := range dl.Path.Points {
			dl.Path.Points[i][0] = 1
		}
	})
	raised := testScene(t, func(dl *scene.DrawList) { dl.Heights[gridIndex(6, 0)] = 0.3 })
	raisedAll := testScene(t, func(dl *scene.DrawList) { // the same shape, 0.3 m higher
		for i := range dl.Heights {
			dl.Heights[i] = 0.3
		}
	})
	shortPath := testScene(t, func(dl *scene.DrawList) { dl.Path.Points = dl.Path.Points[:6] }) // z = -50 to 0
	barnAt := func(x float64) *scene.DrawList {
		return testScene(t, func(dl *scene.DrawList) { dl.Props[0].Position[0] = x })
	}
	noBarn := testScene(t, func(dl *scene.DrawList) { dl.Props = dl.Props[1:] })
	rockNear := testScene(t, func(dl *scene.DrawList) {
		dl.Props = append(dl.Props, scene.Prop{ID: "rock-9", Kind: "rock", Position: [3]float64{7, 0, 1}, Scale: 1})
	})
	rockInArea := testScene(t, func(dl *scene.DrawList) {
		dl.Props = append(dl.Props, scene.Prop{ID: "rock-9", Kind: "rock", Position: [3]float64{-25, 0, 15}, Scale: 1})
	})
	raisedInArea := testScene(t, func(dl *scene.DrawList) { dl.Heights[gridIndex(-24, 18)] = 0.2 })
	bent := testScene(t, func(dl *scene.DrawList) { // a left turn at z = 0
		dl.Path.Points = [][3]float64{{0, 0, -50}, {0, 0, 0}, {30, 0, 30}}
	})
	slope := func(dl *scene.DrawList) { // the ground rising 20% to +x
		for i := range dl.Heights {
			dl.Heights[i] = 0.2 * (float64(i/21)*6 - 60)
		}
	}
	sloped := testScene(t, slope)
	slopedShifted := testScene(t, func(dl *scene.DrawList) {
		slope(dl)
		for i := range dl.Path.Points {
			dl.Path.Points[i][0] = 1
		}
	})
	slopedShiftedBump := testScene(t, func(dl *scene.DrawList) {
		slope(dl)
		for i := range dl.Path.Points {
			dl.Path.Points[i][0] = 1
		}
		dl.Heights[gridIndex(6, 0)] += 0.5
	})
	nudged := testScene(t, func(dl *scene.DrawList) { // the path 0.1 m to +x
		for i := range dl.Path.Points {
			dl.Path.Points[i][0] = 0.1
		}
	})
	nudgedRaised := testScene(t, func(dl *scene.DrawList) {
		for i := range dl.Path.Points {
			dl.Path.Points[i][0] = 0.1
		}
		for i := range dl.Heights {
			dl.Heights[i] = 0.3
		}
	})
	barnIsShed := testScene(t, func(dl *scene.DrawList) { dl.Props[0].Kind = "shed" })
	// a path that turns back: up x along +z to z = 20, across to x + 20,
	// and back down; both of its long legs cross z = 0
	turnsBack := func(x float64) *scene.DrawList {
		return testScene(t, func(dl *scene.DrawList) {
			dl.Path.Points = [][3]float64{{x, 0, -50}, {x, 0, 20}, {x + 20, 0, 20}, {x + 20, 0, -50}}
		})
	}

	ground := anchor(t, `{"kind": "scene", "shape": "point", "point": [6, 0, 0], "target": {"kind": "ground"}, "path": {"along": 50, "side": "left", "fromEdge": 4}}`)
	far := anchor(t, `{"kind": "scene", "shape": "point", "point": [-40, 0, 0], "target": {"kind": "ground"}, "path": {"along": 50, "side": "right", "fromEdge": 38}}`)
	onBarn := anchor(t, `{"kind": "scene", "shape": "point", "point": [10.5, 2, 4.2], "target": {"kind": "barn", "id": "barn-3"}, "path": {"along": 54.2, "side": "left", "fromEdge": 8.5}}`)
	turnBarn := anchor(t, `{"kind": "scene", "shape": "adjust", "point": [10, 0, 4], "path": {"along": 54, "side": "left", "fromEdge": 8}, "adjust": {"id": "barn-3", "yaw": -30}}`)
	span := anchor(t, `{"kind": "scene", "shape": "span", "span": {"from": 20, "to": 60, "side": "left"}}`)
	area := anchor(t, `{"kind": "scene", "shape": "area", "area": [[-30, 10], [-20, 10], [-20, 20], [-30, 20]]}`)
	byAlong := anchor(t, `{"kind": "scene", "shape": "point", "point": [6, 0, 0], "target": {"kind": "ground"}, "path": {"along": 50, "side": "left", "fromEdge": 4}}`)
	// outside the turn the corner is the nearest path point, where a place
	// carried by its distance along, side and edge would land 4 m away
	outsideBend := anchor(t, `{"kind": "scene", "shape": "point", "point": [-8, 0, 4], "target": {"kind": "ground"}, "path": {"along": 50, "side": "right", "fromEdge": 6.94}}`)
	beyondShort := anchor(t, `{"kind": "scene", "shape": "point", "point": [6, 0, 10], "target": {"kind": "ground"}, "path": {"along": 60, "side": "left", "fromEdge": 4}}`)
	// 5 cm left of the middle: a path 0.1 m over has it on its right, so it
	// is carried over, landing 0.1 m away
	midPath := anchor(t, `{"kind": "scene", "shape": "point", "point": [0.05, 0, 0], "target": {"kind": "path"}, "path": {"along": 50, "side": "left", "fromEdge": -1.95}}`)
	onSlope := anchor(t, `{"kind": "scene", "shape": "point", "point": [6, 1.2, 0], "target": {"kind": "ground"}, "path": {"along": 50, "side": "left", "fromEdge": 4}}`)
	// 4 m left of the way back down, at z = 0: the first leg crosses z = 0
	// too, 8 m away
	// a pin on a pond: the page's pick gives water its id, which names an
	// entry of water, not a prop, so it is carried as a spot
	onPond := anchor(t, `{"kind": "scene", "shape": "point", "point": [-30, -0.2, 30], "target": {"kind": "water", "id": "pond-1"}, "path": {"along": 80, "side": "right", "fromEdge": 28}}`)
	nearPond := anchor(t, `{"kind": "scene", "shape": "point", "point": [6, 0, 0], "target": {"kind": "water", "id": "pond-1"}, "path": {"along": 50, "side": "left", "fromEdge": 4}}`)
	onWayBack := anchor(t, `{"kind": "scene", "shape": "point", "point": [14, 0, 0], "target": {"kind": "ground"}, "path": {"along": 110, "side": "left", "fromEdge": 4}}`)

	for _, c := range []struct {
		name     string
		a        scene.Anchor
		old, new *scene.DrawList
		want     string
		at       []float64 // the moved anchor's point
	}{
		{"the same file", ground, same, same, "current", nil},
		{"the same file, far from the path", far, same, same, "current", nil},
		{"the same file, on a prop", onBarn, same, same, "current", nil},
		{"the same file, outside a bend", outsideBend, bent, bent, "current", nil},
		{"the prop moved 0.3 m", onBarn, same, barnAt(10.3), "current", nil},
		{"the prop moved 2 m", onBarn, same, barnAt(12), "moved", []float64{12.5, 2, 4.2}},
		{"the prop gone", onBarn, same, noBarn, "outdated", nil},
		{"the same file, on water", onPond, same, same, "current", nil},
		{"the path 1 m sideways, on water far from it", onPond, same, shifted, "current", nil},
		{"the path 1 m sideways, on water by it", nearPond, same, shifted, "moved", []float64{7, 0, 0}},
		{"an adjusted prop moved 2 m", turnBarn, same, barnAt(12), "moved", []float64{12, 0, 4}},
		{"the path 1 m sideways on flat ground", ground, same, shifted, "moved", []float64{7, 0, 0}},
		{"the path 1 m sideways, far from it", far, same, shifted, "current", nil},
		{"the same file on a slope", onSlope, sloped, sloped, "current", nil},
		{"the path 1 m sideways on a 20% slope", onSlope, sloped, slopedShifted, "moved", []float64{7, 1.4, 0}},
		{"the path 1 m sideways on a slope, the ground raised by the spot", onSlope, sloped, slopedShiftedBump, "outdated", nil},
		{"the terrain raised 0.3 m within 3 m", ground, same, raised, "outdated", nil},
		{"all the ground raised 0.3 m", ground, same, raisedAll, "outdated", nil},
		{"the path 0.1 m over, a spot in its middle", midPath, same, nudged, "current", nil},
		{"the path 0.1 m over and all the ground 0.3 m higher, a spot in its middle", midPath, same, nudgedRaised, "outdated", nil},
		{"a prop came within 3 m", ground, same, rockNear, "outdated", nil},
		{"no new file", ground, same, nil, "outdated", nil},
		{"a spot past the new path's end", beyondShort, same, shortPath, "outdated", nil},
		{"a span over an unchanged path", span, same, same, "current", nil},
		{"a span over a moved path", span, same, shifted, "moved", nil},
		{"a span past the new path's end", span, same, shortPath, "outdated", nil},
		{"an area, unchanged", area, same, same, "current", nil},
		{"an area with a prop added", area, same, rockInArea, "outdated", nil},
		{"an area with its ground raised", area, same, raisedInArea, "outdated", nil},
		{"no old file: on an unchanged path", byAlong, nil, same, "current", nil},
		{"no old file: on the shifted path", byAlong, nil, shifted, "moved", []float64{7, 0, 0}},
		{"no old file: on raised terrain", byAlong, nil, raised, "outdated", nil},
		{"no old file: a distance past the new path's end", beyondShort, nil, shortPath, "outdated", nil},
		{"no old file: on the way up of a path that turns back", byAlong, nil, turnsBack(0), "current", nil},
		{"no old file: on the way back of a path that turns back", onWayBack, nil, turnsBack(0), "current", nil},
		{"no old file: on the way back of a path that turns back, moved 1 m", onWayBack, nil, turnsBack(1), "moved", []float64{15, 0, 0}},
		// without where the prop was, a pin on it stays where it is
		{"no old file: a pin on a prop still there", onBarn, nil, same, "current", nil},
		{"no old file: a pin on a prop moved 2 m", onBarn, nil, barnAt(12), "current", nil},
		{"no old file: a pin on a prop moved away", onBarn, nil, barnAt(20), "outdated", nil},
		{"no old file: a pin on a prop gone", onBarn, nil, noBarn, "outdated", nil},
		{"no old file: the prop's id on a prop of another kind", onBarn, nil, barnIsShed, "outdated", nil},
		{"no old file: an adjusted prop still there", turnBarn, nil, same, "current", nil},
		{"an old file without the prop: a pin on it, still there", onBarn, noBarn, same, "current", nil},
		{"no old file: a span on the path", span, nil, same, "moved", nil},
		{"no old file: an area", area, nil, same, "outdated", nil},
	} {
		got := scene.Reanchor(c.a, c.old, c.new)
		if got.State != c.want {
			t.Errorf("%s: %s, want %s", c.name, got.State, c.want)
			continue
		}
		if (got.Anchor != nil) != (c.want == "moved") {
			t.Errorf("%s: anchor %+v with %s", c.name, got.Anchor, got.State)
			continue
		}
		if c.at == nil {
			continue
		}
		moved := got.Anchor
		if p := moved.Point; len(p) != 3 || !near(p[0], c.at[0], 1e-9) || !near(p[1], c.at[1], 1e-9) || !near(p[2], c.at[2], 1e-9) {
			t.Errorf("%s: moved to %v, want %v", c.name, p, c.at)
			continue
		}
		// the moved anchor's path place is the new file's, and it is valid
		place, _ := c.new.PathPlace(moved.Point[0], moved.Point[1], moved.Point[2])
		if r := moved.Path; r == nil || !near(r.Along, place.Along, 1e-9) || r.Side != place.Side || !near(r.FromEdge, place.FromEdge, 1e-9) {
			t.Errorf("%s: moved path place %+v, want %+v", c.name, moved.Path, place)
		}
		raw, err := json.Marshal(moved)
		if err == nil {
			_, err = scene.ParseAnchor(raw)
		}
		if err != nil {
			t.Errorf("%s: the moved anchor %s: %v", c.name, raw, err)
		}
	}
	// a moved span is the same span on the new path
	if got := scene.Reanchor(span, same, shifted); got.Anchor == nil || !reflect.DeepEqual(got.Anchor.Span, span.Span) {
		t.Errorf("a moved span: %+v", got.Anchor)
	}
}
