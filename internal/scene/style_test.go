package scene

import (
	"strings"
	"testing"
)

// A style's cameras and layers are read with their ids, labels and what
// they show, in their order.
func TestParseStyleCamerasAndLayers(t *testing.T) {
	style, err := ParseStyle([]byte(`{
		"shapes": {"crate": {"box": [1, 1, 1], "colour": "#806040"}},
		"nodes": {"rock-polished": "rock"}, "turns": {"log": 90}, "tilts": ["fence"],
		"cameras": [
			{"id": "overview", "label": "Overview", "look": [{"kinds": ["house"]}, {"path": "middle"}], "from": {"look": true, "offset": [60, 45, -60]}},
			{"id": "gate", "label": "Gate", "look": {"path": "start", "by": 20, "up": 1.2}, "from": {"path": "start", "along": -8, "ground": 1.6}},
			{"id": "side", "label": "Side", "look": {"path": "marks.poi"}, "from": {"path": "marks.poi", "left": 25, "up": 12}},
			{"id": "lookout", "label": "Lookout", "look": {"point": [0, 0, 0]}, "from": {"field": "marks.lookout", "up": 1.7}},
			{"id": "posts", "label": "Posts", "frame": {"kinds": ["post"]}, "direction": [0, 1, 0], "fov": 40},
			{"id": "top", "label": "Top", "projection": "orthographic", "shows": 40, "frame": "all"},
			{"id": "one", "label": "One", "frame": {"items": ["p1"]}}
		],
		"layers": [
			{"id": "paths", "label": "Paths", "field": "layers.paths", "shape": "band", "width": "width"},
			{"id": "streams", "label": "Streams", "field": "layers.streams", "shape": "band", "halfWidths": "halfWidths", "half": 0.5},
			{"id": "plots", "label": "Plots", "field": "layers.plots", "shape": "rectangle", "text": "use"},
			{"id": "pins", "label": "Pins", "overlays": "pin", "on": true},
			{"id": "posts", "label": "Posts", "kinds": ["post"], "radius": 2},
			{"id": "marked", "label": "Marked", "tags": ["marked"]},
			{"id": "everything", "label": "Everything", "all": true}
		]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	var cameras, layers []string
	for _, c := range style.Cameras {
		cameras = append(cameras, c.ID+"="+c.Label)
	}
	for _, l := range style.Layers {
		layers = append(layers, l.ID+"="+l.Label)
	}
	if got := strings.Join(cameras, " "); got != "overview=Overview gate=Gate side=Side lookout=Lookout posts=Posts top=Top one=One" {
		t.Errorf("cameras: %s", got)
	}
	if got := strings.Join(layers, " "); got != "paths=Paths streams=Streams plots=Plots pins=Pins posts=Posts marked=Marked everything=Everything" {
		t.Errorf("layers: %s", got)
	}
	if !style.Layers[3].On || style.Layers[0].On {
		t.Errorf("on: %+v", style.Layers)
	}
	if empty, err := ParseStyle([]byte(`{}`)); err != nil || len(empty.Cameras)+len(empty.Layers) != 0 {
		t.Errorf("{}: %+v, %v", empty, err)
	}
}

// A style that breaks a rule is refused with the reason, naming the camera
// or layer.
func TestParseStyleRefuses(t *testing.T) {
	camera := func(fields string) string { return `{"cameras": [{"id": "c", "label": "C", ` + fields + `}]}` }
	layer := func(fields string) string { return `{"layers": [{"id": "l", "label": "L", ` + fields + `}]}` }
	const lf = `"look": {"point": [0, 0, 0]}, "from": {"point": [0, 1, 0]}`
	for _, c := range []struct{ name, style, want string }{
		{"another key", `{"shapes": {}, "lights": 2}`, `unknown field "lights"`},
		{"homes, which cameras replaced", `{"homes": ["house"]}`, `unknown field "homes"`},
		{"a shape of neither", `{"shapes": {"crate": {"colour": "#fff"}}}`, "shape crate: give box or cylinder"},
		{"a box of 2 sizes", `{"shapes": {"crate": {"box": [1, 1]}}}`, "shape crate: give 3 numbers"},
		{"another axis", `{"shapes": {"crate": {"cylinder": [1, 1, 1], "axis": "w"}}}`, "shape crate: axis is x, y or z"},
		{"a camera with no id", `{"cameras": [{"label": "C", "frame": "all"}]}`, `camera 1: give its "id"`},
		{"a camera id with a space", `{"cameras": [{"id": "a b", "label": "C", "frame": "all"}]}`, `camera "a b": an id is letters, digits, "-", "_" and "."`},
		{"a camera id of a bookmark", `{"cameras": [{"id": "3", "label": "C", "frame": "all"}]}`, `camera "3": 1 to 9 are the bookmarks`},
		{"a camera with no label", `{"cameras": [{"id": "c", "frame": "all"}]}`, `camera "c": give its "label"`},
		{"two cameras of one id", `{"cameras": [{"id": "c", "label": "C", "frame": "all"}, {"id": "c", "label": "D", "frame": "all"}]}`, `camera "c": twice`},
		{"a camera placed nowhere", camera(`"fov": 50`), `camera "c": give "frame", or "look" and "from"`},
		{"a camera framed and placed", camera(`"frame": "all", ` + lf), `camera "c": give "frame", or "look" and "from"`},
		{"another projection", camera(lf + `, "projection": "fish"`), `camera "c": projection is perspective or orthographic`},
		{"a field of view of 180", camera(lf + `, "fov": 180`), `camera "c": fov is above 0 and below 180`},
		{"shows below 0", camera(lf + `, "shows": -1`), `camera "c": shows is above 0`},
		{"another frame", camera(`"frame": "some"`), `camera "c": frame is "all", {"kinds": [...]} or {"items": [...]}`},
		{"a frame of both", camera(`"frame": {"kinds": ["a"], "items": ["b"]}`), `camera "c": frame is "all", {"kinds": [...]} or {"items": [...]}`},
		{"a direction of 2", camera(`"frame": "all", "direction": [1, 1]`), `camera "c": direction: give 3 numbers`},
		{"a place of two kinds", camera(`"look": {"point": [0, 0, 0], "path": 5}, "from": {"look": true}`), `camera "c": look: give one of point, path, kinds, items, field and look`},
		{"a place of none", camera(`"look": {"up": 2}, "from": {"look": true}`), `camera "c": look: give one of point, path, kinds, items, field and look`},
		{"a look at the look", camera(`"look": {"look": true}, "from": {"point": [0, 0, 0]}`), `camera "c": look: "look" is for "from" only`},
		{"a place's unknown key", camera(`"look": {"point": [0, 0, 0], "tilt": 2}, "from": {"look": true}`), `camera "c": look: json: unknown field "tilt"`},
		{"a path of neither", camera(`"look": {"path": true}, "from": {"look": true}`), `camera "c": look: path is metres, "start", "middle", "end" or a field`},
		{"ground and up", camera(`"look": {"point": [0, 0, 0]}, "from": {"look": true, "ground": 1, "up": 2}`), `camera "c": from: give "ground" or "up", not both`},
		{"an empty list of places", camera(`"look": [], "from": {"look": true}`), `camera "c": look: give a place or a list of them`},
		{"a point of 2", camera(`"look": [{"point": [0, 0]}], "from": {"look": true}`), `camera "c": look: point: give 3 numbers`},
		{"a layer with no label", `{"layers": [{"id": "l", "all": true}]}`, `layer "l": give its "label"`},
		{"two layers of one id", `{"layers": [{"id": "l", "label": "L", "all": true}, {"id": "l", "label": "M", "all": true}]}`, `layer "l": twice`},
		{"a layer of nothing", layer(`"on": true`), `layer "l": give one of overlays, field, kinds, tags and all`},
		{"a layer of two", layer(`"overlays": "pin", "kinds": ["post"]`), `layer "l": give one of overlays, field, kinds, tags and all`},
		{"another shape", layer(`"field": "layers.x", "shape": "blob"`), `layer "l": shape is line, band, rectangle, stretch or ring`},
		{"a shape for overlays", layer(`"overlays": "pin", "shape": "band"`), `layer "l": shape is for a field's items`},
		{"a layer's unknown key", layer(`"all": true, "colour": "#fff"`), `unknown field "colour"`},
	} {
		_, err := ParseStyle([]byte(c.style))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}
