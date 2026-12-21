package parts_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/parts"
	"github.com/spiffa/spiffa/internal/testenv"
)

func TestMain(m *testing.M) {
	os.Exit(derivetest.Run(m))
}

// statsNodes are the node paths stats.mjs, the one source of the node-path
// rule, lists for the meshes of the GLB at path.
func statsNodes(t *testing.T, path string) []string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "stats.json")
	if said, err := exec.Command(testenv.Tool(t, "node"), filepath.Join(derivetest.Dir(), "stats.mjs"), path, out).CombinedOutput(); err != nil {
		t.Fatalf("node stats.mjs %s: %v (run make derive in the checkout)\n%s", filepath.Base(path), err, said)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var stats struct {
		Meshes []struct {
			Node string `json:"node"`
		} `json:"meshes"`
	}
	if err := json.Unmarshal(data, &stats); err != nil {
		t.Fatal(err)
	}
	var nodes []string
	for _, m := range stats.Meshes {
		nodes = append(nodes, m.Node)
	}
	return nodes
}

// A GLB's node paths are stats.mjs's, in node order. stats lists the nodes
// that have a mesh: every node of names.glb's default scene has one (its
// nodes orphan and elsewhere, outside that scene, have no path), while
// parts-v1's root, figure, has none.
func TestGLBNodePathsMatchStats(t *testing.T) {
	for _, c := range []struct {
		file     string
		meshless []string // the nodes with a path but no mesh, first in node order
	}{
		{"names.glb", nil},
		{"parts-v1.glb", []string{"figure"}},
	} {
		path := filepath.Join(derivetest.Fixtures(t), c.file)
		got, err := parts.GLBNodePaths(path)
		if err != nil {
			t.Fatalf("%s: %v", c.file, err)
		}
		if want := slices.Concat(c.meshless, statsNodes(t, path)); !slices.Equal(got, want) {
			t.Errorf("the node paths of %s = %q, want stats.mjs's %q", c.file, got, want)
		}
	}
}

// glb is a GLB's 12-byte header and its JSON chunk of gltf, a header that
// says a binary chunk of bin bytes follows, which it leaves out.
func glb(gltf string, bin int) []byte {
	data := []byte(gltf)
	for len(data)%4 != 0 {
		data = append(data, ' ')
	}
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, []uint32{0x46546C67, 2, uint32(12 + 8 + len(data) + 8 + bin), uint32(len(data)), 0x4E4F534A})
	b.Write(data)
	return b.Bytes()
}

// unread fails the test on any read: the binary chunk a GLB reader must
// never read.
type unread struct{ t *testing.T }

func (u unread) Read([]byte) (int, error) {
	u.t.Error("the binary chunk was read")
	return 0, errors.New("the binary chunk is not to be read")
}

// The node-path rule from a GLB's JSON alone: the default scene (scene,
// else scene 0) has the paths; a name siblings share, or none, takes the
// node's index; a node outside the scene, also one named as a root, is no
// sibling and has no path. The binary chunk is never read.
func TestReadGLBNodePaths(t *testing.T) {
	for _, c := range []struct {
		name, gltf string
		want       []string
	}{
		{"the default scene's tree, siblings named alike, an unnamed node, a node outside it named as a root",
			`{"scene": 1, "scenes": [{"nodes": [5]}, {"nodes": [2, 0, 4, 3]}], "nodes": [{"name": "Solo", "children": [1]}, {"name": "Part"},
			{"name": "Cube.001"}, {"name": "Cube.001"}, {}, {"name": "Solo"}]}`,
			[]string{"Solo", "Solo/Part", "Cube.001#2", "Cube.001#3", "#4"}},
		{"scene 0 when the file names none", `{"scenes": [{"nodes": [1]}, {"nodes": [0]}], "nodes": [{"name": "a"}, {"name": "b"}]}`, []string{"b"}},
		{"no scene, no paths", `{"nodes": [{"name": "a"}]}`, []string{}},
	} {
		got, err := parts.ReadGLBNodePaths(io.MultiReader(bytes.NewReader(glb(c.gltf, 1<<20)), unread{t}))
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, %v, want %q", c.name, got, err, c.want)
		}
	}
	corrupt, err := os.ReadFile(filepath.Join(derivetest.Fixtures(t), "corrupt.glb"))
	if err != nil {
		t.Fatal(err)
	}
	wrongMagic := glb(`{}`, 0)
	copy(wrongMagic, "gltf")
	versionOne := glb(`{}`, 0)
	versionOne[4] = 1
	var tooLong bytes.Buffer
	_ = binary.Write(&tooLong, binary.LittleEndian, []uint32{0x46546C67, 2, 1 << 30, 64<<20 + 4, 0x4E4F534A})
	for _, c := range []struct {
		name   string
		data   io.Reader
		reason string
	}{
		{"an empty file", bytes.NewReader(nil), "not a GLB: it has no GLB header"},
		{"a header cut short", bytes.NewReader(glb(`{}`, 0)[:10]), "not a GLB: it has no GLB header"},
		{"a JSON chunk over 64 MB, never read", io.MultiReader(&tooLong, unread{t}), "not a GLB: its JSON chunk says it holds 67108868 bytes; Spiffa reads at most 64 MB"},
		{"another magic", bytes.NewReader(wrongMagic), "not a GLB: it does not start with glTF"},
		{"version 1", bytes.NewReader(versionOne), "not a GLB: version 1; Spiffa reads version 2"},
		{"a cut JSON chunk", bytes.NewReader(corrupt), "not a GLB: its JSON chunk is cut short"},
		{"JSON of another shape", bytes.NewReader(glb(`{"nodes": {"name": "a"}}`, 0)), "not a GLB: its JSON:"},
		{"a node index out of range", bytes.NewReader(glb(`{"scenes": [{"nodes": [0, 2]}], "nodes": [{"name": "a"}]}`, 0)),
			"not a GLB: its scene lists node 2, which it does not have"},
		{"a scene index out of range", bytes.NewReader(glb(`{"scene": 1, "scenes": [{"nodes": []}]}`, 0)), "not a GLB: its scene 1 is not in it"},
		{"a node in its own tree", bytes.NewReader(glb(`{"scenes": [{"nodes": [0]}], "nodes": [{"name": "a", "children": [1]}, {"name": "b", "children": [0]}]}`, 0)),
			"not a GLB: node 0 is in its scene twice"},
	} {
		got, err := parts.ReadGLBNodePaths(c.data)
		if !errors.Is(err, parts.ErrNotGLB) || !strings.HasPrefix(err.Error(), c.reason) {
			t.Errorf("%s: %q, %v, want an ErrNotGLB %q", c.name, got, err, c.reason)
		}
	}
}

// A chain of nested nodes with long names, whose paths would add up to
// gigabytes (each repeats its parents'), is a file that is no GLB Spiffa
// reads, refused before it takes that memory.
func TestNodePathsOfDeepChainIsBounded(t *testing.T) {
	name := strings.Repeat("n", 500)
	var b strings.Builder
	b.WriteString(`{"scenes": [{"nodes": [0]}], "nodes": [`)
	const depth = 3000
	for i := range depth {
		if i > 0 {
			b.WriteString(",")
		}
		if i < depth-1 {
			fmt.Fprintf(&b, `{"name": "%s%d", "children": [%d]}`, name, i, i+1)
		} else {
			fmt.Fprintf(&b, `{"name": "%s%d"}`, name, i)
		}
	}
	b.WriteString("]}")
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got, err := parts.NodePathsOf([]byte(b.String()))
	runtime.ReadMemStats(&after)
	if !errors.Is(err, parts.ErrNotGLB) || !strings.Contains(err.Error(), "node paths") {
		t.Errorf("a 3000-deep chain of 500-character names: %d paths, %v, want an ErrNotGLB about its node paths", len(got), err)
	}
	if alloc := (after.TotalAlloc - before.TotalAlloc) >> 20; alloc > 512 {
		t.Errorf("reading it took %d MB", alloc)
	}
}

// A file that cannot be read is the read's error, not a file that is no
// GLB: a folder, a disk that fails in the header or in the JSON chunk.
func TestGLBReadErrorsPassThrough(t *testing.T) {
	if _, err := parts.GLBNodePaths(t.TempDir()); err == nil || errors.Is(err, parts.ErrNotGLB) {
		t.Errorf("the node paths of a folder: %v, want the read's error", err)
	}
	failed := errors.New("input/output error")
	for name, r := range map[string]io.Reader{
		"in the header":     iotest.ErrReader(failed),
		"in the JSON chunk": io.MultiReader(bytes.NewReader(glb(`{"nodes": []}`, 0)[:24]), iotest.ErrReader(failed)),
	} {
		if _, err := parts.ReadGLBNodePaths(r); !errors.Is(err, failed) || errors.Is(err, parts.ErrNotGLB) {
			t.Errorf("a read that fails %s: %v, want the read's error", name, err)
		}
	}
}

// figure are parts-v1's node paths, with two nodes of one name in other
// branches and two siblings of one name.
var figure = []string{"figure", "figure/body", "figure/head", "figure/hand_L", "figure/hand_R", "figure/shoe_L", "figure/shoe_R",
	"left/hand", "right/hand", "Cube.001#7", "Cube.001#9"}

// partsWith is a parts file of the shoes, with each change made: a field
// set to nil is left out.
func partsWith(t *testing.T, top map[string]any, shoeL map[string]any) []byte {
	t.Helper()
	shoe := map[string]any{"name": "shoe_L", "nodes": []string{"shoe_L"}, "pivot": []float64{0.1, 0.08, 0}, "axes": "pca", "mirror": "shoe_R"}
	file := map[string]any{"spiffaParts": 1, "mirrorX": true, "parts": []any{shoe,
		map[string]any{"name": "shoe_R", "nodes": []string{"figure/shoe_R"}, "pivot": []float64{-0.1, 0.08, 0}, "axes": "pca", "mirror": "shoe_L"}}}
	change(file, top)
	change(shoe, shoeL)
	raw, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// change sets each field of changes in object, and leaves out those set
// to nil.
func change(object, changes map[string]any) {
	for field, value := range changes {
		if value == nil {
			delete(object, field)
		} else {
			object[field] = value
		}
	}
}

// part is a part of a parts file, with its mirror ("" for none) and nodes.
func part(name, mirror string, nodes ...string) map[string]any {
	p := map[string]any{"name": name, "nodes": nodes, "pivot": []float64{0, 0, 0}, "axes": "body"}
	if mirror != "" {
		p["mirror"] = mirror
	}
	return p
}

// A parts file is taken when its shape is version 1's, its mirrors pair
// parts that name each other, and each node is a node path of the model,
// or a name that is the last segment of exactly one, in one part and
// listed once; anything else is refused, naming the part and the node.
func TestCheck(t *testing.T) {
	dir := derivetest.Fixtures(t)
	fixture, err := os.ReadFile(filepath.Join(dir, "parts.json"))
	if err != nil {
		t.Fatal(err)
	}
	v1, err := parts.GLBNodePaths(filepath.Join(dir, "parts-v1.glb"))
	if err != nil {
		t.Fatal(err)
	}
	if err := parts.Check(fixture, v1); err != nil {
		t.Errorf("fixtures.mjs's parts.json on parts-v1.glb: %v", err)
	}
	for _, c := range []struct {
		name    string
		raw     []byte
		refused string // the error; "" when the file is taken
	}{
		{"names and a path", partsWith(t, nil, nil), ""},
		{"no mirrors, mirrorX left out", partsWith(t, map[string]any{"mirrorX": nil, "parts": []any{part("shoe_L", "", "shoe_L"), part("shoe_R", "", "figure/shoe_R")}}, nil), ""},
		{"a node in another branch by its path", partsWith(t, nil, map[string]any{"nodes": []string{"left/hand", "Cube.001#9"}}), ""},

		{"not JSON", []byte(`{"spiffaParts": 1,`), "the parts file is not JSON"},
		{"a list", []byte(`[]`), "the parts file is not an object"},
		{"null", []byte(`null`), "the parts file is not an object"},
		{"an unknown field", partsWith(t, map[string]any{"colour": "red"}, nil), `unknown field "colour"`},
		{"an unknown field of a part", partsWith(t, nil, map[string]any{"size": 2}), `unknown field "size"`},
		{"another version", partsWith(t, map[string]any{"spiffaParts": 2}, nil), "spiffaParts: give 1, the parts file's version"},
		{"no version", partsWith(t, map[string]any{"spiffaParts": nil}, nil), "spiffaParts: give 1, the parts file's version"},
		{"no parts", partsWith(t, map[string]any{"parts": []any{}}, nil), "parts: give at least one part"},
		{"a part without a name", partsWith(t, nil, map[string]any{"name": nil}), "part 1: give its name"},
		{"two parts of one name", partsWith(t, nil, map[string]any{"name": "shoe_R"}), "part shoe_R: another part has that name"},
		{"a part without nodes", partsWith(t, nil, map[string]any{"nodes": []string{}}), "part shoe_L: give its nodes"},
		{"an empty node", partsWith(t, nil, map[string]any{"nodes": []string{"shoe_L", ""}}), "part shoe_L: nodes: give each node's path or name"},
		{"a pivot of 2 numbers", partsWith(t, nil, map[string]any{"pivot": []float64{0.1, 0.08}}), "part shoe_L: pivot: give 3 numbers"},
		{"a pivot that is no numbers", partsWith(t, nil, map[string]any{"pivot": "middle"}), "parts.0.pivot is the wrong type of value"},
		{"no axes", partsWith(t, nil, map[string]any{"axes": nil}), "part shoe_L: axes: give pca or body"},
		{"other axes", partsWith(t, nil, map[string]any{"axes": "spin"}), "part shoe_L: axes: give pca or body"},
		{"a mirror that is no part", partsWith(t, nil, map[string]any{"mirror": "shoe_X"}), "part shoe_L: mirror: no part is named shoe_X"},
		{"a part its own mirror", partsWith(t, nil, map[string]any{"mirror": "shoe_L"}), "part shoe_L: mirror: give another part"},
		{"a mirror that does not name the part back", partsWith(t, map[string]any{"parts": []any{part("shoe_L", "shoe_R", "shoe_L"),
			part("shoe_R", "hand_L", "shoe_R"), part("hand_L", "", "hand_L")}}, nil),
			"part shoe_L: mirror: part shoe_R's mirror is not shoe_L; a pair names each other"},
		{"two parts of one mirror", partsWith(t, map[string]any{"parts": []any{part("shoe_L", "shoe_R", "shoe_L"),
			part("shoe_R", "shoe_L", "shoe_R"), part("hand_L", "shoe_R", "hand_L")}}, nil),
			"part hand_L: mirror: part shoe_R's mirror is not hand_L; a pair names each other"},
		{"a node listed twice, by its name and its path", partsWith(t, nil, map[string]any{"nodes": []string{"shoe_L", "figure/shoe_L"}}),
			"part shoe_L, node figure/shoe_L: the part lists that node twice"},
		{"a node in two parts", partsWith(t, nil, map[string]any{"nodes": []string{"shoe_L", "shoe_R"}}),
			"part shoe_R, node figure/shoe_R: part shoe_L has that node; a node is in one part"},
		{"a name the model has not", partsWith(t, nil, map[string]any{"nodes": []string{"shoe_X"}}),
			"part shoe_L, node shoe_X: the model has no node of that path or name"},
		{"a path the model has not", partsWith(t, nil, map[string]any{"nodes": []string{"figure/shoe_X"}}),
			"part shoe_L, node figure/shoe_X: the model has no node of that path or name"},
		{"a name of a node's own, not a path", partsWith(t, nil, map[string]any{"nodes": []string{"left/shoe_L"}}),
			"part shoe_L, node left/shoe_L: the model has no node of that path or name"},
		{"a name of two nodes in other branches", partsWith(t, nil, map[string]any{"nodes": []string{"hand"}}),
			"part shoe_L, node hand: 2 nodes of the model have that name; give its path: left/hand, right/hand"},
		{"a name two siblings share", partsWith(t, nil, map[string]any{"nodes": []string{"Cube.001"}}),
			"part shoe_L, node Cube.001: 2 nodes of the model have that name; give its path: Cube.001#7, Cube.001#9"},
	} {
		err := parts.Check(c.raw, figure)
		switch {
		case c.refused == "" && err != nil:
			t.Errorf("%s: %v, want it taken", c.name, err)
		case c.refused != "" && (err == nil || err.Error() != c.refused):
			t.Errorf("%s: %v, want %q", c.name, err, c.refused)
		}
	}
}

// A node of a parts file is the node path it names: a path of the model's,
// or the one path a name is the last segment of. A name of several nodes,
// or one siblings share, is refused with their paths, and so is one the
// model lacks. Over some of the paths alone, such as those of the nodes
// with a mesh, a name is found among those. The cases are the shared
// fixture's, which the page's resolveNode is tested against too, so Adjust
// finds a part's nodes as the publish check took them.
func TestResolve(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "parts", "nodes.json"))
	if err != nil {
		t.Fatal(err)
	}
	type resolved struct {
		Case    string   `json:"case"`
		Node    string   `json:"node"`
		Paths   []string `json:"paths"`
		Path    string   `json:"path"`    // "" when refused
		Refusal string   `json:"refusal"` // the refusal's words
	}
	var fixture struct {
		Cases []resolved `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(fixture.Cases, func(c resolved) bool { return c.Path == "" }) {
		t.Fatalf("nodes.json: %d cases, none refused", len(fixture.Cases))
	}
	for _, c := range fixture.Cases {
		got, err := parts.Resolve(c.Node, c.Paths)
		switch {
		case c.Path != "" && (got != c.Path || err != nil):
			t.Errorf("%s: Resolve(%s, %q) = %q, %v, want %s", c.Case, c.Node, c.Paths, got, err, c.Path)
		case c.Path == "" && (err == nil || err.Error() != c.Refusal):
			t.Errorf("%s: Resolve(%s, %q) = %q, %v, want %q", c.Case, c.Node, c.Paths, got, err, c.Refusal)
		}
	}
}

// A parts file's nodes by part, as it lists them.
func TestNodes(t *testing.T) {
	got, err := parts.Nodes(partsWith(t, nil, map[string]any{"nodes": []string{"shoe_L", "left/hand"}}))
	if err != nil || len(got) != 2 || !slices.Equal(got["shoe_L"], []string{"shoe_L", "left/hand"}) || !slices.Equal(got["shoe_R"], []string{"figure/shoe_R"}) {
		t.Errorf("Nodes = %q, %v", got, err)
	}
	if _, err := parts.Nodes([]byte(`[]`)); err == nil || err.Error() != "the parts file is not an object" {
		t.Errorf("Nodes of a list: %v", err)
	}
}

// Blender's XYZ Euler angles of each turn in the shared fixture, the one the
// page's eulerXYZDeg is tested against too, within its tolerance.
func TestEulerXYZDegMatchesBlender(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "adjust", "euler-blender.json"))
	if err != nil {
		t.Fatal(err)
	}
	type turn struct {
		Case     string     `json:"case"`
		QBlender [4]float64 `json:"q_blender"`
		Euler    [3]float64 `json:"euler_blender_deg"`
	}
	var fixture struct {
		Tolerance float64 `json:"tolerance"`
		Cases     []turn  `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	gimbal := func(c turn) bool { return strings.HasPrefix(c.Case, "gimbal") }
	if fixture.Tolerance <= 0 || !slices.ContainsFunc(fixture.Cases, gimbal) {
		t.Fatalf("euler-blender.json: tolerance %g, %d cases; want a tolerance and a gimbal case", fixture.Tolerance, len(fixture.Cases))
	}
	for _, c := range fixture.Cases {
		got := parts.EulerXYZDeg(c.QBlender)
		for i := range got {
			if math.Abs(got[i]-c.Euler[i]) > fixture.Tolerance {
				t.Errorf("%s: %v, want Blender's %v", c.Case, got, c.Euler)
				break
			}
		}
	}
}
