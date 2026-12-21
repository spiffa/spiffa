package scene

import (
	"maps"
	"math"
)

// How a note is carried over to a new draw list, in metres.
const (
	// R is how far around a spot its ground and props are compared.
	R = 3.0
	// DH is the least change of the ground's height that counts.
	DH = 0.15
	// PropSame is how near a prop, or a spot carried over, must stay to
	// where it was to be in the same place.
	PropSame = 0.5
	// NearPath is how near the path's edge a spot must be to be carried
	// along by its path place; a spot farther stays at its world point.
	NearPath = 15.0
)

// sampleStep is the spacing at which the ground is compared, under half
// the exporter's 0.6 m grid.
const sampleStep = 0.25

// The states of a note on a new draw list.
const (
	current  = "current"
	moved    = "moved"
	outdated = "outdated"
)

// Placement is where a note is on a new version's draw list: State is
// current, moved or outdated, and Anchor, set when it moved, is its anchor
// at the new place.
type Placement struct {
	State  string
	Anchor *Anchor
}

// Reanchor carries the anchor a, made on the draw list old (nil when that
// file is missing, as for an imported version), over to the draw list next
// (nil when the new version has no file of the role, or it is missing,
// which makes it outdated):
//   - a note on a prop (an adjust, or a point whose target has an id)
//     follows the prop: current when it is within PropSame of where it was
//     in old, moved by as much as the prop when it is farther, outdated
//     when it is gone. Without where it was in old (no old file, or one
//     without the prop) the note keeps its point: current while the prop,
//     of the target's kind, stands within R of it on the ground, else
//     outdated;
//   - a spot on the ground, the path or water within NearPath of the
//     path's edge, where both draw lists have a path, is carried by its
//     distance along the path, side and edge onto the new path; any other
//     spot stays at its world point. With old, it is current when the spot
//     did not move, no height within R changed by DH or more and no prop
//     within R came or went; moved when only the path moved (the ground's
//     shape around the spot, not its height, is compared then, so a slope
//     does not count as a change); else outdated. Without old, it is
//     carried by its stored path place, and its stored height is compared
//     with the new ground there: current when the spot stayed within
//     PropSame and the height differs by less than DH, moved when only the
//     spot moved, else outdated. A distance the new path does not reach is
//     outdated;
//   - a span is current when the path over it did not change, moved when
//     the new path still reaches it, else outdated;
//   - an area is current when no height inside it changed by DH or more and
//     no prop inside came or went, else outdated, and outdated without old
//     to compare with.
//
// A screenshot has no place of its own (the caller decides it by its file),
// so it is outdated here. A moved note's anchor has its path place and the
// prop nearest it on next.
func Reanchor(a Anchor, old, next *DrawList) Placement {
	if next == nil {
		return Placement{State: outdated}
	}
	switch a.Shape {
	case "span":
		return reanchorSpan(a, old, next)
	case "area":
		return reanchorArea(a, old, next)
	case "point", "adjust":
		if id := a.PropID(); id != "" {
			return reanchorProp(a, id, old, next)
		}
		return reanchorSpot(a, old, next)
	}
	return Placement{State: outdated}
}

// PropID is the id of the prop a note is on (an adjust's, or a point
// target's), or "" for a spot: a note on a prop moves only with its prop.
// The ground, the path and water are spots, even when the pick gave them an
// id (water's names an entry of the draw list's water, not a prop).
func (a Anchor) PropID() string {
	if a.Adjust != nil {
		return a.Adjust.ID
	}
	if a.Target != nil && !spotKinds[a.Target.Kind] {
		return a.Target.ID
	}
	return ""
}

// spotKinds are the target kinds that are not props.
var spotKinds = map[string]bool{"ground": true, "path": true, "water": true}

// reanchorProp places a note on the prop with the id.
func reanchorProp(a Anchor, id string, old, next *DrawList) Placement {
	now, ok := next.prop(id)
	if !ok {
		return Placement{State: outdated}
	}
	point := vec(a.Point)
	was, known := Prop{}, false
	if old != nil {
		was, known = old.prop(id)
	}
	if !known {
		// the note's point is on the prop's surface, not at its position,
		// so it tells nothing of how far the prop moved
		if t := a.Target; t != nil && t.ID == id && t.Kind != now.Kind {
			return Placement{State: outdated}
		}
		if math.Hypot(now.Position[0]-point[0], now.Position[2]-point[2]) > R {
			return Placement{State: outdated}
		}
		return Placement{State: current}
	}
	shift := [3]float64{now.Position[0] - was.Position[0], now.Position[1] - was.Position[1], now.Position[2] - was.Position[2]}
	if math.Sqrt(shift[0]*shift[0]+shift[1]*shift[1]+shift[2]*shift[2]) <= PropSame {
		return Placement{State: current}
	}
	return movedTo(a, next, [3]float64{point[0] + shift[0], point[1] + shift[1], point[2] + shift[2]})
}

// reanchorSpot places a note on the ground, the path or water.
func reanchorSpot(a Anchor, old, next *DrawList) Placement {
	point := vec(a.Point)
	if old == nil {
		return reanchorStored(a, point, next)
	}
	to := point
	// the same place on both paths: the spot did not move, and is not
	// re-projected, which is exact only inside a segment
	place, onOld := old.PathPlace(point[0], point[1], point[2])
	if onOld && next.Path != nil && place.FromEdge <= NearPath {
		if now, _ := next.PathPlace(point[0], point[1], point[2]); !samePlace(place, now) {
			if !next.reaches(place.Along) {
				return Placement{State: outdated}
			}
			to = next.PointAt(place.Along, place.Side, place.FromEdge)
			to[1] += point[1] - old.HeightAt(point[0], point[2]) // as high above the ground
		}
	}
	stayed := math.Hypot(to[0]-point[0], to[2]-point[2]) <= PropSame
	if stayed {
		to = point
	}
	if !sameAround(old, point, next, to) {
		return Placement{State: outdated}
	}
	if stayed {
		return Placement{State: current}
	}
	return movedTo(a, next, to)
}

// reanchorStored places a spot by its stored path place and height alone,
// when the file it was made on is missing.
func reanchorStored(a Anchor, point [3]float64, next *DrawList) Placement {
	to := point
	if p := a.Path; p != nil && next.Path != nil && p.FromEdge <= NearPath {
		if !next.reaches(p.Along) {
			return Placement{State: outdated}
		}
		to = next.PointAt(p.Along, p.Side, p.FromEdge)
	}
	to[1] = next.HeightAt(to[0], to[2])
	switch {
	case math.Abs(to[1]-point[1]) >= DH:
		return Placement{State: outdated}
	case math.Hypot(to[0]-point[0], to[2]-point[2]) <= PropSame:
		return Placement{State: current}
	}
	return movedTo(a, next, to)
}

// reanchorSpan places a stretch of the path.
func reanchorSpan(a Anchor, old, next *DrawList) Placement {
	s := a.Span
	if !next.reaches(s.From) || !next.reaches(s.To) {
		return Placement{State: outdated}
	}
	if old != nil && old.reaches(s.From) && old.reaches(s.To) && samePath(old, next, s.From, s.To) {
		return Placement{State: current}
	}
	return Placement{State: moved, Anchor: &a}
}

// reanchorArea places an area of the ground.
func reanchorArea(a Anchor, old, next *DrawList) Placement {
	if old == nil || !sameInside(old, next, a.Area) {
		return Placement{State: outdated}
	}
	return Placement{State: current}
}

// movedTo is the placement of a moved to the point p, with p's path place
// on dl (none where dl has no path) and, for a point, the prop nearest it.
func movedTo(a Anchor, dl *DrawList, p [3]float64) Placement {
	a.Point = p[:]
	a.Path = nil
	if place, ok := dl.PathPlace(p[0], p[1], p[2]); ok {
		a.Path = &place
	}
	if a.Shape == "point" {
		a.Near = dl.nearestProp(p[0], p[2], a.PropID())
	}
	return Placement{State: moved, Anchor: &a}
}

// vec is an anchor's point, which ParseAnchor checked has 3 numbers.
func vec(p []float64) [3]float64 {
	return [3]float64{p[0], p[1], p[2]}
}

// samePlace reports whether two path places are the same place.
func samePlace(a, b PathPlace) bool {
	return a.Side == b.Side && math.Abs(a.Along-b.Along) <= PropSame && math.Abs(a.FromEdge-b.FromEdge) <= PropSame
}

// samePath reports whether the path's centre line from one distance along
// it to another is in the same place on both draw lists.
func samePath(old, next *DrawList, from, to float64) bool {
	steps := int(math.Ceil((to - from) / sampleStep))
	for i := 0; i <= steps; i++ {
		along := min(from+float64(i)*sampleStep, to)
		a, _, _ := old.pathAt(along)
		b, _, _ := next.pathAt(along)
		if math.Sqrt((a[0]-b[0])*(a[0]-b[0])+(a[1]-b[1])*(a[1]-b[1])+(a[2]-b[2])*(a[2]-b[2])) > PropSame {
			return false
		}
	}
	return true
}

// aroundSpot are the ground's sample offsets within R of a spot.
var aroundSpot = func() [][2]float64 {
	var offsets [][2]float64
	n := int(R / sampleStep)
	for i := -n; i <= n; i++ {
		for k := -n; k <= n; k++ {
			x, z := float64(i)*sampleStep, float64(k)*sampleStep
			if x*x+z*z <= R*R {
				offsets = append(offsets, [2]float64{x, z})
			}
		}
	}
	return offsets
}()

// sameAround reports whether the ground and the props within R of the spot
// p on old are the same as within R of where it went, q, on next. A spot
// that stayed (q at p) keeps every height there. A spot that went elsewhere
// keeps the ground's shape around it, each height measured from the spot's
// own: on a slope the same ground lies higher or lower at q than at p.
func sameAround(old *DrawList, p [3]float64, next *DrawList, q [3]float64) bool {
	base := 0.0 // how much higher the ground is at q on next than at p on old
	if q[0] != p[0] || q[2] != p[2] {
		base = next.HeightAt(q[0], q[2]) - old.HeightAt(p[0], p[2])
	}
	for _, o := range aroundSpot {
		if math.Abs(next.HeightAt(q[0]+o[0], q[2]+o[1])-old.HeightAt(p[0]+o[0], p[2]+o[1])-base) >= DH {
			return false
		}
	}
	within := func(c [3]float64) func(x, z float64) bool {
		return func(x, z float64) bool { return math.Hypot(x-c[0], z-c[2]) <= R }
	}
	return maps.Equal(propsWhere(old, within(p)), propsWhere(next, within(q)))
}

// sameInside reports whether the ground and the props inside the polygon of
// [x, z] corners are the same on both draw lists.
func sameInside(old, next *DrawList, corners [][]float64) bool {
	lowX, lowZ, highX, highZ := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	samples := make([][2]float64, 0, len(corners))
	for _, c := range corners {
		lowX, lowZ, highX, highZ = min(lowX, c[0]), min(lowZ, c[1]), max(highX, c[0]), max(highZ, c[1])
		samples = append(samples, [2]float64{c[0], c[1]})
	}
	in := func(x, z float64) bool { return inside(corners, x, z) }
	for x := lowX; x <= highX; x += sampleStep {
		for z := lowZ; z <= highZ; z += sampleStep {
			if in(x, z) {
				samples = append(samples, [2]float64{x, z})
			}
		}
	}
	for _, s := range samples {
		if math.Abs(next.HeightAt(s[0], s[1])-old.HeightAt(s[0], s[1])) >= DH {
			return false
		}
	}
	return maps.Equal(propsWhere(old, in), propsWhere(next, in))
}

// inside reports whether (x, z) is inside the polygon (even-odd rule).
func inside(corners [][]float64, x, z float64) bool {
	in := false
	for i, j := 0, len(corners)-1; i < len(corners); j, i = i, i+1 {
		a, b := corners[i], corners[j]
		if (a[1] > z) != (b[1] > z) && x < (b[0]-a[0])*(z-a[1])/(b[1]-a[1])+a[0] {
			in = !in
		}
	}
	return in
}

// propsWhere are the ids of the props at places keep takes.
func propsWhere(dl *DrawList, keep func(x, z float64) bool) map[string]bool {
	ids := map[string]bool{}
	for _, p := range dl.Props {
		if keep(p.Position[0], p.Position[2]) {
			ids[p.ID] = true
		}
	}
	return ids
}
