package service

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"

	"github.com/spiffa/spiffa/internal/store"
)

// imageAnchor is a spot on a picture: a point, a rectangle, or a Screenshot
// of the 2D view, on the picture file named Name, whose size in pixels Spiffa
// fills from meta.pixels (checkImageAnchor). Numbers from 0 to 1 are across
// and down the picture, from its top left. View is the 2D view it was
// written in, and Page the compare panel B's version a pin was made in.
type imageAnchor struct {
	Kind       string           `json:"kind"`
	Name       string           `json:"name"`
	Size       []float64        `json:"size"`
	Point      []float64        `json:"point"`
	Rect       []float64        `json:"rect"`
	View       *imageView       `json:"view"`
	Page       *imagePage       `json:"page"`
	Screenshot *imageScreenshot `json:"screenshot"`
}

// imageView is the 2D view a note was written in: the part of the picture
// it showed, its channel, whether it tiled the picture 3 × 3, its compare
// mode with its wipe and onion skin, from 0 to 1, and the role of the file
// it showed, which is the thread's file role.
type imageView struct {
	Role    *string   `json:"role"`
	Rect    []float64 `json:"rect"`
	Channel *string   `json:"channel"`
	Tile    *bool     `json:"tile"`
	Cmp     *string   `json:"cmp"`
	Wipe    *float64  `json:"wipe"`
	Onion   *float64  `json:"onion"`
}

// imagePage is the version of another panel's asset a pin was made on.
type imagePage struct {
	Asset   string `json:"asset"`
	Version int    `json:"version"`
}

// imageScreenshot is a Screenshot of the 2D view: its size in pixels and
// its panels, each a picture file of a version, at its place in it.
type imageScreenshot struct {
	Image  []int        `json:"image"`
	Panels []imagePanel `json:"panels"`
}

// imagePanel is a panel a Screenshot shows: its label, the picture file of
// a version it drew, and its place in the Screenshot, from 0 to 1.
type imagePanel struct {
	Label   string    `json:"label"`
	Asset   string    `json:"asset"`
	Version int       `json:"version"`
	Role    string    `json:"role"`
	Name    string    `json:"name"`
	Rect    []float64 `json:"rect"`
}

var (
	// imageChannels are the channels a 2D view shows.
	imageChannels = []string{"rgb", "r", "g", "b", "a"}
	// imageCompares are the 2D view's compare modes (ui-spec 29): off is
	// side by side.
	imageCompares = []string{"off", "wipe", "flip", "onion", "diff"}
)

// edge is how far a sum of fractions may pass 1 by rounding.
const edge = 1e-9

// checkImageAnchor checks the anchor of a new thread on a picture of
// version v, the file of the thread's role fileRole ("" for any) named by
// the anchor, and returns it to store, with the picture's size in pixels
// from its meta (pictureOf) as size: one the caller sent is dropped, and a
// picture Spiffa cannot read has none. None passes, for a general comment.
// Any other anchor must be an image anchor's shape, with no field Spiffa
// does not know at any level, on a picture of v; a refusal is a
// store.ErrInvalid that names the field.
func (s *Service) checkImageAnchor(ctx context.Context, v store.Version, fileRole string, anchor json.RawMessage) (json.RawMessage, error) {
	if noAnchor(anchor) {
		return anchor, nil
	}
	a, err := parseImageAnchor(anchor)
	if err != nil {
		return nil, err
	}
	if a.View != nil && a.View.Role != nil && fileRole != "" && *a.View.Role != fileRole {
		return nil, invalidf("image anchor: view.role: %s is not the thread's file role, %s", *a.View.Role, fileRole)
	}
	list, err := s.st.Files(ctx, v.ID)
	if err != nil {
		return nil, err
	}
	f, err := fileOf(list, v, fileRole, a.Name, "image anchor")
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(f.MIME, "image/") {
		return nil, invalidf("image anchor: name: %s is not a picture (%s)", f.Name, f.MIME)
	}
	var size []int
	if namesPicture(f) {
		_, w, h, err := s.pictureOf(ctx, f)
		switch {
		case err == nil:
			size = []int{w, h}
		case !errors.Is(err, store.ErrInvalid):
			return nil, err
		}
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(anchor, &fields); err != nil {
		return nil, err
	}
	delete(fields, "size")
	if size != nil {
		if fields["size"], err = json.Marshal(size); err != nil {
			return nil, err
		}
	}
	return json.Marshal(fields)
}

// fileOf is the file of list, version v's, named name of the role (any
// role for ""), which a note of what is on it: refused, naming it, when v
// has none, or more than one of that name in any role.
func fileOf(list []store.File, v store.Version, role, name, what string) (store.File, error) {
	var found []store.File
	for _, f := range list {
		if f.Name == name && (role == "" || f.Role == role) {
			found = append(found, f)
		}
	}
	switch {
	case len(found) == 0 && role != "":
		return store.File{}, invalidf("%s: name: v%d has no %s file named %s", what, v.Number, role, name)
	case len(found) == 0:
		return store.File{}, invalidf("%s: name: v%d has no file named %s", what, v.Number, name)
	case len(found) > 1:
		return store.File{}, invalidf("%s: v%d has %d files named %s: give the thread's file role", what, v.Number, len(found), name)
	}
	return found[0], nil
}

// parseImageAnchor is an image anchor that has its shape (checkImageAnchor);
// any other is a store.ErrInvalid that names the field.
func parseImageAnchor(anchor json.RawMessage) (imageAnchor, error) {
	var head struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(anchor, &head); err != nil {
		return imageAnchor{}, invalidf("image anchor: %s", strings.TrimPrefix(err.Error(), "json: "))
	}
	if head.Kind != "image" {
		return imageAnchor{}, invalidf(`image anchor: kind %q: a note on a picture is {"kind": "image", "name": …, "point" or "rect": …}`, head.Kind)
	}
	var a imageAnchor
	dec := json.NewDecoder(bytes.NewReader(anchor))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return imageAnchor{}, invalidf("image anchor: %s", strings.TrimPrefix(err.Error(), "json: "))
	}
	if strings.TrimSpace(a.Name) == "" {
		return imageAnchor{}, invalidf("image anchor: name: give the picture file's name")
	}
	spots := 0
	for _, given := range []bool{a.Point != nil, a.Rect != nil, a.Screenshot != nil} {
		if given {
			spots++
		}
	}
	if spots != 1 {
		return imageAnchor{}, invalidf("image anchor: give exactly one of point, rect and screenshot")
	}
	if err := cmp.Or(checkPoint("point", a.Point), checkRect("rect", a.Rect)); err != nil {
		return imageAnchor{}, err
	}
	if a.View != nil {
		if err := a.View.check(); err != nil {
			return imageAnchor{}, err
		}
	}
	if a.Page != nil && (strings.TrimSpace(a.Page.Asset) == "" || a.Page.Version < 1) {
		return imageAnchor{}, invalidf("image anchor: page: give the panel's asset and its version (from 1)")
	}
	if a.Screenshot != nil {
		if err := a.Screenshot.check(); err != nil {
			return imageAnchor{}, err
		}
	}
	return a, nil
}

// check refuses a view that is not a 2D view's shape.
func (v imageView) check() error {
	if v.Role != nil && !store.ValidRole(*v.Role) {
		return invalidf("image anchor: view.role: %q is no file role", *v.Role)
	}
	if v.Rect == nil {
		return invalidf("image anchor: view.rect: give the part of the picture the view showed, [x, y, w, h]")
	}
	if err := checkRect("view.rect", v.Rect); err != nil {
		return err
	}
	if v.Channel == nil || !slices.Contains(imageChannels, *v.Channel) {
		return invalidf("image anchor: view.channel: give one of %s", strings.Join(imageChannels, ", "))
	}
	if v.Tile == nil {
		return invalidf("image anchor: view.tile: give true or false")
	}
	if v.Cmp != nil && !slices.Contains(imageCompares, *v.Cmp) {
		return invalidf("image anchor: view.cmp: give one of %s", strings.Join(imageCompares, ", "))
	}
	for field, f := range map[string]*float64{"view.wipe": v.Wipe, "view.onion": v.Onion} {
		if f != nil && !unit(*f) {
			return invalidf("image anchor: %s: give a number from 0 to 1", field)
		}
	}
	return nil
}

// check refuses a Screenshot that is not a 2D Screenshot's shape.
func (sh imageScreenshot) check() error {
	if len(sh.Image) != 2 || sh.Image[0] < 1 || sh.Image[1] < 1 {
		return invalidf("image anchor: screenshot.image: give its size in pixels, [w, h]")
	}
	if len(sh.Panels) == 0 {
		return invalidf("image anchor: screenshot.panels: give the panels it shows")
	}
	for i, p := range sh.Panels {
		if strings.TrimSpace(p.Label) == "" || strings.TrimSpace(p.Asset) == "" || p.Version < 1 || !store.ValidRole(p.Role) || strings.TrimSpace(p.Name) == "" {
			return invalidf("image anchor: screenshot.panels[%d]: give its label, asset, version (from 1), role, name and rect", i)
		}
		if p.Rect == nil {
			return invalidf("image anchor: screenshot.panels[%d].rect: give its place in the screenshot, [x, y, w, h]", i)
		}
		if err := checkRect("screenshot.panels.rect", p.Rect); err != nil {
			return err
		}
	}
	return nil
}

// unit tells whether f is a number from 0 to 1, and notUnit whether not.
func unit(f float64) bool {
	return !math.IsNaN(f) && f >= 0 && f <= 1
}

func notUnit(f float64) bool { return !unit(f) }

// checkPoint refuses a point that is not [x, y], each from 0 to 1; none
// passes.
func checkPoint(field string, p []float64) error {
	if p != nil && (len(p) != 2 || !unit(p[0]) || !unit(p[1])) {
		return invalidf("image anchor: %s: give [x, y], each from 0 to 1", field)
	}
	return nil
}

// checkRect refuses a rectangle that is not [x, y, w, h] inside the
// picture, each from 0 to 1, w and h above 0; none passes.
func checkRect(field string, r []float64) error {
	if r == nil {
		return nil
	}
	if len(r) != 4 || slices.ContainsFunc(r, notUnit) || r[2] <= 0 || r[3] <= 0 || r[0]+r[2] > 1+edge || r[1]+r[3] > 1+edge {
		return invalidf("image anchor: %s: give [x, y, w, h] inside the picture, each from 0 to 1, w and h above 0", field)
	}
	return nil
}

// imageNoteKind is the kind of note an image anchor is, as its draft key
// names it (noteKind): screenshot, rectangle or pin; "" for an anchor that
// is none of them.
func imageNoteKind(anchor json.RawMessage) string {
	var a imageAnchor
	switch {
	case json.Unmarshal(anchor, &a) != nil:
		return ""
	case a.Screenshot != nil:
		return "screenshot"
	case a.Rect != nil:
		return "rectangle"
	case a.Point != nil:
		return "pin"
	}
	return ""
}
