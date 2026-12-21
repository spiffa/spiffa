// Package scene reads a scene's draw list (the `scene:<key>` file of a scene
// version), places spots relative to its props and, where it has one, its
// path, checks scene anchors, puts them into words and carries them over to
// a new version's draw list. It is pure: no store, no service, no I/O beyond
// the reader it is given.
//
// World coordinates are metres in the scene's frame, y up. A path runs from
// its first point to its last, so on a path along +z its left side is +x.
package scene

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// format3 is the draw list format a scene exporter writes. An exporter that
// names its own family of the format (another "<name>-scene/3") writes the
// same revision.
const format3 = "spiffa-scene/3"

// isFormat3 tells whether a draw list's format is revision 3: format3, or
// another family's "<name>-scene/3".
func isFormat3(format string) bool {
	name, ok := strings.CutSuffix(format, "-scene/3")
	return ok && name != "" && strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789-") == ""
}

// DrawList is what a scene's draw list holds that Spiffa's Go side reads; the
// page reads the rest (colours, water, overlays, marks, layers).
type DrawList struct {
	Format string `json:"format"`
	// Scene is the scene's name or kind, such as yard-t.
	Scene string `json:"scene"`
	// Seed is the generator's actual seed, for a generated scene, which can
	// differ from the requested one.
	Seed int64 `json:"seed,omitempty"`
	// Request is what the generator was asked for, with the values it fixes.
	Request json.RawMessage `json:"request,omitempty"`
	// Path is the line the scene is laid out along, if it has one.
	Path *Path `json:"path,omitempty"`
	// Size is the side of the square terrain, centred on the origin, and N
	// the grid points along each side. Heights are the n×n grid, index
	// ix*n+iz, at x = (ix/(n−1) − 0.5)·size and z likewise.
	Size    float64   `json:"size"`
	N       int       `json:"n"`
	Heights []float64 `json:"heights"`
	Props   []Prop    `json:"props"`
}

// Prop is one placed prop. Asset and Kit are empty for a kind the kit has
// no model of.
type Prop struct {
	ID       string     `json:"id"`
	Kind     string     `json:"kind"`
	Asset    string     `json:"asset"`
	Kit      string     `json:"kit"`
	Position [3]float64 `json:"position"`
	Yaw      float64    `json:"yaw"`
	Scale    float64    `json:"scale"`
}

// Parse reads a draw list of format 3 and checks what the path and height
// rules rely on. A path's distances, when it gives none, are its length on
// the ground.
func Parse(r io.Reader) (*DrawList, error) {
	var dl DrawList
	if err := json.NewDecoder(r).Decode(&dl); err != nil {
		return nil, fmt.Errorf("draw list: %w", err)
	}
	if !isFormat3(dl.Format) {
		return nil, fmt.Errorf("format: want %q, have %q", format3, dl.Format)
	}
	if p := dl.Path; p != nil {
		if len(p.Points) < 2 {
			return nil, fmt.Errorf("path: want at least 2 points, have %d", len(p.Points))
		}
		if p.Distances == nil {
			p.Distances = groundLength(p.Points)
		}
		if len(p.Distances) != len(p.Points) {
			return nil, fmt.Errorf("path: distances: want %d values, have %d", len(p.Points), len(p.Distances))
		}
		for i := 1; i < len(p.Distances); i++ {
			if p.Distances[i] < p.Distances[i-1] {
				return nil, fmt.Errorf("path: distances: they fall at point %d", i)
			}
		}
		if p.Width < 0 {
			return nil, fmt.Errorf("path: width: want 0 or more, have %v", p.Width)
		}
	}
	if dl.Size <= 0 {
		return nil, fmt.Errorf("size: want more than 0, have %v", dl.Size)
	}
	if dl.N < 2 {
		return nil, fmt.Errorf("n: want at least 2, have %d", dl.N)
	}
	if len(dl.Heights) != dl.N*dl.N {
		return nil, fmt.Errorf("heights: want %d values, have %d", dl.N*dl.N, len(dl.Heights))
	}
	return &dl, nil
}

// HeightAt is the ground's height at (x, z), read bilinearly from the grid;
// outside the grid it is the height at the grid's nearest edge.
func (dl *DrawList) HeightAt(x, z float64) float64 {
	n := dl.N
	cell := func(v float64) (int, float64) {
		f := min(max((v/dl.Size+0.5)*float64(n-1), 0), float64(n-1))
		i := min(int(f), n-2)
		return i, f - float64(i)
	}
	ix, tx := cell(x)
	iz, tz := cell(z)
	h := func(i, k int) float64 { return dl.Heights[i*n+k] }
	return (1-tx)*((1-tz)*h(ix, iz)+tz*h(ix, iz+1)) + tx*((1-tz)*h(ix+1, iz)+tz*h(ix+1, iz+1))
}

// prop is the prop with the id, if the draw list has it.
func (dl *DrawList) prop(id string) (Prop, bool) {
	for _, p := range dl.Props {
		if p.ID == id {
			return p, true
		}
	}
	return Prop{}, false
}
