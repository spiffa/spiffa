package modelanchor

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Words is a model note's spot in words, as the CLI and MCP show it: a pin
// on its node's surface at its point in Blender's axes, a Screenshot with
// its pins from data, or an Adjust; the pose it was written at (poseWords);
// and the side of the model the camera looks from; or the camera alone.
// False when a has none of them, or one without what its words need.
func Words(a Anchor, data json.RawMessage) (string, bool) {
	if (a.Pin == nil && a.Camera == nil && a.Screenshot == nil && a.Adjust == nil) || (a.Pin != nil && len(a.Pin.Point) != 3) {
		return "", false
	}
	camera := ""
	if a.Camera != nil {
		side, ok := a.Camera.side()
		if !ok {
			return "", false
		}
		camera = "camera " + side
	}
	var after []string // the pose's and the camera's words, those it has
	if a.Pose != nil {
		after = append(after, poseWords(*a.Pose))
	}
	if camera != "" {
		after = append(after, camera)
	}
	if a.Screenshot != nil {
		return screenshotWords(a.Screenshot.Image, data, after)
	}
	if a.Adjust != nil {
		return adjustWords(*a.Adjust, after)
	}
	var parts []string
	if a.Pin != nil {
		parts = append(parts, fmt.Sprintf("surface: %s at %s Blender", nodeName(a.Pin.Node), blender(a.Pin.Point)))
	}
	return strings.Join(append(parts, after...), ", "), true
}

// poseWords is a pose in words: its clip and its time in seconds, to the
// millisecond, and, when it sets shapes by hand, that it does, beside the
// look's rules or in their place.
func poseWords(p Pose) string {
	var time float64
	if p.Time != nil {
		time = *p.Time
	}
	words := fmt.Sprintf("pose %s %s s", p.Clip, fixed(time, 3))
	switch {
	case len(p.Morphs) == 0:
	case p.Shapes == "rules":
		words += " (the look's rules, other shapes set by hand)"
	default:
		words += " (shapes set by hand)"
	}
	return words
}

// screenshotWords is a Screenshot in words: its picture's size, then its
// pins from its comment's data, each by its number on its node at its point
// in Blender's axes, or off the model, then the words after them (the
// pose's and the camera's).
func screenshotWords(image []float64, data json.RawMessage, after []string) (string, bool) {
	if len(image) != 2 {
		return "", false
	}
	words := fmt.Sprintf("screenshot %s×%s", strconv.FormatFloat(image[0], 'f', -1, 64), strconv.FormatFloat(image[1], 'f', -1, 64))
	if marks := ParseMarks(data); len(marks.Pins) > 0 {
		pins := make([]string, len(marks.Pins))
		for i, p := range marks.Pins {
			parts := []string{strconv.Itoa(cmp.Or(p.N, i+1))}
			switch {
			case p.Pin == nil:
				parts = append(parts, "off the model")
			case p.Pin.Node != "":
				parts = append(parts, nodeName(p.Pin.Node))
			}
			if p.Pin != nil && len(p.Pin.Point) == 3 {
				parts = append(parts, blender(p.Pin.Point))
			}
			pins[i] = strings.Join(parts, " ")
		}
		noun := "pins"
		if len(pins) == 1 {
			noun = "pin"
		}
		words += fmt.Sprintf(", %d %s: %s", len(pins), noun, strings.Join(pins, ", "))
	}
	return strings.Join(append([]string{words}, after...), "; "), true
}

// adjustWords is an Adjust in words: each part it changes, by name, with
// its move in centimetres and its turn in degrees, in Blender's axes, to a
// tenth, and its size; whether the partners mirror; then the words after
// them (the pose's and the camera's).
func adjustWords(a Adjust, after []string) (string, bool) {
	var parts []string
	for _, name := range slices.Sorted(maps.Keys(a.Parts)) {
		p := a.Parts[name]
		if len(p.TBlender) != 3 || len(p.EulerBlender) != 3 {
			return "", false
		}
		var scale float64
		if p.Scale != nil {
			scale = *p.Scale
		}
		t, e := p.TBlender, p.EulerBlender
		parts = append(parts, fmt.Sprintf("%s move (%s, %s, %s) cm, turn (%s, %s, %s)° Blender, size %s", name,
			fixed(t[0]*100, 1), fixed(t[1]*100, 1), fixed(t[2]*100, 1), fixed(e[0], 1), fixed(e[1], 1), fixed(e[2], 1), fixed(scale, 2)))
	}
	mirror := "mirror off"
	if a.Mirror != nil && *a.Mirror {
		mirror = "mirror on"
	}
	return "adjust: " + strings.Join(append(append(parts, mirror), after...), "; "), true
}

// Apply is what an Adjust asks an agent to apply in Blender: each part's
// move (t_blender, in metres), turn (q_blender, a quaternion x, y, z, w)
// and size (scale, 1 when it has none), about its pivot (pivot_blender),
// all in Blender's axes, by part name, or for a part without one of those
// fields, which it misses; and whether the change mirrors, each partner
// listed with its own. "" for an Adjust of no part.
func (a Adjust) Apply() string {
	if len(a.Parts) == 0 {
		return ""
	}
	numbers := func(v []float64, digits int) string {
		out := make([]string, len(v))
		for i, f := range v {
			out[i] = fixed(f, digits)
		}
		return "(" + strings.Join(out, ", ") + ")"
	}
	mirror := "mirror off"
	if a.Mirror != nil && *a.Mirror {
		mirror = "mirror on"
	}
	lines := []string{"Apply in Blender's axes, each part about its pivot_blender (metres; q_blender is x, y, z, w); " + mirror + ":"}
	for _, name := range slices.Sorted(maps.Keys(a.Parts)) {
		p := a.Parts[name]
		var missing []string
		for _, field := range []struct {
			name   string
			values []float64
			count  int
		}{{"t_blender", p.TBlender, 3}, {"q_blender", p.QBlender, 4}, {"pivot_blender", p.PivotBlender, 3}} {
			if len(field.values) != field.count {
				missing = append(missing, field.name)
			}
		}
		if len(missing) > 0 {
			lines = append(lines, fmt.Sprintf("- %s: missing %s: nothing to apply", name, strings.Join(missing, ", ")))
			continue
		}
		scale := "1"
		if p.Scale != nil {
			scale = fixed(*p.Scale, 3)
		}
		lines = append(lines, fmt.Sprintf("- %s: t_blender %s, q_blender %s, scale %s, pivot_blender %s", name,
			numbers(p.TBlender, 4), numbers(p.QBlender, 6), scale, numbers(p.PivotBlender, 4)))
	}
	return strings.Join(lines, "\n")
}

// nodeName is a node path's last segment, the node's own name.
func nodeName(path string) string {
	return path[strings.LastIndex(path, "/")+1:]
}

// blender is a point in glTF's axes in Blender's (toBlender), to 3
// decimals.
func blender(p []float64) string {
	b := toBlender(p)
	return fmt.Sprintf("(%s, %s, %s)", fixed(b[0], 3), fixed(b[1], 3), fixed(b[2], 3))
}

// fixed is a number to digits decimals, never -0.
func fixed(f float64, digits int) string {
	scale := math.Pow(10, float64(digits))
	return strconv.FormatFloat(math.Round(f*scale)/scale+0, 'f', digits, 64)
}

// side is the side of the model the camera looks from: top or below when
// it looks down or up steeply, else front, front-3/4, side, back-3/4 or
// back, of the model's left or right; and (ortho) for an orthographic one.
func (c Camera) side() (string, bool) {
	if len(c.Position) != 3 || len(c.Target) != 3 {
		return "", false
	}
	x, y, z := c.Position[0]-c.Target[0], c.Position[1]-c.Target[1], c.Position[2]-c.Target[2]
	degrees := func(rad float64) float64 { return rad * 180 / math.Pi }
	var side string
	switch elevation := degrees(math.Atan2(y, math.Hypot(x, z))); {
	case elevation > 60:
		side = "top"
	case elevation < -60:
		side = "below"
	default:
		azimuth := degrees(math.Atan2(x, z))
		switch abs := math.Abs(azimuth); {
		case abs <= 22.5:
			side = "front"
		case abs <= 67.5:
			side = "front-3/4"
		case abs <= 112.5:
			side = "side"
		case abs <= 157.5:
			side = "back-3/4"
		default:
			side = "back"
		}
		if side != "front" && side != "back" {
			if azimuth > 0 {
				side += " left"
			} else {
				side += " right"
			}
		}
	}
	if c.Projection == "orthographic" {
		side += " (ortho)"
	}
	return side, true
}
