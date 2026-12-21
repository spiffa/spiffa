package media

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
)

// VideoAnchor is a note's spot on a video: its frames, first and last,
// counted from 0 on the review timeline at Rate (the proxy's constant
// rate), with a point, a rectangle or a Screenshot of the frame at most,
// on the file of the thread's role named Name (required when the role
// holds more than one file). Point and Rect are 0–1 across and down the
// displayed frame, from its top left; Page is the compare panel's version
// a pin was made in.
type VideoAnchor struct {
	Kind       string    `json:"kind"`
	Name       string    `json:"name,omitempty"`
	Frames     []int     `json:"frames"`
	Rate       *Rate     `json:"rate"`
	Point      []float64 `json:"point,omitempty"`
	Rect       []float64 `json:"rect,omitempty"`
	Screenshot *Shot     `json:"screenshot,omitempty"`
	Page       *Page     `json:"page,omitempty"`
}

// AudioAnchor is a note's spot on a sound: a moment, or a range up to
// End, in seconds, and a band from Low to High in Hz, both or neither,
// with a Screenshot of the view at most, on the file of the thread's role
// named Name (required when the role holds more than one file).
type AudioAnchor struct {
	Kind       string   `json:"kind"`
	Name       string   `json:"name,omitempty"`
	Start      *float64 `json:"start"`
	End        *float64 `json:"end,omitempty"`
	Low        *float64 `json:"low,omitempty"`
	High       *float64 `json:"high,omitempty"`
	Screenshot *Shot    `json:"screenshot,omitempty"`
	Page       *Page    `json:"page,omitempty"`
}

// Shot is a Screenshot of a viewer: its size in pixels, [w, h], and its
// panels, each a file of a version at its place in it.
type Shot struct {
	Image  []int   `json:"image"`
	Panels []Panel `json:"panels"`
}

// Panel is a panel a Screenshot shows: its label, the file of a version it
// drew, by its role and name, and its place in the Screenshot, [x, y, w,
// h] from 0 to 1.
type Panel struct {
	Label   string    `json:"label"`
	Asset   string    `json:"asset"`
	Version int       `json:"version"`
	Role    string    `json:"role"`
	Name    string    `json:"name"`
	Rect    []float64 `json:"rect"`
}

// Page is the version of another panel's asset a pin was made on.
type Page struct {
	Asset   string `json:"asset"`
	Version int    `json:"version"`
}

// errNoFrames refuses a video anchor that does not count frames, such as
// one with the older start in seconds.
var errNoFrames = errors.New("a video anchor counts frames: frames [first, last] and rate [num, den]")

// ParseVideoAnchor is raw as a video anchor, which has its shape: frames
// [first, last] from 0, last not before first, a rate of frames in
// seconds, both above 0, and at most one of a point, a rectangle inside the
// frame and a Screenshot; a field it does not have, at any level, is
// refused. A refusal names the field.
func ParseVideoAnchor(raw json.RawMessage) (VideoAnchor, error) {
	var a VideoAnchor
	if err := strictDecode(raw, "video", &a); err != nil {
		var given struct {
			Frames, Rate json.RawMessage
		}
		if json.Unmarshal(raw, &given) == nil && (given.Frames == nil || given.Rate == nil) && !errors.Is(err, errKind) {
			return VideoAnchor{}, errNoFrames
		}
		return VideoAnchor{}, err
	}
	switch {
	case a.Frames == nil || a.Rate == nil:
		return VideoAnchor{}, errNoFrames
	case len(a.Frames) != 2 || a.Frames[0] < 0 || a.Frames[1] < a.Frames[0]:
		return VideoAnchor{}, refusef("video", "frames", "give [first, last], from 0, last not before first")
	case a.Rate.Num <= 0 || a.Rate.Den <= 0:
		return VideoAnchor{}, refusef("video", "rate", "give [num, den], frames in seconds, both above 0")
	case count(a.Point != nil, a.Rect != nil, a.Screenshot != nil) > 1:
		return VideoAnchor{}, refusef("video", "point", "give at most one of point, rect and screenshot")
	}
	if err := checkPoint("video", "point", a.Point); err != nil {
		return VideoAnchor{}, err
	}
	if err := checkRect("video", "rect", a.Rect); err != nil {
		return VideoAnchor{}, err
	}
	return a, checkShotAndPage("video", a.Screenshot, a.Page)
}

// ParseAudioAnchor is raw as an audio anchor, which has its shape: a start
// from 0, an end after it, and a band of both bounds, from 0, low under
// high, or neither; a field it does not have, at any level, is refused. A
// refusal names the field.
func ParseAudioAnchor(raw json.RawMessage) (AudioAnchor, error) {
	var a AudioAnchor
	if err := strictDecode(raw, "audio", &a); err != nil {
		return AudioAnchor{}, err
	}
	switch {
	case a.Start == nil || *a.Start < 0:
		return AudioAnchor{}, refusef("audio", "start", "give its time in seconds, from 0")
	case a.End != nil && *a.End <= *a.Start:
		return AudioAnchor{}, refusef("audio", "end", "give a time after start, or none for a moment")
	case (a.Low == nil) != (a.High == nil):
		return AudioAnchor{}, refusef("audio", "low", "give a band's low and high, both or neither")
	case a.Low != nil && (*a.Low < 0 || *a.Low >= *a.High):
		return AudioAnchor{}, refusef("audio", "low", "give a band from 0 Hz, low under high")
	}
	return a, checkShotAndPage("audio", a.Screenshot, a.Page)
}

// errKind refuses an anchor of another kind.
var errKind = errors.New("another kind")

// strictDecode reads raw, an anchor of kind, into a, refusing another kind
// and any field a does not have.
func strictDecode(raw json.RawMessage, kind string, a any) error {
	var head struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return refusef(kind, "anchor", "%s", strings.TrimPrefix(err.Error(), "json: "))
	}
	if head.Kind != kind {
		return fmt.Errorf("%s anchor: kind %q: give %q: %w", kind, head.Kind, kind, errKind)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(a); err != nil {
		return refusef(kind, "anchor", "%s", strings.TrimPrefix(err.Error(), "json: "))
	}
	return nil
}

// checkShotAndPage refuses a Screenshot or a page that is not its shape;
// none passes.
func checkShotAndPage(kind string, sh *Shot, page *Page) error {
	if page != nil && (strings.TrimSpace(page.Asset) == "" || page.Version < 1) {
		return refusef(kind, "page", "give the panel's asset and its version (from 1)")
	}
	if sh == nil {
		return nil
	}
	if len(sh.Image) != 2 || sh.Image[0] < 1 || sh.Image[1] < 1 {
		return refusef(kind, "screenshot.image", "give its size in pixels, [w, h]")
	}
	if len(sh.Panels) == 0 {
		return refusef(kind, "screenshot.panels", "give the panels it shows")
	}
	for i, p := range sh.Panels {
		if blank(p.Label) || blank(p.Asset) || p.Version < 1 || blank(p.Role) || blank(p.Name) || p.Rect == nil {
			return refusef(kind, fmt.Sprintf("screenshot.panels[%d]", i), "give its label, asset, version (from 1), role, name and rect")
		}
		if err := checkRect(kind, fmt.Sprintf("screenshot.panels[%d].rect", i), p.Rect); err != nil {
			return err
		}
	}
	return nil
}

// checkPoint refuses a point that is not [x, y], each from 0 to 1; none
// passes.
func checkPoint(kind, field string, p []float64) error {
	if p != nil && (len(p) != 2 || !unit(p[0]) || !unit(p[1])) {
		return refusef(kind, field, "give [x, y], each from 0 to 1")
	}
	return nil
}

// edge is how far a sum of fractions may pass 1 by rounding.
const edge = 1e-9

// checkRect refuses a rectangle that is not [x, y, w, h] inside the frame,
// each from 0 to 1, w and h above 0; none passes.
func checkRect(kind, field string, r []float64) error {
	if r == nil {
		return nil
	}
	if len(r) != 4 || slices.ContainsFunc(r, func(f float64) bool { return !unit(f) }) || r[2] <= 0 || r[3] <= 0 ||
		r[0]+r[2] > 1+edge || r[1]+r[3] > 1+edge {
		return refusef(kind, field, "give [x, y, w, h] inside the frame, each from 0 to 1, w and h above 0")
	}
	return nil
}

// Zone is a part of a video's frame the project's UI covers, which the
// video viewer's Guides draw: its name and its edges, 0–1 down and across
// the frame from its top left.
type Zone struct {
	Name   string  `json:"name"`
	Top    float64 `json:"top"`
	Bottom float64 `json:"bottom"`
	Left   float64 `json:"left"`
	Right  float64 `json:"right"`
}

// UIZones are the UI zones of a file's meta, its uiZones, each named, with
// every edge from 0 to 1, top above bottom and left of right; none for
// meta without them. A refusal names the zone and the field.
func UIZones(meta json.RawMessage) ([]Zone, error) {
	var of struct {
		UIZones json.RawMessage `json:"uiZones"`
	}
	if len(meta) == 0 || json.Unmarshal(meta, &of) != nil || of.UIZones == nil || string(of.UIZones) == "null" {
		return nil, nil
	}
	var given []struct {
		Name                     *string
		Top, Bottom, Left, Right *float64
	}
	dec := json.NewDecoder(bytes.NewReader(of.UIZones))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&given); err != nil {
		return nil, fmt.Errorf("meta.uiZones: give [{name, top, bottom, left, right}]: %s", strings.TrimPrefix(err.Error(), "json: "))
	}
	zones := make([]Zone, len(given))
	for i, z := range given {
		at := fmt.Sprintf("meta.uiZones[%d]", i)
		if z.Name == nil || blank(*z.Name) {
			return nil, fmt.Errorf("%s: name: give the zone's name", at)
		}
		at += " (" + *z.Name + ")"
		for field, f := range map[string]*float64{"top": z.Top, "bottom": z.Bottom, "left": z.Left, "right": z.Right} {
			if f == nil || !unit(*f) {
				return nil, fmt.Errorf("%s: %s: give a number from 0 to 1", at, field)
			}
		}
		switch {
		case *z.Top >= *z.Bottom:
			return nil, fmt.Errorf("%s: top: give a top above its bottom, top < bottom", at)
		case *z.Left >= *z.Right:
			return nil, fmt.Errorf("%s: left: give a left edge left of its right, left < right", at)
		}
		zones[i] = Zone{Name: *z.Name, Top: *z.Top, Bottom: *z.Bottom, Left: *z.Left, Right: *z.Right}
	}
	return zones, nil
}

// refusef is a refusal of a kind's anchor that names the field.
func refusef(kind, field, format string, args ...any) error {
	return fmt.Errorf("%s anchor: %s: %s", kind, field, fmt.Sprintf(format, args...))
}

// unit tells whether f is a number from 0 to 1.
func unit(f float64) bool {
	return !math.IsNaN(f) && f >= 0 && f <= 1
}

// blank tells whether s holds nothing but spaces.
func blank(s string) bool { return strings.TrimSpace(s) == "" }

// count is how many of given are true.
func count(given ...bool) int {
	n := 0
	for _, g := range given {
		if g {
			n++
		}
	}
	return n
}
