package scene

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Anchor is a scene thread's anchor: where on the scene a note is, in world
// metres, with the prop nearest it and, on a scene with a path, its place
// relative to the path. ParseAnchor checks it; Words and Reanchor take only
// an anchor ParseAnchor accepted.
type Anchor struct {
	Kind string `json:"kind"`
	// Shape is point, span, area, adjust or screenshot.
	Shape string `json:"shape"`
	// Point is [x, y, z]; a point and an adjust have one, a screenshot none.
	Point  []float64 `json:"point,omitempty"`
	Normal []float64 `json:"normal,omitempty"`
	Target *Target   `json:"target,omitempty"`
	// Near is the prop nearest the point, if one is within NearProp.
	Near *Near `json:"near,omitempty"`
	// Path is the point's place relative to the path, on a scene with one.
	Path *PathPlace `json:"path,omitempty"`
	Span *Span      `json:"span,omitempty"`
	// Area is a polygon of [x, z] corners on the ground.
	Area       [][]float64 `json:"area,omitempty"`
	Adjust     *Adjust     `json:"adjust,omitempty"`
	Camera     *Camera     `json:"camera,omitempty"`
	View       *View       `json:"view,omitempty"`
	Page       *Page       `json:"page,omitempty"`
	Screenshot *Screenshot `json:"screenshot,omitempty"`
}

// Target is what the note was put on: ground, path, water, or a prop's
// kind with its id.
type Target struct {
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
}

// Span is a stretch of the path from one distance along it to a farther
// one, on its left, its right or both sides.
type Span struct {
	From float64 `json:"from"`
	To   float64 `json:"to"`
	Side string  `json:"side"`
}

// Adjust moves and turns the prop with the id. Move is [dx, dy, dz] in
// metres: on a note with a path place, in the path's frame at the prop (x
// across the path to its left, y up, z along it toward its end; on a path
// along +z the scene's own axes), so it keeps its meaning when the path
// moves; without one, in the scene's axes. Yaw is in degrees.
type Adjust struct {
	ID   string    `json:"id"`
	Move []float64 `json:"move,omitempty"`
	Yaw  *float64  `json:"yaw,omitempty"`
}

// Camera is the view the note was made from, as the viewer's camera rig
// gives it, with the name of a named camera when one was on. An
// orthographic camera has the height it shows instead of a field of view.
type Camera struct {
	Name       string    `json:"name,omitempty"`
	Projection string    `json:"projection"`
	Position   []float64 `json:"position"`
	Target     []float64 `json:"target"`
	Fov        *float64  `json:"fov,omitempty"`
	Height     *float64  `json:"height,omitempty"`
}

// View is the draw list the note was made on (its file role), the mode, and
// the panel's size in CSS pixels, [width, height], which a Screenshot's pins
// and a note's marks on the screen are measured in.
type View struct {
	Role string    `json:"role,omitempty"`
	Mode string    `json:"mode,omitempty"`
	Size []float64 `json:"size,omitempty"`
}

// Page is the asset and version of the page a note was made on in a
// compare panel, when that is not the thread's own.
type Page struct {
	Asset   string `json:"asset"`
	Version int    `json:"version"`
}

// Screenshot is a marked picture of the view; its pins are in the comment's
// data.
type Screenshot struct {
	// Image is [width, height] in pixels.
	Image  []float64 `json:"image"`
	Panels []Panel   `json:"panels"`
}

// Panel is one panel of a screenshot.
type Panel struct {
	Label   string `json:"label"`
	Asset   string `json:"asset"`
	Version int    `json:"version"`
	Role    string `json:"role"`
}

// ParseAnchor reads and checks a scene anchor. It refuses a key it does not
// know at any level, a number JSON cannot hold, and a shape without what it
// needs: a point and an adjust need a point, and a path place, where one is
// given, its along, side and fromEdge; a near its prop's id and kind; a
// span needs from below to; an area
// at least 3 corners; an adjust its prop's id and a move or a yaw; a
// screenshot a camera and its picture, and no point. An orthographic camera
// needs its height. Its error is the reason, for the caller to show.
func ParseAnchor(raw json.RawMessage) (Anchor, error) {
	var a Anchor
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return Anchor{}, fmt.Errorf("scene anchor: %s", strings.TrimPrefix(err.Error(), "json: "))
	}
	// Decode reads one value; anything after it, even a stray bracket, is
	// not an anchor
	if _, err := dec.Token(); err != io.EOF {
		return Anchor{}, errors.New("scene anchor: something follows the anchor")
	}
	if err := check(a, raw); err != nil {
		return Anchor{}, fmt.Errorf("scene anchor: %w", err)
	}
	return a, nil
}

// shapeNeeds are the keys each shape must have.
var shapeNeeds = map[string][]string{
	"point":      {"point"},
	"span":       {"span"},
	"area":       {"area"},
	"adjust":     {"point", "adjust"},
	"screenshot": {"camera", "screenshot"},
}

// check refuses the anchor a, decoded from raw, when it breaks a rule of
// ParseAnchor's.
func check(a Anchor, raw json.RawMessage) error {
	if a.Kind != "scene" {
		return fmt.Errorf(`kind must be "scene", not %q`, a.Kind)
	}
	need, ok := shapeNeeds[a.Shape]
	if !ok {
		return fmt.Errorf("shape must be point, span, area, adjust or screenshot, not %q", a.Shape)
	}
	has := map[string]bool{
		"point": a.Point != nil, "span": a.Span != nil, "area": a.Area != nil,
		"adjust": a.Adjust != nil, "camera": a.Camera != nil, "screenshot": a.Screenshot != nil,
	}
	for _, key := range need {
		if !has[key] {
			return fmt.Errorf("shape %q needs %q", a.Shape, key)
		}
	}
	if a.Shape == "screenshot" && a.Point != nil {
		return errors.New(`shape "screenshot" takes no "point"`)
	}
	if a.Shape == "area" && len(a.Area) < 3 {
		return fmt.Errorf("an area needs at least 3 corners, has %d", len(a.Area))
	}
	for _, c := range []struct {
		name   string
		values []float64
		n      int
	}{{"point", a.Point, 3}, {"normal", a.Normal, 3}} {
		if c.values != nil && len(c.values) != c.n {
			return fmt.Errorf("%s: want %d numbers, have %d", c.name, c.n, len(c.values))
		}
	}
	for i, corner := range a.Area {
		if len(corner) != 2 {
			return fmt.Errorf("area corner %d: want 2 numbers (x, z), have %d", i+1, len(corner))
		}
	}
	if t := a.Target; t != nil && t.Kind == "" {
		return errors.New(`target needs its "kind"`)
	}
	// keys whose zero value is a value of its own: they must be given
	var given struct {
		Path *struct {
			Along    *float64 `json:"along"`
			FromEdge *float64 `json:"fromEdge"`
		} `json:"path"`
		Span *struct {
			From *float64 `json:"from"`
			To   *float64 `json:"to"`
		} `json:"span"`
	}
	if err := json.Unmarshal(raw, &given); err != nil {
		return errors.New(strings.TrimPrefix(err.Error(), "json: "))
	}
	if p := a.Path; p != nil {
		if a.Point == nil {
			return errors.New(`"path" is the place of a "point": give the point`)
		}
		if given.Path == nil || given.Path.Along == nil || given.Path.FromEdge == nil {
			return errors.New(`path needs "along" and "fromEdge"`)
		}
		if p.Side != "left" && p.Side != "right" {
			return fmt.Errorf(`path: side must be "left" or "right", not %q`, p.Side)
		}
	}
	if n := a.Near; n != nil && (n.ID == "" || n.Kind == "" || n.Distance < 0) {
		return errors.New(`near needs the prop's "id", its "kind" and a "distance" of 0 or more`)
	}
	if s := a.Span; s != nil {
		if given.Span == nil || given.Span.From == nil || given.Span.To == nil {
			return errors.New(`span needs "from" and "to"`)
		}
		if s.From >= s.To {
			return fmt.Errorf(`span: "from" must be below "to", have %v and %v`, s.From, s.To)
		}
		if s.Side != "left" && s.Side != "right" && s.Side != "both" {
			return fmt.Errorf(`span: side must be "left", "right" or "both", not %q`, s.Side)
		}
	}
	if j := a.Adjust; j != nil {
		if j.ID == "" {
			return errors.New(`adjust needs the prop's "id"`)
		}
		if j.Move == nil && j.Yaw == nil {
			return errors.New(`adjust needs "move" or "yaw"`)
		}
		if j.Move != nil && len(j.Move) != 3 {
			return fmt.Errorf("adjust: move: want 3 numbers, have %d", len(j.Move))
		}
	}
	if c := a.Camera; c != nil {
		if c.Projection != "perspective" && c.Projection != "orthographic" {
			return fmt.Errorf(`camera: projection must be "perspective" or "orthographic", not %q`, c.Projection)
		}
		if len(c.Position) != 3 || len(c.Target) != 3 {
			return errors.New(`camera: "position" and "target" must be 3 numbers each`)
		}
		if c.Projection == "orthographic" && c.Height == nil {
			return errors.New(`camera: an orthographic camera needs its "height"`)
		}
	}
	if v := a.View; v != nil && v.Mode != "" && v.Mode != "map" && v.Mode != "3d" {
		return fmt.Errorf(`view: mode must be "map" or "3d", not %q`, v.Mode)
	}
	if v := a.View; v != nil && v.Size != nil && (len(v.Size) != 2 || v.Size[0] <= 0 || v.Size[1] <= 0) {
		return errors.New("view: size must be the width and height, each above 0")
	}
	if p := a.Page; p != nil && (p.Asset == "" || p.Version < 1) {
		return errors.New(`page needs its "asset" and "version"`)
	}
	if s := a.Screenshot; s != nil && len(s.Image) != 2 {
		return fmt.Errorf("screenshot: image: want 2 numbers (width, height), have %d", len(s.Image))
	}
	return nil
}
