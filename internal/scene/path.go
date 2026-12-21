package scene

import (
	"math"
	"sort"
)

// Path is a scene's optional line that the scene is laid out along, such as
// a corridor, a river, a track or a street: its points in their order, each
// point's distance along it from the first (none given: its length on the
// ground), and its width, 0 for a line.
type Path struct {
	Points    [][3]float64 `json:"points"`
	Distances []float64    `json:"distances,omitempty"`
	Width     float64      `json:"width,omitempty"`
}

// PathPlace is where a point is relative to the path, as a scene anchor's
// path records it.
type PathPlace struct {
	// Along is the distance along the path, from its first point, to the
	// nearest point of its centre line.
	Along float64 `json:"along"`
	// Side is left or right of the path's direction, from its first point
	// to its last.
	Side string `json:"side"`
	// FromEdge is the distance from the path's edge on the ground, below 0
	// on the path.
	FromEdge float64 `json:"fromEdge"`
	// Above is the height above the path's centre line there; an anchor
	// may leave it out.
	Above *float64 `json:"above,omitempty"`
}

// PathPlace is the point's place relative to the path: the nearest point of
// the centre line on the ground (the first segment wins a tie), and the
// side, right on the centre line. False when the draw list has no path.
func (dl *DrawList) PathPlace(x, y, z float64) (PathPlace, bool) {
	if dl.Path == nil {
		return PathPlace{}, false
	}
	pts, dist := dl.Path.Points, dl.Path.Distances
	best, bestD := PathPlace{}, math.Inf(1)
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		dx, dz := b[0]-a[0], b[2]-a[2]
		t := 0.0
		if l2 := dx*dx + dz*dz; l2 > 0 {
			t = min(max(((x-a[0])*dx+(z-a[2])*dz)/l2, 0), 1)
		}
		px, pz := a[0]+t*dx, a[2]+t*dz
		d := math.Hypot(x-px, z-pz)
		if d >= bestD {
			continue
		}
		side := "right"
		if (x-px)*dz-(z-pz)*dx > 0 {
			side = "left"
		}
		above := y - (a[1] + t*(b[1]-a[1]))
		bestD = d
		best = PathPlace{
			Along:    dist[i-1] + t*(dist[i]-dist[i-1]),
			Side:     side,
			FromEdge: d - dl.Path.Width/2,
			Above:    &above,
		}
	}
	return best, true
}

// PointAt is the point on the ground at the distance along the path, on the
// side ("left", else right) and that far from its edge. A distance beyond
// the path's ends is taken at the end. The draw list must have a path.
func (dl *DrawList) PointAt(along float64, side string, fromEdge float64) [3]float64 {
	p, dx, dz := dl.pathAt(along)
	out := dl.Path.Width/2 + fromEdge
	if side != "left" {
		out = -out
	}
	// the left of the direction (dx, dz) is (dz, -dx)
	x, z := p[0]+dz*out, p[2]-dx*out
	return [3]float64{x, dl.HeightAt(x, z), z}
}

// pathAt is the path's centre line at the distance along it, clamped to its
// ends: the point, and the unit direction of its segment on the ground (a
// distance at a path point is on the segment that ends there, as PathPlace
// finds it).
func (dl *DrawList) pathAt(along float64) (p [3]float64, dx, dz float64) {
	pts, dist := dl.Path.Points, dl.Path.Distances
	last := len(pts) - 1
	along = min(max(along, dist[0]), dist[last])
	i := min(max(sort.SearchFloat64s(dist, along), 1), last)
	a, b := pts[i-1], pts[i]
	t := 0.0
	if span := dist[i] - dist[i-1]; span > 0 {
		t = (along - dist[i-1]) / span
	}
	p = [3]float64{a[0] + t*(b[0]-a[0]), a[1] + t*(b[1]-a[1]), a[2] + t*(b[2]-a[2])}
	if l := math.Hypot(b[0]-a[0], b[2]-a[2]); l > 0 {
		dx, dz = (b[0]-a[0])/l, (b[2]-a[2])/l
	}
	return p, dx, dz
}

// reaches reports whether the draw list has a path and it reaches the
// distance along it.
func (dl *DrawList) reaches(along float64) bool {
	if dl.Path == nil {
		return false
	}
	dist := dl.Path.Distances
	return along >= dist[0] && along <= dist[len(dist)-1]
}

// groundLength is each point's distance along the polyline from its first,
// on the ground.
func groundLength(points [][3]float64) []float64 {
	dist := make([]float64, len(points))
	for i := 1; i < len(points); i++ {
		a, b := points[i-1], points[i]
		dist[i] = dist[i-1] + math.Hypot(b[0]-a[0], b[2]-a[2])
	}
	return dist
}

// NearProp is how far from a spot, on the ground, the nearest prop a note's
// words name may be.
const NearProp = 50.0

// Near is the prop nearest a note's spot on the ground, within NearProp:
// its id, its kind and how far it is.
type Near struct {
	ID       string  `json:"id"`
	Kind     string  `json:"kind"`
	Distance float64 `json:"distance"`
}

// nearestProp is the prop nearest (x, z) on the ground within NearProp,
// leaving out the prop with the id skip (the one a note is on); nil for
// none. The first in the draw list's order wins a tie.
func (dl *DrawList) nearestProp(x, z float64, skip string) *Near {
	var best *Near
	bestD := math.Inf(1)
	for _, p := range dl.Props {
		if p.ID == skip || p.ID == "" {
			continue
		}
		d := math.Hypot(p.Position[0]-x, p.Position[2]-z)
		if d <= NearProp && d < bestD {
			best, bestD = &Near{ID: p.ID, Kind: p.Kind, Distance: math.Round(d*100) / 100}, d
		}
	}
	return best
}
