// Package modelanchor is a model note's anchor: where on a model a note
// is, the camera, the view and the pose it was made with, the page it was
// made on, a Screenshot and its marks, and an Adjust of the
// model's parts. It holds the one decoder of that shape, its check, the
// check of a Screenshot's marks and its words, which the service uses; it
// imports neither the service nor the store.
package modelanchor

import (
	"cmp"
	"encoding/json"

	"github.com/spiffa/spiffa/internal/store"
)

// Anchor is where a note on a model is: a pin on its surface, the camera,
// view and pose it was made with, the page it was made on when that is not
// the thread's own version (a compare panel), a Screenshot's picture and
// panels, an Adjust of its parts, and an imported note's own record.
type Anchor struct {
	Kind       string          `json:"kind"`
	Pin        *Pin            `json:"pin"`
	Camera     *Camera         `json:"camera"`
	View       *View           `json:"view"`
	Pose       *Pose           `json:"pose"`
	Page       *Page           `json:"page"`
	Screenshot *Screenshot     `json:"screenshot"`
	Adjust     *Adjust         `json:"adjust"`
	Import     json.RawMessage `json:"import"`
}

// Pin is a hit on a model's surface: the point and normal in the GLB's
// scene space (glTF axes), the node path, the mesh's name (empty for a mesh
// without one) and the hash Spiffa gives it, the triangle and the point's
// barycentric coordinates in it, and which file was hit (the original or
// its light copy).
type Pin struct {
	Point       []float64 `json:"point"`
	Normal      []float64 `json:"normal"`
	Node        string    `json:"node"`
	Mesh        *string   `json:"mesh"`
	MeshHash    string    `json:"meshHash"`
	Triangle    *int      `json:"triangle"`
	Barycentric []float64 `json:"barycentric"`
	File        string    `json:"file"`
}

// MeshName is the name of the pin's mesh, "" when it names none.
func (p Pin) MeshName() string {
	if p.Mesh == nil {
		return ""
	}
	return *p.Mesh
}

// Camera is the camera a note was made with, in glTF's axes: fov for a
// perspective one, height for an orthographic one.
type Camera struct {
	Position   []float64 `json:"position"`
	Target     []float64 `json:"target"`
	FOV        *float64  `json:"fov"`
	Projection string    `json:"projection"`
	Height     *float64  `json:"height"`
}

// View is what the viewer showed: the file's role and the LOD level shown
// (a level's key, model or lod:<name>; none before levels), its settings, whose
// shapes the viewer keeps, the render profile, the canvas's size, which
// marks are drawn at, and the views and overlays chosen: the named view
// (preset), the rig X-ray, the concept picture's opacity, the model's size
// (fit), the figure beside it, the models lined up with it and the stand of
// trees around it, and for a pin on a lineup's member that member's index in
// the lineup (Member, from 0; equal members, such as Four sides, stay apart
// by it). Legacy is an imported note's own view record.
type View struct {
	Role     string          `json:"role"`
	Level    string          `json:"level,omitempty"`
	LOD      json.RawMessage `json:"lod"`
	Override json.RawMessage `json:"override"`
	Cut      json.RawMessage `json:"cut"`
	Profile  *struct {
		ID       string          `json:"id"`
		Build    string          `json:"build"`
		Settings json.RawMessage `json:"settings"`
	} `json:"profile"`
	Backend json.RawMessage `json:"backend"`
	Size    []float64       `json:"size"`
	Preset  *string         `json:"preset"`
	XRay    *bool           `json:"xray"`
	Concept *float64        `json:"concept"`
	Fit     *string         `json:"fit"`
	Figure  *bool           `json:"figure"`
	Line    []LineMember    `json:"line"`
	Member  *int            `json:"member"`
	Stand   *Stand          `json:"stand"`
	Legacy  json.RawMessage `json:"legacy"`
}

// Pose is the pose a note was written at: the clip and the time in it, in
// seconds, whether the look's rules drive the shapes (rules) or the owner
// set them by hand (manual), and the weights, 0 to 1, of the shapes set by
// hand by name: under the rules, the shapes the rules leave alone.
type Pose struct {
	Clip   string             `json:"clip"`
	Time   *float64           `json:"time"`
	Shapes string             `json:"shapes"`
	Morphs map[string]float64 `json:"morphs"`
}

// Stand is the stand of trees a view showed around the model: how many
// trees, where each level after the first starts (metres from the model),
// the seed that places them and whether they sway in the wind.
type Stand struct {
	Count *int      `json:"count"`
	From  []float64 `json:"from"`
	Seed  *int      `json:"seed"`
	Sway  *bool     `json:"sway"`
}

// Page is the page a pin in a compare panel was made on: an asset's slug
// and version number.
type Page struct {
	Asset   string `json:"asset"`
	Version int    `json:"version"`
}

// Screenshot is a Screenshot: its picture's size and the panels in it. Its
// marks are in its root comment's data (Marks).
type Screenshot struct {
	Image  []float64 `json:"image"`
	Panels []Panel   `json:"panels"`
}

// Panel is a panel of a Screenshot: its label, the asset, version, file
// role, LOD level (as View's) and render profile it showed, and on a
// lineup its members in order (Line: each member's asset, version and the
// role it drew), which a mark on a member names by its index (Mark.Member).
type Panel struct {
	Label   string          `json:"label"`
	Asset   string          `json:"asset"`
	Version int             `json:"version"`
	Role    string          `json:"role"`
	Level   string          `json:"level,omitempty"`
	Profile json.RawMessage `json:"profile"`
	Line    []LineMember    `json:"line"`
}

// Adjust is an Adjust, in its anchor's fields: whether a part's partner
// (the parts file's mirror) mirrors its change, and each part it changes by
// its name.
type Adjust struct {
	Mirror *bool                 `json:"mirror"`
	Parts  map[string]AdjustPart `json:"parts"`
}

// AdjustPart is a part's change: its pivot and its move in glTF's and
// Blender's axes, its turn as quaternions [x, y, z, w] in both and as
// Blender's XYZ Euler angles in degrees (parts.EulerXYZDeg), and its size.
type AdjustPart struct {
	PivotGLTF    []float64 `json:"pivot_gltf"`
	PivotBlender []float64 `json:"pivot_blender"`
	TGLTF        []float64 `json:"t_gltf"`
	TBlender     []float64 `json:"t_blender"`
	QGLTF        []float64 `json:"q_gltf"`
	QBlender     []float64 `json:"q_blender"`
	EulerBlender []float64 `json:"euler_blender_deg"`
	Scale        *float64  `json:"scale"`
}

// Parse decodes a model anchor into Anchor's fields alone. A field Anchor
// does not have, at any level, a value of the wrong type, a field named in
// other letters than its own or a name given twice in one object
// (StrictFault, so a client meshHash hides nowhere) is refused with a
// store.ErrInvalid that says so; Parse checks nothing else (Check does).
func Parse(raw json.RawMessage) (Anchor, error) {
	var a Anchor
	if wrong := StrictFault(raw, &a); wrong != "" {
		return Anchor{}, refuse(wrong)
	}
	return a, nil
}

// Role is the role of the file the anchor's spot is on: its view's, else
// fileRole (the thread's), else model.
func (a Anchor) Role(fileRole string) string {
	var view string
	if a.View != nil {
		view = a.View.Role
	}
	return cmp.Or(view, fileRole, "model")
}

// Marks are a Screenshot's marks, its root comment's data, in the pixels
// of its picture (the anchor's screenshot.image): its numbered pins and its
// shapes.
type Marks struct {
	Pins   []Mark  `json:"pins"`
	Shapes []Shape `json:"shapes"`
}

// Mark is a numbered pin of a Screenshot: its number, its point on the
// picture, its text, its panel (an index into the Screenshot's panels,
// from 0; PanelOf), on a lineup the member it is on (an index into that
// panel's line, from 0) and its hit on that panel's model, or that member's,
// in its own space; nil off the model.
type Mark struct {
	N      int       `json:"n"`
	Screen []float64 `json:"screen"`
	Text   string    `json:"text"`
	Panel  *int      `json:"panel"`
	Member *int      `json:"member"`
	Pin    *Pin      `json:"pin"`
}

// Shape is a mark of a Screenshot, of one of shapePoints' types: its
// points [x, y], and a text's words.
type Shape struct {
	Type   string      `json:"type"`
	Points [][]float64 `json:"points"`
	Text   string      `json:"text"`
}

// ParseMarks are the marks of a Screenshot's data, read as far as they
// have Marks' shape: none for no data. CheckScreenshotData checks them.
func ParseMarks(data json.RawMessage) Marks {
	var m Marks
	_ = json.Unmarshal(data, &m) // what is not of the shape is left out
	return m
}

// PanelOf is where a mark was made, by its panel (the index of one of the
// Screenshot's panels) and, on a lineup, its member (the index of one of
// that panel's line): the version's number (0 for the thread's own) and the
// file's role (role when the panel names none; a member's, model unless it
// names one), and false for a panel or member of another asset than slug's,
// whose spot it is. A mark on no panel of the list is on the thread's
// version and file; one on no member of its panel's line, on its panel's.
func (s Screenshot) PanelOf(i, member *int, slug, role string) (int, string, bool) {
	if i == nil || *i < 0 || *i >= len(s.Panels) {
		return 0, role, true
	}
	panel := s.Panels[*i]
	if member != nil && *member >= 0 && *member < len(panel.Line) {
		m := panel.Line[*member]
		if m.Asset != slug {
			return 0, "", false
		}
		return m.Version, cmp.Or(m.Role, "model"), true
	}
	if panel.Asset != "" && panel.Asset != slug {
		return 0, "", false
	}
	return panel.Version, cmp.Or(panel.Role, role), true
}

// refusal is a model anchor, or a Screenshot's data, refused: a
// store.ErrInvalid that says what is wrong with it.
type refusal string

func (r refusal) Error() string { return string(r) }
func (refusal) Unwrap() error   { return store.ErrInvalid }

// refuse refuses a model anchor, saying what is wrong with it.
func refuse(what string) error {
	return refusal("model anchor: " + what)
}

// refuseData refuses a Screenshot's data, saying what is wrong with it.
func refuseData(what string) error {
	return refusal("screenshot data: " + what)
}
