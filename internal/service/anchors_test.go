package service_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/modelanchor"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// Model anchors in the shapes the viewer, Screenshot and Adjust write.
const (
	testCamera = `"camera": {"position": [1, 1.6, 1], "target": [0, 1.6, 0], "fov": 28, "projection": "perspective"}`
	testView   = `"view": {"role": "model", "lod": "game", "override": "normals", "cut": "x:0.120:caps", "profile": {"id": "game", "build": "abc", "settings": {"mood": "day"}}, "backend": "webgpu", "size": [1280, 720]}`
)

// hit is a pin as a hit on the parts figure's head gives it, every field
// but meshHash, with changes (as changed).
func hit(changes map[string]any) string {
	out, err := json.Marshal(changed(map[string]any{"point": []float64{0.25, 0.8, 0.02}, "normal": []float64{0, 0, 1}, "node": "figure/head",
		"mesh": "head", "triangle": 4, "barycentric": []float64{0.2, 0.3, 0.5}, "file": "original"}, changes))
	if err != nil {
		panic(err)
	}
	return string(out)
}

// pinOn is a pin note's anchor on a node of the parts figure, with the
// fields a hit gives, the camera and view.
func pinOn(node string) string {
	return `{"kind": "model", "pin": ` + hit(map[string]any{"node": node, "mesh": node[strings.LastIndex(node, "/")+1:]}) + `, ` + testCamera + `, ` + testView + `}`
}

// pinWith is a pin note's anchor whose pin is the head's hit with changes
// (as hit), and the camera.
func pinWith(changes map[string]any) string {
	return `{"kind": "model", "pin": ` + hit(changes) + `, ` + testCamera + `}`
}

// A model anchor is checked field by field: unknown fields, numbers in the
// wrong count, a pin without a camera or without one of a hit's fields and
// values Spiffa does not know are refused; a pin with its point and node
// alone, as their source recorded them, and the free objects of imported
// threads are taken only on those. NewThread checks a model asset's anchors
// so.
func TestModelAnchorValidated(t *testing.T) {
	screenshot := `"screenshot": {"image": [1400, 900], "panels": [{"label": "A · v1", "asset": "hero", "version": 1, "role": "model", "profile": "three"}]}`
	for _, c := range []struct {
		name, anchor string
		imported     bool
		refused      string // in the error; "" when the anchor passes
	}{
		{"none", ``, false, ""},
		{"null", `null`, false, ""},
		{"a pin", pinOn("figure/head"), false, ""},
		{"a camera alone", `{"kind": "model", ` + testCamera + `}`, false, ""},
		{"an orthographic camera", `{"kind": "model", "camera": {"position": [0, 0, 5], "target": [0, 0, 0], "projection": "orthographic", "height": 2}}`, false, ""},
		{"a pin on a mesh without a name", pinWith(map[string]any{"mesh": ""}), false, ""},
		{"a pin in a compare panel", `{"kind": "model", "pin": ` + hit(map[string]any{"node": "box", "mesh": "box"}) + `, ` + testCamera + `, "page": {"asset": "hero", "version": 2}}`, false, ""},
		{"a Screenshot", `{"kind": "model", ` + testCamera + `, "view": {"role": "model", "size": [1400, 900]}, ` + screenshot + `}`, false, ""},
		{"an imported Screenshot without panels", `{"kind": "model", ` + testCamera + `, "view": {"role": "model", "profile": {"id": "three"}}, "screenshot": {"image": [1400, 900], "panels": []}}`, true, ""},
		{"an Adjust", `{"kind": "model", "adjust": ` + adjustWith(nil) + `}`, false, ""},
		{"an imported pin with its point and node", `{"kind": "model", "pin": {"point": [0, 1, 0], "node": "figure/head"}, ` + testCamera + `}`, true, ""},
		{"an imported thread's old fields", `{"kind": "model", ` + testCamera + `, "view": {"role": "model", "legacy": {"tab": "review"}}, "import": {"source": "notes"}}`, true, ""},
		{"an imported thread's old fields given as null", `{"kind": "model", ` + testCamera + `, "view": {"role": "model", "legacy": null}, "import": null}`, false, ""},
		{"every part given as null", `{"kind": "model", "pin": null, "camera": null, "view": null, "page": null, "screenshot": null, "adjust": null, "import": null}`, false, ""},
		{"a free value's names in any letters", `{"kind": "model", ` + testCamera + `, "view": {"role": "model", "profile": {"id": "game", "settings": {"Mood": "day", "mood": "night"}}}}`, false, ""},

		{"an unknown field", `{"kind": "model", "colour": "red"}`, false, `unknown field "colour"`},
		{"an unknown field of the pin", pinWith(map[string]any{"uv": []float64{0, 1}}), false, `unknown field "uv"`},
		// Go's decoder takes a field's name in any letters and merges a name given twice; the page, pinWithHash and
		// every other reader of the stored anchor read the exact name, and the last
		{"a pin's field in other letters", pinWith(map[string]any{"MESHHASH": "bogus"}), false, "model anchor: pin.MESHHASH: write it meshHash"},
		{"the pin again in other letters", `{"kind": "model", "pin": {"point": [0, 1, 0]}, "PIN": ` + hit(nil) + `, ` + testCamera + `}`, false, "model anchor: PIN: write it pin"},
		{"the pin given twice", `{"kind": "model", "pin": ` + hit(map[string]any{"meshHash": "bogus"}) + `, "pin": ` + hit(nil) + `, ` + testCamera + `}`, false, "model anchor: pin: give it once"},
		{"a 2-number normal", pinWith(map[string]any{"normal": []float64{0, 1}}), false, "pin.normal: give 3 numbers"},
		{"a pin without a camera", `{"kind": "model", "pin": ` + hit(nil) + `}`, false, "a pin needs a camera"},
		{"a pin without a point", pinWith(map[string]any{"point": nil}), false, "pin.point: give 3 numbers"},
		{"a pin with a point only", `{"kind": "model", "pin": {"point": [0, 1, 0]}, ` + testCamera + `}`, false, "pin.node: give the node's path"},
		{"a pin without a node", pinWith(map[string]any{"node": nil}), false, "pin.node: give the node's path"},
		{"a pin on no node", pinWith(map[string]any{"node": ""}), false, "pin.node: give the node's path"},
		{"a pin without a mesh", pinWith(map[string]any{"mesh": nil}), false, "pin.mesh: give the mesh's name"},
		{"a pin without a normal", pinWith(map[string]any{"normal": nil}), false, "pin.normal: give 3 numbers"},
		{"a pin without a triangle", pinWith(map[string]any{"triangle": nil}), false, "pin.triangle: give the triangle's index, from 0"},
		{"a pin without barycentric coordinates", pinWith(map[string]any{"barycentric": nil}), false, "pin.barycentric: give 3 numbers"},
		{"a pin without its file", pinWith(map[string]any{"file": nil}), false, "pin.file: give original or view"},
		{"a hit on another file", pinWith(map[string]any{"file": "copy"}), false, "pin.file: give original or view"},
		{"a triangle that is no number", pinWith(map[string]any{"triangle": "4"}), false, "pin.triangle"},
		// the source recorded each pin's node (its object), so an imported pin has one too
		{"an imported pin with a point only", `{"kind": "model", "pin": {"point": [0, 1, 0]}, ` + testCamera + `}`, true, "pin.node: give the node's path"},
		{"an imported pin's 2-number normal", `{"kind": "model", "pin": {"point": [0, 1, 0], "node": "figure/head", "normal": [0, 1]}, ` + testCamera + `}`, true,
			"pin.normal: give 3 numbers"},
		{"a camera of another projection", `{"kind": "model", "camera": {"position": [0, 0, 5], "target": [0, 0, 0], "projection": "fisheye"}}`, false, "camera.projection: give perspective or orthographic"},
		{"a camera without a target", `{"kind": "model", "camera": {"position": [0, 0, 5], "projection": "perspective"}}`, false, "camera.target: give 3 numbers"},
		{"an orthographic camera without its height", `{"kind": "model", "camera": {"position": [0, 0, 5], "target": [0, 0, 0], "projection": "orthographic"}}`, false,
			"camera.height: give an orthographic camera's height"},
		{"a view of a role Spiffa does not know", `{"kind": "model", ` + testCamera + `, "view": {"role": "Front"}}`, false, `view.role "Front"`},
		{"a canvas of no size", `{"kind": "model", ` + testCamera + `, "view": {"role": "model", "size": [0, 720]}}`, false, "view.size: give the width and height"},
		{"a page without its version", `{"kind": "model", "pin": ` + hit(nil) + `, ` + testCamera + `, "page": {"asset": "hero"}}`, false, "page: give the page's asset and version"},
		{"a Screenshot without its size", `{"kind": "model", ` + testCamera + `, "screenshot": {"panels": []}}`, false, "screenshot.image: give the width and height"},
		{"an adjust that is no object", `{"kind": "model", "adjust": 5}`, false, "adjust is the wrong type of value"},
		// an Adjust's names too, as the page and agents read them: each in its own letters, and once
		{"an Adjust's switch in other letters", `{"kind": "model", "adjust": {"MIRROR": true, "parts": {"shoe_R": ` + jsonOf(adjustPart(nil)) + `}}}`, false,
			"model anchor: adjust.MIRROR: write it mirror"},
		{"an Adjust part's field in other letters", `{"kind": "model", "adjust": ` + adjustWith(map[string]any{"parts": map[string]any{"shoe_R": adjustPart(map[string]any{
			"t_gltf": nil, "T_GLTF": []float64{0, 0, -0.01}})}}) + `}`, false, "model anchor: adjust.parts.shoe_R.T_GLTF: write it t_gltf"},
		{"an Adjust part given twice", `{"kind": "model", "adjust": {"mirror": true, "parts": {"shoe_R": ` + jsonOf(adjustPart(nil)) + `, "shoe_R": ` +
			jsonOf(adjustPart(map[string]any{"scale": 2})) + `}}}`, false, "model anchor: adjust.parts.shoe_R: give it once"},
		{"an Adjust part's field given twice", `{"kind": "model", "adjust": {"mirror": true, "parts": {"shoe_R": {"scale": 2, ` +
			strings.TrimPrefix(jsonOf(adjustPart(nil)), "{") + `}}}`, false, "model anchor: adjust.parts.shoe_R.scale: give it once"},
		{"import on a thread that is not imported", `{"kind": "model", ` + testCamera + `, "import": {"source": "notes"}}`, false, "import is for imported threads only"},
		{"view.legacy on a thread that is not imported", `{"kind": "model", ` + testCamera + `, "view": {"role": "model", "legacy": {"tab": "review"}}}`, false, "view.legacy is for imported threads only"},
		{"an import that is no object", `{"kind": "model", "import": "notes"}`, true, "import: give an object"},
	} {
		err := modelanchor.Check(json.RawMessage(c.anchor), c.imported)
		switch {
		case c.refused == "" && err != nil:
			t.Errorf("%s: %v, want it taken", c.name, err)
		case c.refused != "" && (!errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), c.refused)):
			t.Errorf("%s: %v, want a refusal saying %q", c.name, err, c.refused)
		}
	}

	// A Screenshot's marks, its first comment's data, in the picture's pixels: each pin numbered, at a point of the
	// picture, on a panel of the anchor's by its index from 0, and on the model a hit as a pin note's (a meshHash
	// sent is taken here and dropped by NewThread), or null; each shape one the Screenshot draws.
	shot := `{"kind": "model", ` + testCamera + `, "view": {"role": "model", "size": [700, 450]}, "screenshot": {"image": [1400, 900], "panels": [` +
		`{"label": "A · v2", "asset": "hero", "version": 2, "role": "model", "profile": "three"}, {"label": "B · v1", "asset": "hero", "version": 1, "role": "model", "profile": "three"}]}}`
	dataPin := func(changes map[string]any) string {
		out, err := json.Marshal(changed(map[string]any{"n": 1, "screen": []float64{400, 300}, "text": "the ear", "panel": 1, "pin": json.RawMessage(hit(nil))}, changes))
		if err != nil {
			panic(err)
		}
		return string(out)
	}
	pins := func(changes map[string]any) string { return `{"pins": [` + dataPin(changes) + `], "shapes": []}` }
	// a Screenshot of a lineup of two, whose pins may name the member they are on
	lined := `{"kind": "model", ` + testCamera + `, "view": {"role": "model", "size": [700, 450]}, "screenshot": {"image": [1400, 900], "panels": [` +
		`{"label": "A · v1", "asset": "row", "version": 1, "role": "model", "line": [{"asset": "hero", "version": 1}, {"asset": "hero", "version": 2, "role": "model"}]}]}}`
	shapes := func(list string) string { return `{"pins": [], "shapes": [` + list + `]}` }
	every := `{"type": "arrow", "points": [[10, 10], [200, 120]]}, {"type": "rect", "points": [[300, 40], [420, 90]]}, ` +
		`{"type": "ellipse", "points": [[500, 500], [560, 540]]}, {"type": "text", "points": [[900, 80]], "text": "too dark"}, ` +
		`{"type": "freehand", "points": [[20, 800], [25, 806], [40, 811]]}`
	for _, c := range []struct {
		name, anchor, data string
		refused            string // in the error; "" when the data passes
	}{
		{"none", shot, ``, ""},
		{"null", shot, `null`, ""},
		{"a pin on the model, one off it and every shape", shot, `{"pins": [` + dataPin(nil) + `, ` + dataPin(map[string]any{"n": 2, "panel": 0, "pin": nil}) + `], "shapes": [` + every + `]}`, ""},
		{"a pin on the model in the light copy", shot, pins(map[string]any{"pin": json.RawMessage(hit(map[string]any{"file": "view"}))}), ""},
		{"a pin sent with a meshHash, which Spiffa drops", shot, pins(map[string]any{"pin": json.RawMessage(hit(map[string]any{"meshHash": "bogus"}))}), ""},
		{"a pin without its text", shot, pins(map[string]any{"text": nil}), ""},
		{"a pin at the picture's corner", shot, pins(map[string]any{"screen": []float64{1400, 900}}), ""},
		{"marks alone", shot, shapes(`{"type": "freehand", "points": [[1, 2], [3, 4]]}`), ""},
		{"a pin on a lineup's member", lined, pins(map[string]any{"panel": 0, "member": 1}), ""},
		{"a pin on a member its panel's line lacks", lined, pins(map[string]any{"panel": 0, "member": 2}),
			"screenshot data: pins[0].member: give the index of the member its pin is on in its panel's line, from 0"},
		{"a pin on a member of a panel with no line", shot, pins(map[string]any{"member": 0}),
			"screenshot data: pins[0].member: give the index of the member its pin is on in its panel's line, from 0"},
		{"a pin on a member off the model", lined, pins(map[string]any{"panel": 0, "member": 0, "pin": nil}),
			"screenshot data: pins[0].member: give the index of the member its pin is on in its panel's line, from 0"},
		{"the data of a note that is no Screenshot", pinOn("figure/head"), `{"shapes": [{"type": "star"}]}`, ""},

		{"data that is no object", shot, `[1, 2]`, "screenshot data: give an object, {pins, shapes}"},
		{"an unknown field", shot, `{"pins": [], "strokes": []}`, `screenshot data: unknown field "strokes"`},
		{"pins that are no list", shot, `{"pins": {"n": 1}}`, "screenshot data: pins is the wrong type of value"},
		{"an unknown field of a pin", shot, pins(map[string]any{"x": 400}), `screenshot data: unknown field "x"`},
		{"a pin without its number", shot, pins(map[string]any{"n": nil}), "screenshot data: pins[0].n: number the pins from 1"},
		{"a pin numbered 0", shot, pins(map[string]any{"n": 0}), "screenshot data: pins[0].n: number the pins from 1"},
		{"a pin at 1 number", shot, pins(map[string]any{"screen": []float64{400}}), "screenshot data: pins[0].screen: give a point of the picture, [x, y] in its pixels"},
		{"a pin off the picture", shot, pins(map[string]any{"screen": []float64{1401, 300}}), "screenshot data: pins[0].screen: give a point of the picture, [x, y] in its pixels"},
		{"a pin on no panel", shot, pins(map[string]any{"panel": nil}), "screenshot data: pins[0].panel: give the index of its panel in screenshot.panels, from 0"},
		{"a pin on a panel the Screenshot lacks", shot, pins(map[string]any{"panel": 2}), "screenshot data: pins[0].panel: give the index of its panel in screenshot.panels, from 0"},
		{"a pin on a panel by its label", shot, pins(map[string]any{"panel": "B"}), "screenshot data: pins.0.panel is the wrong type of value"},
		{"a pin whose hit is no object", shot, pins(map[string]any{"pin": 5}), "screenshot data: pins.0.pin is the wrong type of value"},
		{"a pin with a point alone", shot, pins(map[string]any{"pin": json.RawMessage(`{"point": [0, 1, 0]}`)}), "screenshot data: pins[0].pin.node: give the node's path"},
		{"a pin with a client meshHash and a point alone", shot, pins(map[string]any{"pin": json.RawMessage(`{"point": [0, 1, 0], "node": "figure/head", "meshHash": "bogus"}`)}),
			"screenshot data: pins[0].pin.mesh: give the mesh's name"},
		{"a pin's 2-number normal", shot, pins(map[string]any{"pin": json.RawMessage(hit(map[string]any{"normal": []float64{0, 1}}))}), "screenshot data: pins[0].pin.normal: give 3 numbers"},
		{"a pin without its triangle", shot, pins(map[string]any{"pin": json.RawMessage(hit(map[string]any{"triangle": nil}))}),
			"screenshot data: pins[0].pin.triangle: give the triangle's index, from 0"},
		{"a pin without barycentric coordinates", shot, pins(map[string]any{"pin": json.RawMessage(hit(map[string]any{"barycentric": nil}))}),
			"screenshot data: pins[0].pin.barycentric: give 3 numbers"},
		{"a hit on another file", shot, pins(map[string]any{"pin": json.RawMessage(hit(map[string]any{"file": "copy"}))}), "screenshot data: pins[0].pin.file: give original or view"},
		{"an unknown field of a hit", shot, pins(map[string]any{"pin": json.RawMessage(hit(map[string]any{"uv": []float64{0, 1}}))}), `screenshot data: unknown field "uv"`},
		// Go's decoder takes a field's name in any letters and merges a name given twice; the page, withDataHashes and
		// placement read the exact name, and the last, so a client meshHash or an unchecked list would be stored
		{"a hit's field in other letters", shot, pins(map[string]any{"pin": json.RawMessage(hit(map[string]any{"MESHHASH": "bogus"}))}),
			"screenshot data: pins[0].pin.MESHHASH: write it meshHash"},
		{"the pins again in other letters", shot, `{"pins": [{"n": 0, "panel": 99, "pin": {"point": [1]}}], "PINS": []}`, "screenshot data: PINS: write it pins"},
		{"a shape's points in other letters", shot, shapes(`{"type": "arrow", "Points": [[1, 2], [3, 4]]}`), "screenshot data: shapes[0].Points: write it points"},
		{"the pins given twice", shot, `{"pins": [` + dataPin(nil) + `], "pins": [` + dataPin(map[string]any{"pin": nil}) + `]}`, "screenshot data: pins: give it once"},
		{"a pin's hit given twice", shot, `{"pins": [{"n": 1, "screen": [400, 300], "panel": 0, "pin": ` + hit(map[string]any{"meshHash": "bogus"}) + `, "pin": ` + hit(nil) + `}]}`,
			"screenshot data: pins[0].pin: give it once"},
		{"a shape of another type", shot, shapes(`{"type": "star", "points": [[1, 2], [3, 4]]}`), "screenshot data: shapes[0].type: give arrow, rect, ellipse, text or freehand"},
		{"an unknown field of a shape", shot, shapes(`{"type": "arrow", "points": [[1, 2], [3, 4]], "colour": "red"}`), `screenshot data: unknown field "colour"`},
		{"an arrow of 1 point", shot, shapes(`{"type": "arrow", "points": [[1, 2]]}`), "screenshot data: shapes[0].points: give an arrow 2 points"},
		{"a rectangle of 3 points", shot, shapes(`{"type": "rect", "points": [[1, 2], [3, 4], [5, 6]]}`), "screenshot data: shapes[0].points: give a rect 2 points"},
		{"an ellipse without points", shot, shapes(`{"type": "ellipse"}`), "screenshot data: shapes[0].points: give an ellipse 2 points"},
		{"a text of 2 points", shot, shapes(`{"type": "text", "points": [[1, 2], [3, 4]], "text": "here"}`), "screenshot data: shapes[0].points: give a text 1 point"},
		{"a text without its words", shot, shapes(`{"type": "text", "points": [[1, 2]], "text": " "}`), "screenshot data: shapes[0].text: give the text"},
		{"a freehand stroke of 1 point", shot, shapes(`{"type": "freehand", "points": [[1, 2]]}`), "screenshot data: shapes[0].points: give a freehand stroke 2 points or more"},
		{"a point of 3 numbers", shot, shapes(`{"type": "freehand", "points": [[1, 2], [3, 4, 5]]}`), "screenshot data: shapes[0].points[1]: give [x, y]"},
	} {
		err := modelanchor.CheckScreenshotData(json.RawMessage(c.anchor), json.RawMessage(c.data), false)
		switch {
		case c.refused == "" && err != nil:
			t.Errorf("Screenshot data, %s: %v, want it taken", c.name, err)
		case c.refused != "" && (!errors.Is(err, store.ErrInvalid) || err.Error() != c.refused):
			t.Errorf("Screenshot data, %s: %v, want the refusal %q", c.name, err, c.refused)
		}
	}
	// An imported Screenshot's data is checked as a new one's, but its pins on the model were
	// recorded with their point and node alone, without file, normal, mesh, triangle or barycentric coordinates,
	// which are checked where a pin has them, as an imported anchor's pin; and beside its marks it holds what the old
	// page recorded (legacy), when the page wrote it (at) and the version an unread note was written on
	// (writtenOn), which a new note's data never does. Its names must still be exact and given once.
	pinned := func(pin string) string { return pins(map[string]any{"pin": json.RawMessage(pin)}) }
	for _, c := range []struct {
		name, data string
		imported   bool
		refused    string // in the error; "" when the data passes
	}{
		{"an imported pin with its point and node", pinned(`{"point": [0, 1, 0], "node": "figure/head"}`), true, ""},
		{"an imported pin with every field of a hit", pins(nil), true, ""},
		{"an imported pin off the model and every shape", `{"pins": [` + dataPin(map[string]any{"pin": nil}) + `], "shapes": [` + every + `]}`, true, ""},
		{"a new pin with its point and node", pinned(`{"point": [0, 1, 0], "node": "figure/head"}`), false, "screenshot data: pins[0].pin.mesh: give the mesh's name"},
		{"a new pin without its normal", pinned(`{"point": [0, 1, 0], "node": "figure/head", "mesh": "head", "triangle": 4, "barycentric": [0.2, 0.3, 0.5], "file": "original"}`), false,
			"screenshot data: pins[0].pin.normal: give 3 numbers"},
		{"a new pin without its triangle", pinned(`{"point": [0, 1, 0], "normal": [0, 0, 1], "node": "figure/head", "mesh": "head", "barycentric": [0.2, 0.3, 0.5], "file": "original"}`), false,
			"screenshot data: pins[0].pin.triangle: give the triangle's index, from 0"},
		{"an imported pin with its point alone", pinned(`{"point": [0, 1, 0]}`), true, "screenshot data: pins[0].pin.node: give the node's path"},
		{"an imported pin without its point", pinned(`{"node": "figure/head"}`), true, "screenshot data: pins[0].pin.point: give 3 numbers"},
		{"an imported pin's 2-number normal", pinned(`{"point": [0, 1, 0], "node": "figure/head", "normal": [0, 1]}`), true, "screenshot data: pins[0].pin.normal: give 3 numbers"},
		{"an imported pin's triangle below 0", pinned(`{"point": [0, 1, 0], "node": "figure/head", "triangle": -1}`), true,
			"screenshot data: pins[0].pin.triangle: give the triangle's index, from 0"},
		{"an imported pin's 2 barycentric coordinates", pinned(`{"point": [0, 1, 0], "node": "figure/head", "barycentric": [0.5, 0.5]}`), true,
			"screenshot data: pins[0].pin.barycentric: give 3 numbers"},
		{"an imported hit on another file", pinned(`{"point": [0, 1, 0], "node": "figure/head", "file": "copy"}`), true, "screenshot data: pins[0].pin.file: give original or view"},
		{"an imported pin numbered 0", pins(map[string]any{"n": 0}), true, "screenshot data: pins[0].n: number the pins from 1"},
		{"an imported pin on no panel", pins(map[string]any{"panel": nil}), true, "screenshot data: pins[0].panel: give the index of its panel in screenshot.panels, from 0"},
		{"an unknown field of an imported hit", pinned(`{"point": [0, 1, 0], "uv": [0, 1]}`), true, `screenshot data: unknown field "uv"`},
		{"an imported hit's field in other letters", pinned(`{"point": [0, 1, 0], "NODE": "figure/head"}`), true, "screenshot data: pins[0].pin.NODE: write it node"},
		{"an imported hit's name given twice", pinned(`{"point": [0, 1, 0], "node": "figure/hand_L", "node": "figure/head"}`), true, "screenshot data: pins[0].pin.node: give it once"},
		{"imported pins given twice", `{"pins": [], "pins": [` + dataPin(nil) + `]}`, true, "screenshot data: pins: give it once"},
		{"imported pins in other letters", `{"PINS": []}`, true, "screenshot data: PINS: write it pins"},
		{"an imported note's old fields", `{"pins": [` + dataPin(nil) + `], "shapes": [], "legacy": {"tab": "Body", "rotY": 90}, "at": "2026-11-27T09:29:02.617Z", ` +
			`"writtenOn": {"version": 2, "build": "asmst_1129230308"}}`, true, ""},
		{"an imported note's old fields alone", `{"legacy": {"n": 1, "batch": 3}}`, true, ""},
		{"an imported note's legacy that is no object", `{"pins": [], "legacy": "the source"}`, true, "screenshot data: legacy: give an object"},
		{"an imported note's writtenOn that is no object", `{"pins": [], "writtenOn": 2}`, true, "screenshot data: writtenOn: give an object"},
		{"an imported note's time that is no text", `{"pins": [], "at": 5}`, true, "screenshot data: at is the wrong type of value"},
		{"an imported note's field in other letters", `{"pins": [], "Legacy": {}}`, true, "screenshot data: Legacy: write it legacy"},
		{"an unknown field of an imported note", `{"pins": [], "tab": "Body"}`, true, `screenshot data: unknown field "tab"`},
		{"a new note's legacy", `{"pins": [], "legacy": {"tab": "Body"}}`, false, `screenshot data: unknown field "legacy"`},
		{"a new note's time", `{"pins": [], "at": "2026-11-27T09:29:02.617Z"}`, false, `screenshot data: unknown field "at"`},
		{"a new note's writtenOn", `{"pins": [], "writtenOn": {"version": 2}}`, false, `screenshot data: unknown field "writtenOn"`},
	} {
		err := modelanchor.CheckScreenshotData(json.RawMessage(shot), json.RawMessage(c.data), c.imported)
		switch {
		case c.refused == "" && err != nil:
			t.Errorf("Screenshot data, %s: %v, want it taken", c.name, err)
		case c.refused != "" && (!errors.Is(err, store.ErrInvalid) || err.Error() != c.refused):
			t.Errorf("Screenshot data, %s: %v, want the refusal %q", c.name, err, c.refused)
		}
	}

	d := newDeriving(t, "20971520")
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v1.glb"), Role: "model"},
		service.FileInput{Path: fixture(t, "concept_front.png"), Role: "render:front"})
	for _, anchor := range []string{`{"kind": "model", "colour": "red"}`, `{"kind": "model", ` + testCamera + `, "import": {"source": "notes"}}`,
		`{"kind": "model", "pin": {"point": [0, 1, 0]}, ` + testCamera + `}`, pinWith(map[string]any{"MESHHASH": "bogus"})} {
		_, err := d.svc.NewThread(t.Context(), owner, "", "hero", service.NewThreadInput{Anchor: json.RawMessage(anchor), Body: "x"})
		if kind, _ := service.Failure(err); kind != service.Invalid {
			t.Errorf("NewThread with %s: %v, want a 400", anchor, err)
		}
	}
	// a client's meshHash hides in no Screenshot data, nor does an unchecked list of pins: data a hit's shape does not
	// fit, or that Go's decoder reads otherwise than the page, is refused before anything is stored (here while the
	// stats are made, when Spiffa has no hash to put in its place)
	for _, malformed := range []string{
		pins(map[string]any{"panel": 0, "pin": json.RawMessage(`{"point": [0, 1, 0], "node": "figure/head", "meshHash": "bogus"}`)}),
		pins(map[string]any{"panel": 0, "pin": json.RawMessage(hit(map[string]any{"MESHHASH": "bogus"}))}),
		`{"pins": [{"n": 0, "panel": 99, "pin": {"point": [1]}}], "PINS": []}`,
	} {
		_, err := d.svc.NewThread(t.Context(), owner, "", "hero", service.NewThreadInput{Anchor: json.RawMessage(shot), Data: json.RawMessage(malformed), Body: "x"})
		if kind, _ := service.Failure(err); kind != service.Invalid {
			t.Errorf("NewThread with a Screenshot whose data is %s: %v, want a 400", malformed, err)
		}
	}
	if threads := threadsOf(t, d.svc, "hero"); len(threads) != 0 {
		t.Errorf("refused notes made threads: %+v", threads)
	}
	for _, anchor := range []string{`null`, pinOn("figure/head"), `{"kind": "image", "name": "concept_front.png", "point": [0.5, 0.5]}`} {
		if _, err := d.svc.NewThread(t.Context(), owner, "", "hero", service.NewThreadInput{Anchor: json.RawMessage(anchor), Body: "x"}); err != nil {
			t.Errorf("NewThread with %s: %v", anchor, err)
		}
	}
}

// changed is object with changes: a field changed to nil is left out.
func changed(object, changes map[string]any) map[string]any {
	for field, value := range changes {
		if value == nil {
			delete(object, field)
		} else {
			object[field] = value
		}
	}
	return object
}

// adjustPart is a part's fields in an Adjust anchor, as the page's
// placementOf writes them, here shoe_R's: moved 1 cm back and
// turned 12° about Blender's Y, with changes (as changed).
func adjustPart(changes map[string]any) map[string]any {
	return changed(map[string]any{"pivot_gltf": []float64{-0.1, 0.08, 0}, "pivot_blender": []float64{-0.1, 0, 0.08},
		"t_gltf": []float64{0, 0, -0.01}, "t_blender": []float64{0, 0.01, 0}, "q_gltf": []float64{0, 0, -0.104528, 0.994522},
		"q_blender": []float64{0, 0.104528, 0, 0.994522}, "euler_blender_deg": []float64{0, 12, 0}, "scale": 1}, changes)
}

// adjustWith is an Adjust of shoe_R, mirrored, with changes (as changed),
// in JSON.
func adjustWith(changes map[string]any) string {
	return jsonOf(changed(map[string]any{"mirror": true, "parts": map[string]any{"shoe_R": adjustPart(nil)}}, changes))
}

// jsonOf is v in JSON.
func jsonOf(v any) string {
	out, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(out)
}

// turnAboutY is an Adjust of shoe_R turned degrees about Blender's Y, with
// euler as its Euler angles, its quaternions rounded as the page rounds
// them.
func turnAboutY(degrees float64, euler []float64) string {
	half := degrees * math.Pi / 360
	sin, cos := math.Round(math.Sin(half)*1e6)/1e6, math.Round(math.Cos(half)*1e6)/1e6
	return adjustWith(map[string]any{"parts": map[string]any{"shoe_R": adjustPart(map[string]any{"q_gltf": []float64{0, 0, -sin, cos},
		"q_blender": []float64{0, sin, 0, cos}, "euler_blender_deg": euler})}})
}

// An Adjust's anchor has its fields exactly: whether the partner
// mirrors the change and, for each part it changes, the pivot and the move
// in glTF's and Blender's axes, the turn as quaternions in both and as
// Blender's XYZ Euler angles, and the size, 0.5 to 2. The fields agree: the
// quaternions are turns, the Blender fields are the glTF ones in Blender's
// axes, and the Euler angles are q_blender's turn, read any way round and
// rounded as the page rounds them. Anything else is refused, as NewThread
// refuses it.
func TestAdjustAnchorValidated(t *testing.T) {
	withPart := func(changes map[string]any) string {
		return adjustWith(map[string]any{"parts": map[string]any{"shoe_R": adjustPart(changes)}})
	}
	page := `{"kind": "model", ` + testCamera + `, ` + testView + `, "adjust": ` + adjustWith(nil) + `}`
	type adjustCase struct {
		name, adjust string
		imported     bool
		refused      string // the error after "model anchor: "; "" when the anchor passes
	}
	cases := []adjustCase{
		{"an Adjust", adjustWith(nil), false, ""},
		{"an imported Adjust", adjustWith(nil), true, ""},
		{"mirror off", adjustWith(map[string]any{"mirror": false}), false, ""},
		{"two parts", adjustWith(map[string]any{"parts": map[string]any{"shoe_R": adjustPart(nil), "shoe_L": adjustPart(nil)}}), false, ""},
		{"the smallest size", withPart(map[string]any{"scale": 0.5}), false, ""},
		{"the largest size", withPart(map[string]any{"scale": 2}), false, ""},

		{"no mirror", adjustWith(map[string]any{"mirror": nil}), false, "adjust.mirror: give true or false"},
		{"a mirror that is no switch", adjustWith(map[string]any{"mirror": "on"}), false, "adjust.mirror is the wrong type of value"},
		{"no parts", adjustWith(map[string]any{"parts": nil}), false, "adjust.parts: give the parts it changes"},
		{"no part", adjustWith(map[string]any{"parts": map[string]any{}}), false, "adjust.parts: give the parts it changes"},
		{"a part without a name", adjustWith(map[string]any{"parts": map[string]any{"": adjustPart(nil)}}), false, "adjust.parts: give each part's name"},
		{"an unknown field", adjustWith(map[string]any{"build": "char06s1"}), false, `unknown field "build"`},
		{"an unknown field of a part", withPart(map[string]any{"changed": true}), false, `unknown field "changed"`},
		{"a pivot of 2 numbers", withPart(map[string]any{"pivot_gltf": []float64{0, 1}}), false, "adjust.parts.shoe_R.pivot_gltf: give 3 numbers"},
		{"a quaternion of 3 numbers", withPart(map[string]any{"q_blender": []float64{0, 0, 0}}), false, "adjust.parts.shoe_R.q_blender: give 4 numbers"},
		{"a size above 2", withPart(map[string]any{"scale": 3}), false, "adjust.parts.shoe_R.scale: give a size from 0.5 to 2"},
		{"a size below 0.5", withPart(map[string]any{"scale": 0.4}), false, "adjust.parts.shoe_R.scale: give a size from 0.5 to 2"},
		{"no size", withPart(map[string]any{"scale": nil}), false, "adjust.parts.shoe_R.scale: give a size from 0.5 to 2"},

		{"the same turn read another way round", withPart(map[string]any{"euler_blender_deg": []float64{180, 168, 180}}), false, ""},
		{"the same turn once more round", withPart(map[string]any{"euler_blender_deg": []float64{0, 372, -360}}), false, ""},
		{"a turn the page rounded", turnAboutY(12.3456, []float64{0, 12.35, 0}), false, ""},
		{"Euler angles off by more than the page's rounding", turnAboutY(12.3456, []float64{0, 12.38, 0}), false,
			"adjust.parts.shoe_R.euler_blender_deg: q_blender turns (0.00, 12.35, 0.00)° in Blender's XYZ Euler angles"},
		{"a quaternion of another length", withPart(map[string]any{"q_blender": []float64{0, 0, 0, 2}}), false,
			"adjust.parts.shoe_R.q_blender: give a turn, a quaternion [x, y, z, w] of length 1"},
		{"a glTF quaternion of another length", withPart(map[string]any{"q_gltf": []float64{0, 0, -0.2, 0.994522}}), false,
			"adjust.parts.shoe_R.q_gltf: give a turn, a quaternion [x, y, z, w] of length 1"},
		{"a move in Blender's axes that is not the glTF one", withPart(map[string]any{"t_blender": []float64{0, -0.01, 0}}), false,
			"adjust.parts.shoe_R.t_blender: give the glTF field in Blender's axes, (x, -z, y)"},
		{"a pivot in Blender's axes that is not the glTF one", withPart(map[string]any{"pivot_blender": []float64{-0.1, 0.08, 0}}), false,
			"adjust.parts.shoe_R.pivot_blender: give the glTF field in Blender's axes, (x, -z, y)"},
		{"a turn in Blender's axes that is not the glTF one", withPart(map[string]any{"q_blender": []float64{0, -0.104528, 0, 0.994522}}), false,
			"adjust.parts.shoe_R.q_blender: give the glTF field in Blender's axes, (x, -z, y)"},
		{"Euler angles of another turn", withPart(map[string]any{"euler_blender_deg": []float64{0, 45, 0}}), false,
			"adjust.parts.shoe_R.euler_blender_deg: q_blender turns (0.00, 12.00, 0.00)° in Blender's XYZ Euler angles"},
		{"Euler angles in three's order, X then Y within the turned axes", withPart(map[string]any{"q_gltf": []float64{0.353553, 0.146447, -0.353553, 0.853553},
			"q_blender": []float64{0.353553, 0.353553, 0.146447, 0.853553}, "euler_blender_deg": []float64{45, 45, 0}}), false,
			"adjust.parts.shoe_R.euler_blender_deg: q_blender turns (54.74, 30.00, 35.26)° in Blender's XYZ Euler angles"},
		{"an imported Adjust whose Euler angles are another turn's", withPart(map[string]any{"euler_blender_deg": []float64{0, 45, 0}}), true,
			"adjust.parts.shoe_R.euler_blender_deg: q_blender turns (0.00, 12.00, 0.00)° in Blender's XYZ Euler angles"},
	}
	// an imported Adjust has every field too
	for field, n := range map[string]int{"pivot_gltf": 3, "pivot_blender": 3, "t_gltf": 3, "t_blender": 3, "q_gltf": 4, "q_blender": 4, "euler_blender_deg": 3} {
		cases = append(cases, adjustCase{"a part without " + field, withPart(map[string]any{field: nil}), true,
			fmt.Sprintf("adjust.parts.shoe_R.%s: give %d numbers", field, n)})
	}
	for _, c := range cases {
		err := modelanchor.Check(json.RawMessage(`{"kind": "model", "adjust": `+c.adjust+`}`), c.imported)
		switch {
		case c.refused == "" && err != nil:
			t.Errorf("%s: %v, want it taken", c.name, err)
		case c.refused != "" && (!errors.Is(err, store.ErrInvalid) || err.Error() != "model anchor: "+c.refused):
			t.Errorf("%s: %v, want a refusal %q", c.name, err, "model anchor: "+c.refused)
		}
	}
	if err := modelanchor.Check(json.RawMessage(page), false); err != nil {
		t.Errorf("an Adjust as the page sends it, with its camera and view: %v", err)
	}

	svc, _ := newService(t)
	publish(t, svc, agent, "hero", service.PublishInput{Kind: "model", Files: []service.FileInput{{Path: writeFile(t, t.TempDir(), "hero.glb", "glTF hero"), Role: "model"}}})
	refused := `{"kind": "model", "adjust": ` + withPart(map[string]any{"scale": 3}) + `}`
	if _, err := svc.NewThread(t.Context(), owner, "", "hero", service.NewThreadInput{Anchor: json.RawMessage(refused), Body: "x"}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("NewThread with %s: %v, want a 400", refused, err)
	}
	th, err := svc.NewThread(t.Context(), owner, "", "hero", service.NewThreadInput{Anchor: json.RawMessage(page), Body: "shoe_R 0.0/1.0/0.0 cm · mirror on"})
	if err != nil || !jsonEqual(th.Anchor, json.RawMessage(page)) {
		t.Errorf("NewThread with an Adjust: %s, %v; want the anchor as sent", th.Anchor, err)
	}
}

// meshHashOf is the meshHash of a thread's pin, "" when it has none.
func meshHashOf(t *testing.T, th api.Thread) string {
	t.Helper()
	var a struct {
		Pin struct {
			MeshHash string `json:"meshHash"`
		} `json:"pin"`
	}
	if err := json.Unmarshal(th.Anchor, &a); err != nil {
		t.Fatal(err)
	}
	return a.Pin.MeshHash
}

// meshHashes are the hashes of the meshes of v's model by node path, once
// its stats are made.
func (d *deriving) meshHashes(t *testing.T, slug string, n int) map[string]string {
	t.Helper()
	var got api.VersionStats
	eventually(t, "the stats", func() bool {
		var err error
		if got, err = d.svc.Stats(t.Context(), "", slug, n, "model"); err != nil {
			t.Fatal(err)
		}
		return got.State == "done"
	})
	var stats service.ModelStats
	if err := json.Unmarshal(got.Stats, &stats); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, m := range stats.Meshes {
		out[m.Node] = m.Hash
	}
	return out
}

// A pin's mesh hash is the one the version's stats give its node once they
// are made; while they are pending the pin has none, and Placement reads the
// written version's stats instead.
func TestPinMeshHashFilledFromStats(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v1.glb"), Role: "model"})
	pin := func(node, body string) api.Thread {
		t.Helper()
		th, err := d.svc.NewThread(t.Context(), owner, "", "hero", service.NewThreadInput{Anchor: json.RawMessage(pinOn(node)), Body: body})
		if err != nil {
			t.Fatal(err)
		}
		return th
	}
	if early := pin("figure/head", "while the stats are made"); meshHashOf(t, early) != "" {
		t.Errorf("a pin before the stats: %s, want no meshHash", early.Anchor)
	}

	d.run(t)
	hashes := d.meshHashes(t, "hero", 1)
	head := pin("figure/head", "the head")
	if got := meshHashOf(t, head); got == "" || got != hashes["figure/head"] {
		t.Errorf("the pin's meshHash = %q, want the head's %q", got, hashes["figure/head"])
	}
	var a struct {
		Pin    map[string]any `json:"pin"`
		Camera map[string]any `json:"camera"`
	}
	if err := json.Unmarshal(head.Anchor, &a); err != nil || a.Pin["node"] != "figure/head" || a.Pin["file"] != "original" || a.Camera["fov"] != 28.0 {
		t.Errorf("the rest of the anchor: %s, %v", head.Anchor, err)
	}
	if unlisted := pin("figure/hat", "a node the stats do not list"); meshHashOf(t, unlisted) != "" {
		t.Errorf("a pin on a node the stats do not list: %s, want no meshHash", unlisted.Anchor)
	}
}

// dataHashes are the meshHash of each pin of a thread's first comment's
// data, "" for a pin that has none.
func dataHashes(t *testing.T, th api.Thread) []string {
	t.Helper()
	var data struct {
		Pins []struct {
			Pin *struct {
				MeshHash string `json:"meshHash"`
			} `json:"pin"`
		} `json:"pins"`
	}
	if err := json.Unmarshal(th.Comments[0].Data, &data); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range data.Pins {
		out = append(out, p.Pin.MeshHash)
	}
	return out
}

// Spiffa alone fills a pin's meshHash, a Screenshot's data pins' too: one the
// caller sends is dropped, so a pin written while the stats are pending has
// none and is placed by the written version's stats once they are made, and
// one written after has the stats' hash. A data pin on another asset's
// panel, or on a lineup member of another asset, has none. A pin sent with a wrong hash is not outdated where its
// mesh did not change.
func TestClientMeshHashDropped(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v1.glb"), Role: "model"})
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v2.glb"), Role: "model"})
	pin := `{"kind": "model", "pin": ` + hit(map[string]any{"meshHash": "bogus"}) + `, ` + testCamera + `}`
	shot := `{"kind": "model", ` + testCamera + `, "view": {"role": "model", "size": [1400, 900]}, "screenshot": {"image": [1400, 900], "panels": [` +
		`{"label": "A", "asset": "hero", "version": 1, "role": "model"}, {"label": "B", "asset": "prop", "version": 1, "role": "model"}]}}`
	data := `{"pins": [{"n": 1, "screen": [400, 300], "text": "", "panel": 0, "pin": ` + hit(map[string]any{"point": []float64{0, 1.6, 0}, "meshHash": "bogus"}) + `},
		{"n": 2, "screen": [900, 300], "text": "", "panel": 1, "pin": ` + hit(map[string]any{"point": []float64{0, 0.5, 0}, "node": "box", "mesh": "box", "meshHash": "bogus"}) + `}], "shapes": []}`
	note := func(body, anchor, data string) api.Thread {
		t.Helper()
		in := service.NewThreadInput{Version: 1, Anchor: json.RawMessage(anchor), Body: body}
		if data != "" {
			in.Data = json.RawMessage(data)
		}
		th, err := d.svc.NewThread(t.Context(), owner, "", "hero", in)
		if err != nil {
			t.Fatal(err)
		}
		return th
	}
	if early := note("a pin while the stats are made", pin, ""); meshHashOf(t, early) != "" {
		t.Errorf("a pin sent with a meshHash while the stats are made: %s, want none", early.Anchor)
	}
	if early := note("a Screenshot while the stats are made", shot, data); !slices.Equal(dataHashes(t, early), []string{"", ""}) {
		t.Errorf("a Screenshot's pins sent with a meshHash while the stats are made: %s, want none", early.Comments[0].Data)
	}

	d.run(t)
	head := d.meshHashes(t, "hero", 1)["figure/head"]
	d.meshHashes(t, "hero", 2)
	if late := note("a pin", pin, ""); meshHashOf(t, late) != head {
		t.Errorf("a pin sent with a meshHash: %s, want the head's %s", late.Anchor, head)
	}
	if late := note("a Screenshot", shot, data); !slices.Equal(dataHashes(t, late), []string{head, ""}) {
		t.Errorf("a Screenshot's pins sent with a meshHash: %s, want the head's %s and none for the prop's", late.Comments[0].Data, head)
	}
	// on a lineup, a pin is on its member's version and file: hero v1's here, and the prop's, another asset's, has none
	lined := strings.Replace(shot, `"role": "model"}, {"label": "B"`, `"role": "model", "line": [{"asset": "hero", "version": 1}, {"asset": "prop", "version": 1}]}, {"label": "B"`, 1)
	onMembers := strings.Replace(strings.Replace(data, `"panel": 0, "pin"`, `"panel": 0, "member": 0, "pin"`, 1), `"panel": 1, "pin"`, `"panel": 0, "member": 1, "pin"`, 1)
	if late := note("a Screenshot of a lineup", lined, onMembers); !slices.Equal(dataHashes(t, late), []string{head, ""}) {
		t.Errorf("a Screenshot's pins on a lineup's members: %s, want hero v1's head %s and none for the prop's", late.Comments[0].Data, head)
	}
	threads, err := d.svc.Threads(t.Context(), "", "hero", service.ThreadQuery{On: 2})
	if err != nil {
		t.Fatal(err)
	}
	for _, th := range threads {
		if th.Placement != "current" {
			t.Errorf("%s on v2, whose head is v1's: %s, want current", th.Comments[0].Body, th.Placement)
		}
	}
}

// A pin made in a compare panel is a thread on that panel's asset and
// version, with the mesh hash of that version's mesh; its page says which
// version the page showed.
func TestComparePanelPinGoesOnPanelVersion(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.run(t)
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v1.glb"), Role: "model"})
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v2.glb"), Role: "model"})
	d.publishModel(t, "prop", false, service.FileInput{Path: fixture(t, "box.glb"), Role: "model"})
	v1, v2, prop := d.meshHashes(t, "hero", 1), d.meshHashes(t, "hero", 2), d.meshHashes(t, "prop", 1)
	// the page shows hero v2; panel B shows v1, panel C the prop
	inPanel := func(slug string, n int, node string) api.Thread {
		t.Helper()
		anchor := `{"kind": "model", "pin": ` + hit(map[string]any{"node": node, "mesh": node[strings.LastIndex(node, "/")+1:]}) + `, ` + testCamera + `, "page": {"asset": "hero", "version": 2}}`
		th, err := d.svc.NewThread(t.Context(), owner, "", slug, service.NewThreadInput{Version: n, Anchor: json.RawMessage(anchor), Body: "in panel " + slug})
		if err != nil {
			t.Fatal(err)
		}
		return th
	}
	b := inPanel("hero", 1, "figure/hand_L")
	if b.Asset != "hero" || b.Version != 1 || meshHashOf(t, b) != v1["figure/hand_L"] || v1["figure/hand_L"] == v2["figure/hand_L"] {
		t.Errorf("the pin in panel B: %s v%d, %s; want hero v1 with v1's hand_L", b.Asset, b.Version, b.Anchor)
	}
	var page struct {
		Page struct {
			Asset   string `json:"asset"`
			Version int    `json:"version"`
		} `json:"page"`
	}
	if err := json.Unmarshal(b.Anchor, &page); err != nil || page.Page.Asset != "hero" || page.Page.Version != 2 {
		t.Errorf("the pin's page: %+v, %v", page.Page, err)
	}
	c := inPanel("prop", 1, "box")
	if c.Asset != "prop" || c.Version != 1 || meshHashOf(t, c) != prop["box"] {
		t.Errorf("the pin in panel C: %s v%d, %s; want prop v1 with its box", c.Asset, c.Version, c.Anchor)
	}
	threads, err := d.svc.Threads(t.Context(), "", "hero", service.ThreadQuery{On: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(threads) != 1 || threads[0].Placement != "outdated" {
		t.Errorf("hero's threads on v2: %+v, want panel B's pin outdated (hand_L changed since v1)", threads)
	}
}

// Send of a Screenshot that is retried, as after a dropped answer, finds
// the thread the first made: one thread, with one set of data and pictures.
// Its server draft kept the clean picture and the marks until then.
func TestRetriedScreenshotThreadIsOne(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v1.glb"), Role: "model"})
	marked, err := d.svc.Upload(t.Context(), owner, strings.NewReader("marked png"), "shot.png")
	if err != nil {
		t.Fatal(err)
	}
	clean := writeFile(t, t.TempDir(), "clean.png", "clean png")
	anchor := json.RawMessage(`{"kind": "model", ` + testCamera + `, "view": {"role": "model", "size": [1400, 900]}, "screenshot": {"image": [1400, 900], "panels": [` +
		`{"label": "A", "asset": "hero", "version": 1, "role": "model", "profile": "three"}]}}`)
	data := json.RawMessage(`{"pins": [{"n": 1, "screen": [400, 300], "text": "the ear", "panel": 0, "pin": ` + hit(map[string]any{"point": []float64{0.02, 1.61, 0.11}}) + `}], "shapes": []}`)

	key := "new:-:hero/1:screenshot:c1"
	_, err = d.svc.PutDraft(t.Context(), owner, "", key, service.DraftInput{Asset: "hero", Version: 1, Anchor: anchor, Data: data,
		Attachments: []service.AttachmentInput{{Path: clean, Role: "screenshot", Meta: json.RawMessage(`{"clean": true}`)}}})
	if err != nil {
		t.Fatal(err)
	}
	drafts, err := d.svc.Drafts(t.Context(), owner, "", "hero")
	if err != nil {
		t.Fatal(err)
	}
	want := api.Attachment{Hash: sha("clean png"), Role: "screenshot", URL: "/api/blobs/" + sha("clean png"), MIME: "image/png", Size: 9, Meta: json.RawMessage(`{"clean":true}`)}
	if len(drafts) != 1 || len(drafts[0].Attachments) != 1 || !attachmentIs(drafts[0].Attachments[0], want) || !jsonEqual(drafts[0].Data, data) {
		t.Fatalf("the draft = %+v, want its marks and the clean picture %+v", drafts, want)
	}

	send := service.NewThreadInput{Version: 1, Anchor: anchor, Body: "1. the ear", ClientID: "c1", Data: data,
		Attachments: []service.AttachmentInput{{Hash: marked.Hash, Role: "screenshot"}}}
	first, err := d.svc.NewThread(t.Context(), owner, "", "hero", send)
	if err != nil {
		t.Fatal(err)
	}
	again, err := d.svc.NewThread(t.Context(), owner, "", "hero", send)
	if err != nil {
		t.Fatal(err)
	}
	threads := threadsOf(t, d.svc, "hero")
	if again.ID != first.ID || len(threads) != 1 || len(threads[0].Comments) != 1 {
		t.Fatalf("a retried Send: %s then %s, threads %+v; want one thread", first.ID, again.ID, threads)
	}
	root := threads[0].Comments[0]
	shot := api.Attachment{Hash: marked.Hash, Role: "screenshot", URL: "/api/blobs/" + marked.Hash, MIME: "image/png", Size: marked.Size, Meta: json.RawMessage(`{}`)}
	if len(root.Attachments) != 1 || !attachmentIs(root.Attachments[0], shot) || !jsonEqual(root.Data, data) {
		t.Errorf("the root = %+v, want the marks and one picture %+v", root, shot)
	}
	if got := threads[0].Words; got != "screenshot 1400×900, 1 pin: 1 head (0.020, -0.110, 1.610); camera front-3/4 left" {
		t.Errorf("the thread's words: %q", got)
	}

	// a file is attached by path only locally
	paired := owner
	paired.Local = false
	_, err = d.svc.NewThread(t.Context(), paired, "", "hero", service.NewThreadInput{Body: "from the paired device", Attachments: []service.AttachmentInput{{Path: clean}}})
	if !errors.Is(err, service.ErrForbidden) {
		t.Errorf("a path from a paired device: %v, want ErrForbidden", err)
	}
	for _, bad := range []service.AttachmentInput{{}, {Hash: marked.Hash, Path: clean}} {
		_, err := d.svc.Reply(t.Context(), owner, first.ID, service.ReplyInput{Body: "x", Attachments: []service.AttachmentInput{bad}})
		if !errors.Is(err, store.ErrInvalid) {
			t.Errorf("an attachment %+v: %v, want ErrInvalid", bad, err)
		}
	}
}

// attachmentIs tells whether an attachment is want, its meta compared as
// JSON.
func attachmentIs(got, want api.Attachment) bool {
	return got.Hash == want.Hash && got.Role == want.Role && got.URL == want.URL && got.MIME == want.MIME && got.Size == want.Size &&
		jsonEqual(got.Meta, want.Meta)
}

// jsonEqual tells whether two JSON texts hold the same value.
func jsonEqual(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	ax, _ := json.Marshal(x)
	by, _ := json.Marshal(y)
	return string(ax) == string(by)
}

// testPose is a pose a note was written at: the wave clip at 1.24 s, its
// shapes by the look's rules.
const testPose = `"pose": {"clip": "wave", "time": 1.24, "shapes": "rules"}`

// withPose is a model anchor with pose given as its pose, in JSON.
func withPose(anchor, pose string) string {
	return strings.Replace(anchor, `{"kind": "model", `, `{"kind": "model", "pose": `+pose+`, `, 1)
}

// A model anchor may say the pose it was written at: a clip, a time from 0,
// whose shapes the look's rules drive or the owner set by hand, and the
// shapes set by hand (up to 32, each from 0 to 1); and its view the named
// view, the X-ray, the concept picture's opacity, the model's size, the
// figure beside it, the lineup and the stand it showed. Each key is checked
// as the rest: anything else is a 400, as an unknown key of either still
// is.
func TestModelAnchorPose(t *testing.T) {
	morphs := func(n int, weight float64) string {
		names := map[string]float64{}
		for i := range n {
			names[fmt.Sprintf("shape%02d", i)] = weight
		}
		return jsonOf(names)
	}
	member := func(changes map[string]any) string {
		return jsonOf(changed(map[string]any{"asset": "char-03", "version": 12, "role": "lod:mid", "label": "the old hero", "position": []float64{1, 0, 0},
			"yaw": -90, "scale": 1.5}, changes))
	}
	line := func(n int, member string) string {
		return `[` + strings.TrimSuffix(strings.Repeat(member+`, `, n), `, `) + `]`
	}
	view := func(fields string) string {
		return `{"kind": "model", ` + testCamera + `, "view": {"role": "model", ` + fields + `}}`
	}
	pin := pinOn("figure/head")
	every := `"preset": "Left armpit", "xray": true, "concept": 0.5, "fit": "figure", "figure": true, "line": ` + line(16, member(nil)) +
		`, "stand": {"count": 160, "from": [36, 70], "seed": 7, "sway": true}`
	for _, c := range []struct {
		name, anchor string
		refused      string // in the error; "" when the anchor passes
	}{
		{"a pin at a pose", withPose(pin, `{"clip": "wave", "time": 1.24, "shapes": "rules"}`), ""},
		{"a pin at the clip's start", withPose(pin, `{"clip": "idle", "time": 0, "shapes": "manual"}`), ""},
		{"shapes set by hand", withPose(pin, `{"clip": "wave", "time": 1.24, "shapes": "manual", "morphs": {"Grip.R": 1, "Smile": 0.35}}`), ""},
		{"other shapes set by hand under the look's rules", withPose(pin, `{"clip": "wave", "time": 1.24, "shapes": "rules", "morphs": {"HatOff": 0}}`), ""},
		{"32 shapes", withPose(pin, `{"clip": "wave", "time": 1.24, "shapes": "manual", "morphs": `+morphs(32, 1)+`}`), ""},
		{"a clip of 128 letters", withPose(pin, `{"clip": "`+strings.Repeat("ä", 128)+`", "time": 1, "shapes": "rules"}`), ""},
		{"a Screenshot at a pose", withPose(`{"kind": "model", `+testCamera+`, "view": {"role": "model", "size": [1400, 900]}, "screenshot": {"image": [1400, 900], "panels": []}}`,
			`{"clip": "wave", "time": 1.24, "shapes": "rules"}`), ""},
		{"a pose given as null", withPose(pin, `null`), ""},
		{"every new view key", view(every), ""},
		{"a lineup of one", view(`"line": ` + line(1, `{"asset": "char-03", "version": 1}`)), ""},
		{"a fit to 1 m", view(`"fit": "unit", "figure": false, "xray": false, "concept": 0`), ""},
		{"a stand of one level", view(`"stand": {"count": 10, "from": [], "seed": -3, "sway": false}`), ""},
		{"a member of a variant", view(`"line": [` + member(map[string]any{"role": "variant:nohat"}) + `]`), ""},
		{"a pin on a lineup file's member", view(`"member": 15`), ""},
		{"a pin on the line's last member", view(`"line": ` + line(4, member(nil)) + `, "member": 3`), ""},
		{"a Screenshot of a lineup", `{"kind": "model", ` + testCamera + `, "view": {"role": "model", "size": [700, 450]}, "screenshot": {"image": [700, 450], "panels": [` +
			`{"label": "A · v1", "asset": "row", "version": 1, "role": "model", "line": ` + line(2, member(nil)) + `}]}}`, ""},

		{"a time before the clip", withPose(pin, `{"clip": "wave", "time": -1, "shapes": "rules"}`), "model anchor: pose.time: give the time in the clip, from 0 s"},
		{"a pose without its time", withPose(pin, `{"clip": "wave", "shapes": "rules"}`), "model anchor: pose.time: give the time in the clip, from 0 s"},
		{"a pose without its clip", withPose(pin, `{"clip": "", "time": 1, "shapes": "rules"}`), "model anchor: pose.clip: give the clip's name, 1 to 128 letters"},
		{"a clip of 129 letters", withPose(pin, `{"clip": "`+strings.Repeat("a", 129)+`", "time": 1, "shapes": "rules"}`), "model anchor: pose.clip: give the clip's name, 1 to 128 letters"},
		{"shapes both ways", withPose(pin, `{"clip": "wave", "time": 1.24, "shapes": "both"}`), "model anchor: pose.shapes: give rules or manual"},
		{"a pose without its shapes", withPose(pin, `{"clip": "wave", "time": 1.24}`), "model anchor: pose.shapes: give rules or manual"},
		{"33 shapes", withPose(pin, `{"clip": "wave", "time": 1.24, "shapes": "manual", "morphs": `+morphs(33, 1)+`}`), "model anchor: pose.morphs: give at most 32 shapes"},
		{"a shape at 1.5", withPose(pin, `{"clip": "wave", "time": 1.24, "shapes": "manual", "morphs": {"Grip.R": 1.5}}`), "model anchor: pose.morphs.Grip.R: give a weight from 0 to 1"},
		{"a shape below 0", withPose(pin, `{"clip": "wave", "time": 1.24, "shapes": "manual", "morphs": {"Grip.R": -0.1}}`), "model anchor: pose.morphs.Grip.R: give a weight from 0 to 1"},
		{"a shape without a name", withPose(pin, `{"clip": "wave", "time": 1.24, "shapes": "manual", "morphs": {"": 1}}`), "model anchor: pose.morphs: give each shape's name"},
		{"an unknown pose key", withPose(pin, `{"clip": "wave", "time": 1.24, "shapes": "rules", "speed": 0.5}`), `model anchor: unknown field "speed"`},
		{"a pose key in other letters", withPose(pin, `{"Clip": "wave", "time": 1.24, "shapes": "rules"}`), "model anchor: pose.Clip: write it clip"},
		{"a pose that is no object", withPose(pin, `"wave"`), "model anchor: pose is the wrong type of value"},
		{"an empty preset", view(`"preset": ""`), "model anchor: view.preset: give the view's name, 1 to 64 letters"},
		{"a preset of 65 letters", view(`"preset": "` + strings.Repeat("a", 65) + `"`), "model anchor: view.preset: give the view's name, 1 to 64 letters"},
		{"an X-ray that is no switch", view(`"xray": 1`), "model anchor: view.xray is the wrong type of value"},
		{"a concept picture above 1", view(`"concept": 1.2`), "model anchor: view.concept: give the concept picture's opacity, from 0 to 1"},
		{"another fit", view(`"fit": "game"`), "model anchor: view.fit: give figure or unit"},
		{"a figure that is no switch", view(`"figure": "on"`), "model anchor: view.figure is the wrong type of value"},
		{"an empty lineup", view(`"line": []`), "model anchor: view.line: give 1 to 16 members"},
		{"a lineup of 17", view(`"line": ` + line(17, member(nil))), "model anchor: view.line: give 1 to 16 members"},
		{"a member at size 0", view(`"line": [` + member(nil) + `, ` + member(map[string]any{"scale": 0}) + `]`), "model anchor: view.line[1].scale: give a size above 0"},
		{"a member's unknown key", view(`"line": [` + member(map[string]any{"colour": "red"}) + `]`), `model anchor: unknown field "colour"`},
		{"a member without its asset", view(`"line": [` + member(map[string]any{"asset": nil}) + `]`), "model anchor: view.line[0].asset: give the asset's slug"},
		{"a member of no slug", view(`"line": [` + member(map[string]any{"asset": "Hero 03"}) + `]`), "model anchor: view.line[0].asset: give the asset's slug"},
		{"a member without its version", view(`"line": [` + member(map[string]any{"version": nil}) + `]`), "model anchor: view.line[0].version: give the version's number, from 1"},
		{"a member of another role", view(`"line": [` + member(map[string]any{"role": "render:front"}) + `]`), "model anchor: view.line[0].role: give model, lod:<name> or variant:<name>"},
		{"a member's long label", view(`"line": [` + member(map[string]any{"label": strings.Repeat("a", 61)}) + `]`), "model anchor: view.line[0].label: give at most 60 letters"},
		{"a member at 2 numbers", view(`"line": [` + member(map[string]any{"position": []float64{1, 0}}) + `]`), "model anchor: view.line[0].position: give 3 numbers"},
		{"a member below 0", view(`"member": -1`), "model anchor: view.member: give the index of the lineup's member, from 0"},
		{"a member past 16", view(`"member": 16`), "model anchor: view.member: give the index of the lineup's member, from 0"},
		{"a member the line lacks", view(`"line": ` + line(4, member(nil)) + `, "member": 4`), "model anchor: view.member: give the index of the lineup's member, from 0"},
		{"a member that is no index", view(`"member": "rig-a"`), "model anchor: view.member is the wrong type of value"},
		{"a Screenshot panel's empty line", `{"kind": "model", ` + testCamera + `, "screenshot": {"image": [700, 450], "panels": [{"label": "A", "asset": "row", "version": 1, "line": []}]}}`,
			"model anchor: screenshot.panels[0].line: give 1 to 16 members"},
		{"a Screenshot panel's member at size 0", `{"kind": "model", ` + testCamera + `, "screenshot": {"image": [700, 450], "panels": [{"label": "A", "asset": "row", "version": 1, "line": [` +
			member(map[string]any{"scale": 0}) + `]}]}}`, "model anchor: screenshot.panels[0].line[0].scale: give a size above 0"},
		{"a stand of 9 trees", view(`"stand": {"count": 9, "from": [36], "seed": 7, "sway": true}`), "model anchor: view.stand.count: give 10 to 400 trees"},
		{"a stand of 401 trees", view(`"stand": {"count": 401, "from": [36], "seed": 7, "sway": true}`), "model anchor: view.stand.count: give 10 to 400 trees"},
		{"a stand without its levels", view(`"stand": {"count": 160, "seed": 7, "sway": true}`), "model anchor: view.stand.from: give where each level after the first starts, in metres from 0"},
		{"a level before the model", view(`"stand": {"count": 160, "from": [-1], "seed": 7, "sway": true}`), "model anchor: view.stand.from: give where each level after the first starts, in metres from 0"},
		{"a stand without its seed", view(`"stand": {"count": 160, "from": [36], "sway": true}`), "model anchor: view.stand.seed: give the seed, a whole number"},
		{"a seed that is no whole number", view(`"stand": {"count": 160, "from": [36], "seed": 7.5, "sway": true}`), "model anchor: view.stand.seed is the wrong type of value"},
		{"a stand without its wind", view(`"stand": {"count": 160, "from": [36], "seed": 7}`), "model anchor: view.stand.sway: give true or false"},
		{"an unknown stand key", view(`"stand": {"count": 160, "from": [36], "seed": 7, "sway": true, "height": [10, 20]}`), `model anchor: unknown field "height"`},
		{"an unknown view key", view(`"bookmark": 3`), `model anchor: unknown field "bookmark"`},
	} {
		err := modelanchor.Check(json.RawMessage(c.anchor), false)
		switch {
		case c.refused == "" && err != nil:
			t.Errorf("%s: %v, want it taken", c.name, err)
		case c.refused != "" && (!errors.Is(err, store.ErrInvalid) || err.Error() != c.refused):
			t.Errorf("%s: %v, want the refusal %q", c.name, err, c.refused)
		}
	}

	// NewThread takes a posed pin and refuses the rest with a 400, storing nothing
	d := newDeriving(t, "20971520")
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v1.glb"), Role: "model"})
	for _, anchor := range []string{
		withPose(pin, `{"clip": "wave", "time": -1, "shapes": "rules"}`), withPose(pin, `{"clip": "wave", "time": 1.24, "shapes": "both"}`),
		withPose(pin, `{"clip": "wave", "time": 1.24, "shapes": "manual", "morphs": `+morphs(33, 1)+`}`),
		withPose(pin, `{"clip": "wave", "time": 1.24, "shapes": "manual", "morphs": {"Grip.R": 1.5}}`),
		withPose(pin, `{"clip": "wave", "time": 1.24, "shapes": "rules", "speed": 0.5}`),
		view(`"line": ` + line(17, member(nil))), view(`"line": [` + member(map[string]any{"scale": 0}) + `]`),
		view(`"line": [` + member(map[string]any{"colour": "red"}) + `]`), view(`"bookmark": 3`),
	} {
		_, err := d.svc.NewThread(t.Context(), owner, "", "hero", service.NewThreadInput{Anchor: json.RawMessage(anchor), Body: "x"})
		if kind, _ := service.Failure(err); kind != service.Invalid {
			t.Errorf("NewThread with %s: %v, want a 400", anchor, err)
		}
	}
	if threads := threadsOf(t, d.svc, "hero"); len(threads) != 0 {
		t.Errorf("refused notes made threads: %+v", threads)
	}
	for _, anchor := range []string{withPose(pin, `{"clip": "wave", "time": 1.24, "shapes": "rules", "morphs": {"HatOff": 1}}`), view(every)} {
		if _, err := d.svc.NewThread(t.Context(), owner, "", "hero", service.NewThreadInput{Anchor: json.RawMessage(anchor), Body: "x"}); err != nil {
			t.Errorf("NewThread with %s: %v", anchor, err)
		}
	}
}
