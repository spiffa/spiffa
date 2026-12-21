package scene

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Words is where a scene note is, in words, as the CLI and MCP show a
// thread's spot, on the draw list of fileRole (such as scene:7). It needs
// no draw list, so it reads the same when the version's file is missing:
//   - point: its point, its place along the path where it has one, what it
//     is on and the prop nearest it;
//   - span: how far along the path the stretch is, and its side;
//   - area: its corners, their middle and the area on the ground;
//   - adjust: the prop, where it is, and its move (relative to the path
//     where the note has a path place, else in the scene's axes);
//   - screenshot: the picture's size and where its pins are, from data's
//     pins;
//
// each with the camera it was made from: its name, else map for an
// orthographic one, else 3D.
func Words(fileRole string, a Anchor, data json.RawMessage) string {
	words := cmp.Or(fileRole, "scene")
	switch a.Shape {
	case "point":
		words += " at " + xyz(a.Point)
		if a.Path != nil {
			words += ", " + pathWords(a.Path)
		}
		if t := a.Target; t != nil {
			words += ", on " + targetWords(t)
		}
		if n := a.Near; n != nil {
			words += fmt.Sprintf(", near %s (%s) %s m away", n.ID, n.Kind, one(n.Distance))
		}
	case "span":
		side := a.Span.Side + " side"
		if a.Span.Side == "both" {
			side = "both sides"
		}
		words += fmt.Sprintf(" along the path %s–%s m, %s", one(a.Span.From), one(a.Span.To), side)
	case "area":
		words += areaWords(a.Area)
	case "adjust":
		prop := a.Adjust.ID
		if a.Target != nil {
			prop += " (" + a.Target.Kind + ")"
		}
		where := xyz(a.Point)
		if a.Path != nil {
			where = alongWords(a.Path)
		}
		words += fmt.Sprintf(" adjust %s at %s: %s", prop, where, adjustWords(a.Path, a.Adjust))
	case "screenshot":
		image := a.Screenshot.Image
		words += fmt.Sprintf(" screenshot %s×%s", whole(image[0]), whole(image[1])) + pinWords(data)
	}
	if a.Camera != nil {
		words += "; camera " + cameraWords(a.Camera)
	}
	return words
}

// cameraWords names a camera: its name, else map for an orthographic one,
// else 3D.
func cameraWords(c *Camera) string {
	switch {
	case c.Name != "":
		return c.Name
	case c.Projection == "orthographic":
		return "map"
	}
	return "3D"
}

// alongWords is how far along the path a place is, and its side: "54.2 m
// along the path, left".
func alongWords(p *PathPlace) string {
	return fmt.Sprintf("%s m along the path, %s", one(p.Along), p.Side)
}

// pathWords is a place relative to the path: how far along it, and how far
// off its edge on that side, or inside it.
func pathWords(p *PathPlace) string {
	if p.FromEdge < 0 {
		return fmt.Sprintf("%s m along the path, %s m inside its %s edge", one(p.Along), one(-p.FromEdge), p.Side)
	}
	return fmt.Sprintf("%s m along the path, %s m off its %s edge", one(p.Along), one(p.FromEdge), p.Side)
}

// targetWords is what a note is on: a prop's id and kind, or the kind.
func targetWords(t *Target) string {
	if t.ID != "" {
		return t.ID + " (" + t.Kind + ")"
	}
	return t.Kind
}

// areaWords is a polygon's corners, their middle and its area.
func areaWords(corners [][]float64) string {
	var sumX, sumZ, twice float64
	for i, c := range corners {
		next := corners[(i+1)%len(corners)]
		sumX, sumZ = sumX+c[0], sumZ+c[1]
		twice += c[0]*next[1] - next[0]*c[1]
	}
	n := float64(len(corners))
	return fmt.Sprintf(" area of %d corners around (%s, %s), %s m²", len(corners), one(sumX/n), one(sumZ/n), strconv.FormatFloat(math.Abs(twice)/2, 'f', 0, 64))
}

// adjustWords is an adjust's move, relative to the path (p, the prop's
// place on it) or else in the scene's axes, and its turn.
func adjustWords(p *PathPlace, j *Adjust) string {
	var parts []string
	signed := func(v float64, plus, minus string) {
		switch r := math.Round(v * 10); {
		case r > 0:
			parts = append(parts, fmt.Sprintf("%s m %s", one(v), plus))
		case r < 0:
			parts = append(parts, fmt.Sprintf("%s m %s", one(-v), minus))
		}
	}
	if m := j.Move; m != nil {
		if p != nil {
			toward := m[0] // the path is to the left of a prop on its right
			if p.Side == "left" {
				toward = -toward
			}
			signed(toward, "toward the path", "away from the path")
			signed(m[2], "along it", "back along it")
		} else {
			signed(m[0], "toward +x", "toward -x")
			signed(m[2], "toward +z", "toward -z")
		}
		signed(m[1], "up", "down")
	}
	if j.Yaw != nil {
		parts = append(parts, "turn "+strconv.FormatFloat(math.Round(*j.Yaw*10)/10+0, 'f', -1, 64)+"°")
	}
	if len(parts) == 0 {
		return "no change"
	}
	return strings.Join(parts, ", ")
}

// pinWords is a screenshot's pins from its comment data, each by its number
// and its place along the path, else its point, or off the scene when it
// hit nothing; nothing when it has none.
func pinWords(data json.RawMessage) string {
	var d struct {
		Pins []struct {
			N   float64 `json:"n"`
			Pin *struct {
				Point []float64  `json:"point"`
				Path  *PathPlace `json:"path"`
			} `json:"pin"`
		} `json:"pins"`
	}
	if json.Unmarshal(data, &d) != nil || len(d.Pins) == 0 {
		return ""
	}
	parts := make([]string, len(d.Pins))
	for i, p := range d.Pins {
		parts[i] = whole(p.N) + " off the scene"
		switch pin := p.Pin; {
		case pin != nil && pin.Path != nil && (pin.Path.Side == "left" || pin.Path.Side == "right"):
			parts[i] = whole(p.N) + " " + alongWords(pin.Path)
		case pin != nil && len(pin.Point) == 3:
			parts[i] = whole(p.N) + " at " + xyz(pin.Point)
		}
	}
	noun := "pins"
	if len(d.Pins) == 1 {
		noun = "pin"
	}
	return fmt.Sprintf(", %d %s: %s", len(d.Pins), noun, strings.Join(parts, ", "))
}

// xyz is a point to a tenth of a metre.
func xyz(p []float64) string {
	return fmt.Sprintf("(%s, %s, %s)", one(p[0]), one(p[1]), one(p[2]))
}

// one is a number to one decimal, never -0.0.
func one(f float64) string {
	return strconv.FormatFloat(math.Round(f*10)/10+0, 'f', 1, 64)
}

// whole is a number rounded to a whole one.
func whole(f float64) string {
	return strconv.FormatFloat(math.Round(f)+0, 'f', 0, 64)
}
