package modelanchor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/spiffa/spiffa/internal/parts"
	"github.com/spiffa/spiffa/internal/store"
)

// Check refuses a model anchor (kind model) of another shape than
// Anchor's, field by field: an unknown field, a field named in other
// letters than its own or a name given twice in one object (Parse), a
// point, normal, camera position or target that is not 3 numbers,
// barycentric coordinates that are not 3, a pin without a point or without
// a camera, a file hit other than original or view, another projection, an
// orthographic camera without its height, a role Spiffa does not know, a
// view's or a Screenshot panel's level that is no level key, a size
// that is not 2 numbers above 0, a view's preset, X-ray, concept picture,
// fit, figure, line, member or stand that is not one (viewFault), a pose that
// is not one (poseFault), a page without its asset and version, a
// Screenshot panel's line that is not one (lineFault), an Adjust without
// one of its fields or whose fields disagree (checkAdjust).
// A pin has every field but meshHash, which the server fills; an imported
// note's has its point and node, which its source recorded, and its
// other fields only where it has them (pinFault). The free objects of an
// imported note, import and view.legacy, are taken on imported threads
// only. None or null passes, as an anchor of another kind does, and a
// part given as null is left out. Its refusals are store.ErrInvalid errors
// that start "model anchor: ".
func Check(raw json.RawMessage, imported bool) error {
	var medium struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal(raw, &medium) != nil || medium.Kind != "model" {
		return nil // none, null, or another medium's, whose shape its viewer keeps
	}
	a, err := Parse(raw)
	if err != nil {
		return err
	}
	if p := a.Pin; p != nil {
		if wrong := pinFault("pin", *p, imported); wrong != "" {
			return refuse(wrong)
		}
		if a.Camera == nil {
			return refuse("a pin needs a camera")
		}
	}
	if c := a.Camera; c != nil {
		switch {
		case len(c.Position) != 3:
			return refuse("camera.position: give 3 numbers")
		case len(c.Target) != 3:
			return refuse("camera.target: give 3 numbers")
		case c.Projection != "perspective" && c.Projection != "orthographic":
			return refuse("camera.projection: give perspective or orthographic")
		case c.Projection == "orthographic" && c.Height == nil:
			return refuse("camera.height: give an orthographic camera's height")
		case c.FOV != nil && *c.FOV <= 0, c.Height != nil && *c.Height <= 0:
			return refuse("camera: fov and height are above 0")
		}
	}
	if v := a.View; v != nil {
		switch {
		case v.Role != "" && !store.ValidRole(v.Role):
			return refuse(fmt.Sprintf("view.role %q: Spiffa does not know it", v.Role))
		case !levelKey(v.Level):
			return refuse(fmt.Sprintf("view.level %q: give a level's key, model or lod:<name>", v.Level))
		case v.Profile != nil && v.Profile.ID == "":
			return refuse("view.profile: give its id")
		case v.Size != nil && !TwoAboveZero(v.Size):
			return refuse("view.size: give the width and height")
		}
		if wrong := viewFault(*v); wrong != "" {
			return refuse(wrong)
		}
		if err := freeObject("view.legacy", v.Legacy, imported); err != nil {
			return err
		}
	}
	if p := a.Pose; p != nil {
		if wrong := poseFault(*p); wrong != "" {
			return refuse(wrong)
		}
	}
	if p := a.Page; p != nil && (p.Asset == "" || p.Version < 1) {
		return refuse("page: give the page's asset and version")
	}
	if s := a.Screenshot; s != nil {
		if !TwoAboveZero(s.Image) {
			return refuse("screenshot.image: give the width and height")
		}
		for i, panel := range s.Panels {
			if !levelKey(panel.Level) {
				return refuse(fmt.Sprintf("screenshot.panels[%d].level %q: give a level's key, model or lod:<name>", i, panel.Level))
			}
			if wrong := lineFault(fmt.Sprintf("screenshot.panels[%d].line", i), panel.Line); wrong != "" {
				return refuse(wrong)
			}
		}
	}
	if a.Adjust != nil {
		if err := checkAdjust(*a.Adjust); err != nil {
			return err
		}
	}
	return freeObject("import", a.Import, imported)
}

// levelKey tells whether level is none or a level's key: model or
// lod:<name>, a model file's role.
func levelKey(level string) bool {
	return level == "" || level == "model" || strings.HasPrefix(level, "lod:") && store.ValidRole(level)
}

// Most letters a clip's and a named view's names have, most shapes a pose
// sets by hand, and the fewest and most trees of a stand.
const (
	mostClipLetters   = 128
	mostPresetLetters = 64
	mostMorphs        = 32
	fewestTrees       = 10
	mostTrees         = 400
)

// poseFault is what is wrong with a pose, "" for nothing: it names a clip
// of 1 to 128 letters, a time from 0 and whose shapes rule (rules or
// manual), and sets at most 32 shapes by hand, each by its name to a weight
// from 0 to 1.
func poseFault(p Pose) string {
	switch {
	case p.Clip == "" || utf8.RuneCountInString(p.Clip) > mostClipLetters:
		return fmt.Sprintf("pose.clip: give the clip's name, 1 to %d letters", mostClipLetters)
	case p.Time == nil || *p.Time < 0:
		return "pose.time: give the time in the clip, from 0 s"
	case p.Shapes != "rules" && p.Shapes != "manual":
		return "pose.shapes: give rules or manual"
	case len(p.Morphs) > mostMorphs:
		return fmt.Sprintf("pose.morphs: give at most %d shapes", mostMorphs)
	}
	for _, name := range slices.Sorted(maps.Keys(p.Morphs)) {
		if name == "" {
			return "pose.morphs: give each shape's name"
		}
		if w := p.Morphs[name]; w < 0 || w > 1 {
			return "pose.morphs." + name + ": give a weight from 0 to 1"
		}
	}
	return ""
}

// viewFault is what is wrong with a view's named view and overlays, "" for
// nothing: a preset of 1 to 64 letters, a concept picture's opacity from 0
// to 1, a fit to the figure or to 1 m (unit), a lineup member's index from 0
// (within the line, when the view has one), a line of 1 to 16 members, each
// a member (lineFault), and a stand of 10 to 400 trees with the
// metres from 0 where each level after the first starts, its seed and its
// wind.
func viewFault(v View) string {
	switch {
	case v.Preset != nil && (*v.Preset == "" || utf8.RuneCountInString(*v.Preset) > mostPresetLetters):
		return fmt.Sprintf("view.preset: give the view's name, 1 to %d letters", mostPresetLetters)
	case v.Concept != nil && (*v.Concept < 0 || *v.Concept > 1):
		return "view.concept: give the concept picture's opacity, from 0 to 1"
	case v.Fit != nil && *v.Fit != "figure" && *v.Fit != "unit":
		return "view.fit: give figure or unit"
	case v.Member != nil && (*v.Member < 0 || *v.Member >= MostMembers || v.Line != nil && *v.Member >= len(v.Line)):
		return "view.member: give the index of the lineup's member, from 0"
	}
	if wrong := lineFault("view.line", v.Line); wrong != "" {
		return wrong
	}
	if s := v.Stand; s != nil {
		switch {
		case s.Count == nil || *s.Count < fewestTrees || *s.Count > mostTrees:
			return fmt.Sprintf("view.stand.count: give %d to %d trees", fewestTrees, mostTrees)
		case s.From == nil || slices.ContainsFunc(s.From, func(m float64) bool { return m < 0 }):
			return "view.stand.from: give where each level after the first starts, in metres from 0"
		case s.Seed == nil:
			return "view.stand.seed: give the seed, a whole number"
		case s.Sway == nil:
			return "view.stand.sway: give true or false"
		}
	}
	return ""
}

// lineFault is what is wrong with a lineup's members (a view's line, or a
// Screenshot panel's) named name, "" for nothing: none, or 1 to 16 members,
// each a member (LineMember.Check).
func lineFault(name string, line []LineMember) string {
	if line != nil && (len(line) == 0 || len(line) > MostMembers) {
		return fmt.Sprintf("%s: give 1 to %d members", name, MostMembers)
	}
	for i, m := range line {
		if err := m.Check(); err != nil {
			return fmt.Sprintf("%s[%d].%v", name, i, err)
		}
	}
	return ""
}

// pinFault is what is wrong with a pin, a hit on the model named name (a
// model anchor's pin, or a Screenshot's data pin's), "" for nothing: it has
// a point, a node and every other field of a hit but meshHash, which the
// server fills. An imported note's pin has its point and node, which its
// source recorded (its object); it never recorded its file, normal,
// mesh, triangle or barycentric coordinates, which are checked only where
// it has them.
func pinFault(name string, p Pin, imported bool) string {
	// a field is checked when the pin has it, and must be there unless the
	// thread is imported
	checked := func(has bool) bool { return has || !imported }
	switch {
	case len(p.Point) != 3:
		return name + ".point: give 3 numbers"
	case p.Node == "":
		return name + ".node: give the node's path"
	case p.Mesh == nil && !imported:
		return name + ".mesh: give the mesh's name"
	case checked(p.Normal != nil) && len(p.Normal) != 3:
		return name + ".normal: give 3 numbers"
	case checked(p.Barycentric != nil) && len(p.Barycentric) != 3:
		return name + ".barycentric: give 3 numbers"
	case checked(p.Triangle != nil) && (p.Triangle == nil || *p.Triangle < 0):
		return name + ".triangle: give the triangle's index, from 0"
	case checked(p.File != "") && p.File != "original" && p.File != "view":
		return name + ".file: give original or view"
	}
	return ""
}

// shapePoints are how many points each type of mark has, the least and the
// most, as the notes layer draws them, and that in words: an arrow from its
// tail to its tip, a rectangle and an ellipse (its box) from corner to
// corner, a text at its place, and a freehand stroke through 2 points or
// more.
var shapePoints = map[string]struct {
	least, most int
	words       string
}{
	"arrow": {2, 2, "an arrow 2 points"}, "rect": {2, 2, "a rect 2 points"}, "ellipse": {2, 2, "an ellipse 2 points"},
	"text": {1, 1, "a text 1 point"}, "freehand": {2, math.MaxInt, "a freehand stroke 2 points or more"},
}

// CheckScreenshotData refuses the first comment's data of a Screenshot (a
// model anchor with a screenshot) when it is not its marks' shape (Marks),
// field by field: an unknown field, a field named in other letters than its
// own or a name given twice in one object (StrictFault, so a client
// meshHash or an unchecked list hides nowhere); a pin not numbered from 1,
// off the picture, on no panel of the anchor's, on a member its panel's line
// lacks (or on one without a hit), or whose hit is not a pin's
// (pinFault: a meshHash sent is taken here, and the service drops it); a
// shape of another type, with another number of points, a point that is not
// [x, y], or a text without its words. The data of an imported thread
// (imported) is checked alike, but its pins on the model were recorded
// without file, normal, mesh, triangle or barycentric coordinates, which
// are checked only where a pin has them (pinFault); and it may also hold
// what its source recorded beyond the marks (importedData): legacy and
// writtenOn, objects, and at, the time the page wrote the note. None or
// null passes, as the data of a note that is no Screenshot does, whose
// shape is not this one's. Its refusals are store.ErrInvalid errors that
// start "screenshot data: ".
func CheckScreenshotData(anchor, data json.RawMessage, imported bool) error {
	var a struct {
		Kind       string      `json:"kind"`
		Screenshot *Screenshot `json:"screenshot"`
	}
	if json.Unmarshal(anchor, &a) != nil || a.Kind != "model" || a.Screenshot == nil || len(data) == 0 || string(bytes.TrimSpace(data)) == "null" {
		return nil
	}
	if !isObject(data) {
		return refuseData("give an object, {pins, shapes}")
	}
	var marks Marks
	if imported {
		var all importedData
		if wrong := StrictFault(data, &all); wrong != "" {
			return refuseData(wrong)
		}
		for _, free := range []struct {
			name string
			raw  json.RawMessage
		}{{"legacy", all.Legacy}, {"writtenOn", all.WrittenOn}} {
			if len(free.raw) > 0 && string(bytes.TrimSpace(free.raw)) != "null" && !isObject(free.raw) {
				return refuseData(free.name + ": give an object")
			}
		}
		marks = Marks{Pins: all.Pins, Shapes: all.Shapes}
	} else if wrong := StrictFault(data, &marks); wrong != "" {
		return refuseData(wrong)
	}
	image := a.Screenshot.Image
	for i, p := range marks.Pins {
		name := fmt.Sprintf("pins[%d]", i)
		switch {
		case p.N < 1:
			return refuseData(name + ".n: number the pins from 1")
		case len(p.Screen) != 2 || !TwoAboveZero(image) || p.Screen[0] < 0 || p.Screen[1] < 0 || p.Screen[0] > image[0] || p.Screen[1] > image[1]:
			return refuseData(name + ".screen: give a point of the picture, [x, y] in its pixels")
		case p.Panel == nil || *p.Panel < 0 || *p.Panel >= len(a.Screenshot.Panels):
			return refuseData(name + ".panel: give the index of its panel in screenshot.panels, from 0")
		case p.Member != nil && (p.Pin == nil || *p.Member < 0 || *p.Member >= len(a.Screenshot.Panels[*p.Panel].Line)):
			return refuseData(name + ".member: give the index of the member its pin is on in its panel's line, from 0")
		}
		if p.Pin != nil {
			if wrong := pinFault(name+".pin", *p.Pin, imported); wrong != "" {
				return refuseData(wrong)
			}
		}
	}
	for i, s := range marks.Shapes {
		name := fmt.Sprintf("shapes[%d]", i)
		points, known := shapePoints[s.Type]
		switch {
		case !known:
			return refuseData(name + ".type: give arrow, rect, ellipse, text or freehand")
		case len(s.Points) < points.least || len(s.Points) > points.most:
			return refuseData(name + ".points: give " + points.words)
		case s.Type == "text" && strings.TrimSpace(s.Text) == "":
			return refuseData(name + ".text: give the text")
		}
		for j, point := range s.Points {
			if len(point) != 2 {
				return refuseData(fmt.Sprintf("%s.points[%d]: give [x, y]", name, j))
			}
		}
	}
	return nil
}

// importedData is the first comment's data of an imported thread: a
// Screenshot's marks, if it is one; Legacy, what its source recorded of
// the note beyond its anchor, its text and its marks; At, when the page
// wrote it, by its own clock (the thread is at its batch's time); and
// WrittenOn, the version an unread note was written on, when the import
// put it on a newer one.
type importedData struct {
	Pins      []Mark          `json:"pins"`
	Shapes    []Shape         `json:"shapes"`
	Legacy    json.RawMessage `json:"legacy"`
	At        string          `json:"at"`
	WrittenOn json.RawMessage `json:"writtenOn"`
}

// The most an Adjust's fields in Blender's axes may differ from its glTF
// ones in Blender's axes, which the page rounds alike: the moves and the
// pivots to 0.1 mm, the quaternions to 6 decimals; and the most a
// quaternion's length may differ from 1.
const (
	axesSlackM    = 1e-4
	axesSlackQuat = 1e-6
	unitSlack     = 1e-4
)

// eulerSlack is the most, in degrees, an Adjust's Euler angles may turn
// away from its q_blender's (parts.EulerXYZDeg), compared as turns, so a
// gimbal reading or one 360° round is the same turn: the page rounds each
// of the three angles to 0.01°, which moves the turn by at most 0.015°,
// and q_blender to 6 decimals, which moves it by about 0.0001°
// (euler-blender.json's tolerance, Blender's own single precision, is
// 0.0001° too).
const eulerSlack = 0.02

// checkAdjust refuses an Adjust without its mirror switch or a part, and a
// part without a name or one of its fields, with a list of the wrong length
// or a size outside 0.5–2, the sizes Adjust gives. Its fields must agree:
// the quaternions are of length 1, the fields in Blender's axes are the
// glTF ones in Blender's axes, and the Euler angles are q_blender's turn,
// which is what agents apply. An imported one has every field too.
func checkAdjust(adjust Adjust) error {
	switch {
	case adjust.Mirror == nil:
		return refuse("adjust.mirror: give true or false")
	case len(adjust.Parts) == 0:
		return refuse("adjust.parts: give the parts it changes")
	}
	for _, name := range slices.Sorted(maps.Keys(adjust.Parts)) {
		if name == "" {
			return refuse("adjust.parts: give each part's name")
		}
		p := adjust.Parts[name]
		for _, list := range []struct {
			field  string
			values []float64
			size   int
		}{
			{"pivot_gltf", p.PivotGLTF, 3}, {"pivot_blender", p.PivotBlender, 3}, {"t_gltf", p.TGLTF, 3}, {"t_blender", p.TBlender, 3},
			{"q_gltf", p.QGLTF, 4}, {"q_blender", p.QBlender, 4}, {"euler_blender_deg", p.EulerBlender, 3},
		} {
			if len(list.values) != list.size {
				return refuse(fmt.Sprintf("adjust.parts.%s.%s: give %d numbers", name, list.field, list.size))
			}
		}
		if p.Scale == nil || *p.Scale < 0.5 || *p.Scale > 2 {
			return refuse(fmt.Sprintf("adjust.parts.%s.scale: give a size from 0.5 to 2", name))
		}
		if err := checkAdjustAxes(name, p); err != nil {
			return err
		}
	}
	return nil
}

// checkAdjustAxes refuses an Adjust part whose fields disagree, as
// checkAdjust says, once each has its length.
func checkAdjustAxes(name string, p AdjustPart) error {
	field := func(field, what string) error {
		return refuse(fmt.Sprintf("adjust.parts.%s.%s: %s", name, field, what))
	}
	qGLTF, qBlender := [4]float64(p.QGLTF), [4]float64(p.QBlender)
	for _, q := range []struct {
		field string
		q     [4]float64
	}{{"q_gltf", qGLTF}, {"q_blender", qBlender}} {
		if math.Abs(1-norm(q.q[:])) > unitSlack {
			return field(q.field, "give a turn, a quaternion [x, y, z, w] of length 1")
		}
	}
	for _, pair := range []struct {
		field         string
		blender, gltf []float64
		slack         float64
	}{
		{"pivot_blender", p.PivotBlender, toBlender(p.PivotGLTF), axesSlackM},
		{"t_blender", p.TBlender, toBlender(p.TGLTF), axesSlackM},
		{"q_blender", p.QBlender, quatToBlender(p.QGLTF), axesSlackQuat},
	} {
		for i := range pair.blender {
			if math.Abs(pair.blender[i]-pair.gltf[i]) > pair.slack {
				return field(pair.field, "give the glTF field in Blender's axes, (x, -z, y)")
			}
		}
	}
	unit := qBlender
	for i := range unit {
		unit[i] /= norm(qBlender[:])
	}
	want := parts.EulerXYZDeg(unit)
	if turnApart(eulerTurn([3]float64(p.EulerBlender)), eulerTurn(want)) > eulerSlack {
		return field("euler_blender_deg", fmt.Sprintf("q_blender turns (%s, %s, %s)° in Blender's XYZ Euler angles",
			fixed(want[0], 2), fixed(want[1], 2), fixed(want[2], 2)))
	}
	return nil
}

// toBlender is a point or a move in glTF's axes in Blender's: (x, -z, y).
func toBlender(p []float64) []float64 {
	return []float64{p[0], -p[2], p[1]}
}

// quatToBlender is a turn, a quaternion [x, y, z, w] in glTF's axes, in
// Blender's: its axis maps as a point does.
func quatToBlender(q []float64) []float64 {
	return append(toBlender(q[:3]), q[3])
}

// norm is a vector's length.
func norm(v []float64) float64 {
	var sum float64
	for _, x := range v {
		sum += x * x
	}
	return math.Sqrt(sum)
}

// eulerTurn is the turn of Blender's XYZ Euler angles in degrees, X first,
// then Y, then Z about the fixed axes, as a quaternion [x, y, z, w].
func eulerTurn(degrees [3]float64) [4]float64 {
	turn := [4]float64{0, 0, 0, 1}
	for axis, angle := range degrees {
		half := angle * math.Pi / 360
		about := [4]float64{0, 0, 0, math.Cos(half)}
		about[axis] = math.Sin(half)
		turn = quatTimes(about, turn) // each later turn goes before
	}
	return turn
}

// quatTimes is the turn b, then a: the product a·b of quaternions [x, y, z,
// w].
func quatTimes(a, b [4]float64) [4]float64 {
	return [4]float64{
		a[3]*b[0] + a[0]*b[3] + a[1]*b[2] - a[2]*b[1],
		a[3]*b[1] - a[0]*b[2] + a[1]*b[3] + a[2]*b[0],
		a[3]*b[2] + a[0]*b[1] - a[1]*b[0] + a[2]*b[3],
		a[3]*b[3] - a[0]*b[0] - a[1]*b[1] - a[2]*b[2],
	}
}

// turnApart is the angle in degrees between two turns, unit quaternions:
// q and -q are the same turn.
func turnApart(a, b [4]float64) float64 {
	dot := math.Abs(a[0]*b[0] + a[1]*b[1] + a[2]*b[2] + a[3]*b[3])
	return 2 * math.Acos(min(dot, 1)) * 180 / math.Pi
}

// freeObject refuses a free object of an imported note's, named name, on a
// thread that is not imported, and one that is not an object. None, or
// null, is left out.
func freeObject(name string, raw json.RawMessage, imported bool) error {
	switch {
	case len(raw) == 0 || string(bytes.TrimSpace(raw)) == "null":
		return nil
	case !imported:
		return refuse(name + " is for imported threads only")
	case !isObject(raw):
		return refuse(name + ": give an object")
	}
	return nil
}

// isObject tells whether raw is a JSON object.
func isObject(raw json.RawMessage) bool {
	var object map[string]json.RawMessage
	return json.Unmarshal(raw, &object) == nil && object != nil
}

// TwoAboveZero tells whether a size is a width and a height above 0.
func TwoAboveZero(size []float64) bool {
	return len(size) == 2 && size[0] > 0 && size[1] > 0
}
