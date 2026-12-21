package scene

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// Style is what a project adds to Spiffa's neutral scene viewer
// (docs/scene-styles.md): its prop kinds' plain shapes, other kit node
// names of an asset, turns about up in degrees, the kinds that lean by their
// tilt, and the scene's cameras and layers. The page draws with it
// (page/src/viewer/scene/style.js, cameras.js, overlays.js); ParseStyle
// checks a style file before the server serves it.
type Style struct {
	Shapes  map[string]Shape   `json:"shapes,omitempty"`
	Nodes   map[string]string  `json:"nodes,omitempty"`
	Turns   map[string]float64 `json:"turns,omitempty"`
	Tilts   []string           `json:"tilts,omitempty"`
	Cameras []StyleCamera      `json:"cameras,omitempty"`
	Layers  []Layer            `json:"layers,omitempty"`
}

// Shape is a prop kind's plain shape in a scene style: a box or a cylinder
// standing on its origin, in its colour (#rrggbb).
type Shape struct {
	Box      []float64 `json:"box,omitempty"`
	Cylinder []float64 `json:"cylinder,omitempty"`
	Segments int       `json:"segments,omitempty"`
	Axis     string    `json:"axis,omitempty"`
	Colour   string    `json:"colour,omitempty"`
}

// StyleCamera is a named camera of a scene style: its id (the address's preset
// and a note's camera name), its label, and how it is placed: it frames
// the terrain ("all") or some props, from Direction, or it looks at Look
// from From, each a place or a list of places of which the first the draw
// list has wins.
type StyleCamera struct {
	ID         string          `json:"id"`
	Label      string          `json:"label"`
	Projection string          `json:"projection,omitempty"`
	Fov        *float64        `json:"fov,omitempty"`
	Shows      *float64        `json:"shows,omitempty"`
	Frame      json.RawMessage `json:"frame,omitempty"`
	Direction  []float64       `json:"direction,omitempty"`
	Look       json.RawMessage `json:"look,omitempty"`
	From       json.RawMessage `json:"from,omitempty"`
}

// Place is where a camera looks or stands: one of a point, a point of the
// path (metres along it, start, middle, end, or a field of the draw list
// that holds such a distance), the first prop of some kinds or ids, a point
// the draw list holds at a field, or (in From) the point the camera looks
// at; then moved Along the path's way there and to its Left, by Offset, and
// set Ground metres above the ground or raised Up metres.
type Place struct {
	Point  []float64       `json:"point,omitempty"`
	Path   json.RawMessage `json:"path,omitempty"`
	By     *float64        `json:"by,omitempty"`
	Kinds  []string        `json:"kinds,omitempty"`
	Items  []string        `json:"items,omitempty"`
	Field  string          `json:"field,omitempty"`
	Look   bool            `json:"look,omitempty"`
	Along  *float64        `json:"along,omitempty"`
	Left   *float64        `json:"left,omitempty"`
	Offset []float64       `json:"offset,omitempty"`
	Ground *float64        `json:"ground,omitempty"`
	Up     *float64        `json:"up,omitempty"`
}

// Layer is a layer of a scene style: its id (the address's layers), its
// label, whether it is on while the address names no layers, and what it
// shows: the overlays of a role, the items at a field of the draw list
// (drawn as Shape says), the props of some kinds or tags, or all of the
// overlays and the draw list's layers.
type Layer struct {
	ID         string   `json:"id"`
	Label      string   `json:"label"`
	On         bool     `json:"on,omitempty"`
	Overlays   string   `json:"overlays,omitempty"`
	Field      string   `json:"field,omitempty"`
	Kinds      []string `json:"kinds,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	All        bool     `json:"all,omitempty"`
	Shape      string   `json:"shape,omitempty"`
	Width      string   `json:"width,omitempty"`
	HalfWidths string   `json:"halfWidths,omitempty"`
	Half       *float64 `json:"half,omitempty"`
	Radius     *float64 `json:"radius,omitempty"`
	Text       string   `json:"text,omitempty"`
}

// idPattern is a camera's or a layer's id: letters, digits, "-", "_" and
// ".", up to 64, starting with a letter or a digit.
var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// strict decodes data into v, refusing a key v does not name and anything
// after the value.
func strict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("more than one JSON value")
	}
	return nil
}

// ParseStyle reads a scene style file's bytes: a JSON object of the keys
// Style names and no other, each shape a box of 3 sizes or a cylinder of
// its top and bottom radii and height (its axis y, x or z), each camera and
// layer with an id of its own and a label, placed or showing as
// docs/scene-styles.md says. Its error says why, naming the shape,
// camera or layer.
func ParseStyle(data []byte) (Style, error) {
	var style Style
	if err := strict(data, &style); err != nil {
		return Style{}, err
	}
	for kind, shape := range style.Shapes {
		switch {
		case (shape.Box == nil) == (shape.Cylinder == nil):
			return Style{}, fmt.Errorf("shape %s: give box or cylinder", kind)
		case shape.Box != nil && len(shape.Box) != 3, shape.Cylinder != nil && len(shape.Cylinder) != 3:
			return Style{}, fmt.Errorf("shape %s: give 3 numbers", kind)
		case shape.Axis != "" && shape.Axis != "x" && shape.Axis != "y" && shape.Axis != "z":
			return Style{}, fmt.Errorf("shape %s: axis is x, y or z", kind)
		case shape.Segments < 0:
			return Style{}, fmt.Errorf("shape %s: segments below 0", kind)
		}
	}
	seen := map[string]bool{}
	for i, c := range style.Cameras {
		if err := checkCamera(c, i, seen); err != nil {
			return Style{}, err
		}
	}
	seen = map[string]bool{}
	for i, l := range style.Layers {
		if err := checkLayer(l, i, seen); err != nil {
			return Style{}, err
		}
	}
	return style, nil
}

// checkName refuses the id and label of the n-th (from 0) camera or layer
// (what), and an id seen before.
func checkName(what, id, label string, n int, seen map[string]bool) error {
	if id == "" {
		return fmt.Errorf(`%s %d: give its "id"`, what, n+1)
	}
	if !idPattern.MatchString(id) {
		return fmt.Errorf(`%s %q: an id is letters, digits, "-", "_" and ".", up to 64`, what, id)
	}
	if label == "" {
		return fmt.Errorf(`%s %q: give its "label"`, what, id)
	}
	if seen[id] {
		return fmt.Errorf(`%s %q: twice`, what, id)
	}
	seen[id] = true
	return nil
}

func checkCamera(c StyleCamera, n int, seen map[string]bool) error {
	if err := checkName("camera", c.ID, c.Label, n, seen); err != nil {
		return err
	}
	if len(c.ID) == 1 && c.ID >= "1" && c.ID <= "9" {
		return fmt.Errorf(`camera %q: 1 to 9 are the bookmarks`, c.ID)
	}
	fail := func(format string, args ...any) error {
		return fmt.Errorf("camera %q: %s", c.ID, fmt.Sprintf(format, args...))
	}
	framed := c.Frame != nil
	if framed == (c.Look != nil || c.From != nil) || (!framed && (c.Look == nil || c.From == nil)) {
		return fail(`give "frame", or "look" and "from"`)
	}
	switch {
	case c.Projection != "" && c.Projection != "perspective" && c.Projection != "orthographic":
		return fail("projection is perspective or orthographic")
	case c.Fov != nil && (*c.Fov <= 0 || *c.Fov >= 180):
		return fail("fov is above 0 and below 180")
	case c.Shows != nil && *c.Shows <= 0:
		return fail("shows is above 0")
	case c.Direction != nil && len(c.Direction) != 3:
		return fail("direction: give 3 numbers")
	}
	if framed && !frameOK(c.Frame) {
		return fail(`frame is "all", {"kinds": [...]} or {"items": [...]}`)
	}
	for _, side := range []struct {
		name string
		raw  json.RawMessage
	}{{"look", c.Look}, {"from", c.From}} {
		if side.raw == nil {
			continue
		}
		if err := checkPlaces(side.raw, side.name == "from"); err != nil {
			return fail("%s: %v", side.name, err)
		}
	}
	return nil
}

// frameOK tells whether a camera's frame is "all", or the props of some
// kinds or of some ids.
func frameOK(raw json.RawMessage) bool {
	var all string
	if json.Unmarshal(raw, &all) == nil {
		return all == "all"
	}
	var props struct {
		Kinds []string `json:"kinds"`
		Items []string `json:"items"`
	}
	return strict(raw, &props) == nil && (props.Kinds == nil) != (props.Items == nil)
}

// checkPlaces refuses a camera's look or from: a place, or a list of at
// least one; inFrom allows a place of the look.
func checkPlaces(raw json.RawMessage, inFrom bool) error {
	var places []json.RawMessage
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) {
		if err := json.Unmarshal(raw, &places); err != nil {
			return err
		}
	} else {
		places = []json.RawMessage{raw}
	}
	if len(places) == 0 {
		return errors.New("give a place or a list of them")
	}
	for _, one := range places {
		var p Place
		if err := strict(one, &p); err != nil {
			return err
		}
		bases := 0
		for _, given := range []bool{p.Point != nil, p.Path != nil, p.Kinds != nil, p.Items != nil, p.Field != "", p.Look} {
			if given {
				bases++
			}
		}
		switch {
		case bases != 1:
			return errors.New("give one of point, path, kinds, items, field and look")
		case p.Look && !inFrom:
			return errors.New(`"look" is for "from" only`)
		case p.Point != nil && len(p.Point) != 3:
			return errors.New("point: give 3 numbers")
		case p.Offset != nil && len(p.Offset) != 3:
			return errors.New("offset: give 3 numbers")
		case p.Ground != nil && p.Up != nil:
			return errors.New(`give "ground" or "up", not both`)
		case p.Path != nil && !alongOK(p.Path):
			return errors.New(`path is metres, "start", "middle", "end" or a field`)
		}
	}
	return nil
}

// alongOK tells whether a place's path is a number of metres or a word: a
// point of the path's own, or a field of the draw list.
func alongOK(raw json.RawMessage) bool {
	var metres float64
	if json.Unmarshal(raw, &metres) == nil {
		return true
	}
	var word string
	return json.Unmarshal(raw, &word) == nil && strings.TrimSpace(word) != ""
}

// layerShapes are how a field layer's items are drawn.
var layerShapes = map[string]bool{"line": true, "band": true, "rectangle": true, "stretch": true, "ring": true}

func checkLayer(l Layer, n int, seen map[string]bool) error {
	if err := checkName("layer", l.ID, l.Label, n, seen); err != nil {
		return err
	}
	shows := 0
	for _, given := range []bool{l.Overlays != "", l.Field != "", l.Kinds != nil, l.Tags != nil, l.All} {
		if given {
			shows++
		}
	}
	switch {
	case shows != 1:
		return fmt.Errorf("layer %q: give one of overlays, field, kinds, tags and all", l.ID)
	case l.Shape != "" && !layerShapes[l.Shape]:
		return fmt.Errorf("layer %q: shape is line, band, rectangle, stretch or ring", l.ID)
	case l.Shape != "" && l.Field == "":
		return fmt.Errorf("layer %q: shape is for a field's items", l.ID)
	}
	return nil
}
