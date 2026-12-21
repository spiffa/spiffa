package lod_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/lod"
	"github.com/spiffa/spiffa/internal/parts"
)

func TestMain(m *testing.M) { os.Exit(derivetest.Run(m)) }

// glbJSON is a glTF's JSON with one mesh per named node: a root node per
// name, and for "child:parent" a node child under parent. A parent named
// only as one, and a name "-name", are nodes without a mesh.
func glbJSON(names ...string) []byte {
	type node struct {
		Name     string `json:"name"`
		Mesh     *int   `json:"mesh,omitempty"`
		Children []int  `json:"children,omitempty"`
	}
	var nodes []node
	var meshes []struct{}
	index := map[string]int{}
	add := func(name string) int {
		if i, ok := index[name]; ok {
			return i
		}
		index[name] = len(nodes)
		nodes = append(nodes, node{Name: name})
		return len(nodes) - 1
	}
	roots := []int{}
	for _, spec := range names {
		if name, ok := strings.CutPrefix(spec, "-"); ok {
			add(name)
			continue
		}
		name, parent, nested := strings.Cut(spec, ":")
		i := add(name)
		mesh := len(meshes)
		meshes = append(meshes, struct{}{})
		nodes[i].Mesh = &mesh
		if nested {
			p := add(parent)
			nodes[p].Children = append(nodes[p].Children, i)
		}
	}
	child := map[int]bool{}
	for _, n := range nodes {
		for _, c := range n.Children {
			child[c] = true
		}
	}
	for i := range nodes {
		if !child[i] {
			roots = append(roots, i)
		}
	}
	raw, err := json.Marshal(map[string]any{
		"asset": map[string]string{"version": "2.0"}, "scene": 0,
		"scenes": []any{map[string]any{"nodes": roots}}, "nodes": nodes, "meshes": meshes,
	})
	if err != nil {
		panic(err)
	}
	return raw
}

func num(v float64) *float64 { return &v }

// carFiles is a version with one file, model, holding body, body_far,
// wheel_a and wheel_b.
func carFiles() []lod.File {
	return []lod.File{{Role: "model", JSON: glbJSON("body", "body_far", "wheel_a", "wheel_b")}}
}

// carLevels are Model (body and the wheels) and Far (body_far and the
// wheels, from 14 m) on carFiles.
func carLevels() []lod.Level {
	return []lod.Level{
		{Key: "model", File: "model", Nodes: []string{"body", "wheel_*"}},
		{Key: "lod:far", File: "model", Nodes: []string{"body_far", "wheel_*"}, From: num(14)},
	}
}

// brief is a level's key, file and nodes, which the tests compare.
type brief struct {
	Key, File string
	Nodes     []string
}

func briefs(levels []lod.Level) []brief {
	out := []brief{}
	for _, l := range levels {
		out = append(out, brief{l.Key, l.File, l.Nodes})
	}
	return out
}

func TestCheckFillsPaths(t *testing.T) {
	got, err := lod.Check(carLevels(), carFiles())
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"body", "wheel_a", "wheel_b"}, {"body_far", "wheel_a", "wheel_b"}}
	for i, l := range got {
		if !reflect.DeepEqual(l.Paths, want[i]) {
			t.Errorf("level %s: paths %q, want %q", l.Key, l.Paths, want[i])
		}
	}
	if *got[1].From != 14 {
		t.Errorf("from %v, want 14", *got[1].From)
	}
}

func TestCheckRefuses(t *testing.T) {
	model := func(nodes ...string) lod.Level { return lod.Level{Key: "model", File: "model", Nodes: nodes} }
	far := func(nodes ...string) lod.Level { return lod.Level{Key: "lod:far", File: "model", Nodes: nodes} }
	many := []lod.Level{model("body")}
	for i := range 8 {
		many = append(many, lod.Level{Key: "lod:" + string(rune('a'+i)), File: "model", Nodes: []string{"body_far"}})
	}
	files := []lod.File{{Role: "model", JSON: glbJSON("body", "body_far", "wheel_a", "-frame")}}
	cases := []struct {
		name   string
		levels []lod.Level
		want   string
	}{
		{"a pattern matching nothing", []lod.Level{model("body"), far("roof")}, "level lod:far: pattern roof matches no node of model"},
		{"a first key other than model", []lod.Level{far("body")}, "the first level's key is model"},
		{"a key twice", []lod.Level{model("body"), far("body_far"), far("wheel_a")}, "level keys must be unique: lod:far"},
		{"from falling", []lod.Level{
			model("body"),
			{Key: "lod:far", File: "model", Nodes: []string{"body_far"}, From: num(14)},
			{Key: "lod:2", File: "model", Nodes: []string{"wheel_a"}, From: num(10)},
		}, "level lod:2: from must rise level by level"},
		{"size rising", []lod.Level{
			model("body"),
			{Key: "lod:far", File: "model", Nodes: []string{"body_far"}, Size: num(0.1)},
			{Key: "lod:2", File: "model", Nodes: []string{"wheel_a"}, Size: num(0.2)},
		}, "level lod:2: size must fall level by level"},
		{"a file the version lacks", []lod.Level{model("body"), {Key: "lod:9", File: "lod:9"}}, "level lod:9: lod:9 is no .glb of this version"},
		{"nine levels", many, "at most 8 levels"},
		{"a level without a mesh", []lod.Level{model("body"), far("frame")}, "level lod:far shows no mesh"},
		{"a key without lod:", []lod.Level{model("body"), {Key: "far", File: "model", Nodes: []string{"body_far"}}}, "level far: keys are model or lod:<name>"},
		{"an empty lod: name", []lod.Level{model("body"), {Key: "lod:", File: "model", Nodes: []string{"body_far"}}}, "level lod:: keys are model or lod:<name>"},
		{"a file level keyed by another role", []lod.Level{model("body"), {Key: "lod:2", File: "lod:far"}}, "level lod:2: a file level's key is its file's role"},
		{"a first file level of another file", []lod.Level{{Key: "model", File: "lod:far"}}, "level model: a file level's key is its file's role"},
		{"one file twice as a whole", []lod.Level{{Key: "model", File: "model"}, {Key: "lod:far", File: "model"}}, "level lod:far: a file level's key is its file's role"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := lod.Check(c.levels, files)
			if err == nil || err.Error() != c.want {
				t.Errorf("error %v, want %q", err, c.want)
			}
		})
	}
}

func TestPatternMatchesSegmentOrPath(t *testing.T) {
	files := []lod.File{{Role: "model", JSON: glbJSON("wheel_a:car", "wheel_b:car", "body:car", "door:body", "wheel_c")}}
	cases := []struct {
		pattern string
		want    []string
	}{
		{"wheel_*", []string{"car/wheel_a", "car/wheel_b", "wheel_c"}},
		{"car/wheel_a", []string{"car/wheel_a"}},
		{"body", []string{"car/body", "car/body/door"}},
	}
	for _, c := range cases {
		got, err := lod.Check([]lod.Level{{Key: "model", File: "model", Nodes: []string{c.pattern}}}, files)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got[0].Paths, c.want) {
			t.Errorf("%s: paths %q, want %q", c.pattern, got[0].Paths, c.want)
		}
	}
}

func TestDetectNamePairs(t *testing.T) {
	cases := []struct {
		name   string
		nodes  []string
		source string
		want   []brief
	}{
		{"near and far", []string{"body", "body_far", "wheel_a"}, "detected",
			[]brief{{"model", "model", []string{"body"}}, {"lod:far", "model", []string{"body_far"}}}},
		{"near, mid and far", []string{"x", "x_mid", "x_far"}, "detected",
			[]brief{{"model", "model", []string{"x"}}, {"lod:mid", "model", []string{"x_mid"}}, {"lod:far", "model", []string{"x_far"}}}},
		{"numbered", []string{"rock_LOD0", "rock_LOD1", "rock_LOD2"}, "detected",
			[]brief{{"model", "model", []string{"rock_LOD0"}}, {"lod:1", "model", []string{"rock_LOD1"}}, {"lod:2", "model", []string{"rock_LOD2"}}}},
		{"one body", []string{"body"}, "files", []brief{{"model", "model", nil}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			set := lod.Detect([]lod.File{{Role: "model", JSON: glbJSON(c.nodes...)}})
			if set.Source != c.source {
				t.Errorf("source %q, want %q", set.Source, c.source)
			}
			if got := briefs(set.Levels); !reflect.DeepEqual(got, c.want) {
				t.Errorf("levels %v, want %v", got, c.want)
			}
			for _, l := range set.Levels {
				if l.From != nil || l.Size != nil {
					t.Errorf("level %s has a switch rule", l.Key)
				}
			}
			if len(set.Warnings) != 0 {
				t.Errorf("warnings %q", set.Warnings)
			}
		})
	}
}

func TestDetectMSFTLod(t *testing.T) {
	gltf := func(inScene ...int) []byte {
		roots, err := json.Marshal(inScene)
		if err != nil {
			t.Fatal(err)
		}
		return []byte(`{"asset": {"version": "2.0"}, "scene": 0, "scenes": [{"nodes": ` + string(roots) + `}],
			"nodes": [
				{"name": "a", "mesh": 0, "extensions": {"MSFT_lod": {"ids": [1]}}},
				{"name": "a_low", "mesh": 1}
			],
			"meshes": [{}, {}]}`)
	}
	set := lod.Detect([]lod.File{{Role: "model", JSON: gltf(0, 1)}})
	want := []brief{{"model", "model", []string{"a"}}, {"lod:1", "model", []string{"a_low"}}}
	if got := briefs(set.Levels); set.Source != "detected" || !reflect.DeepEqual(got, want) || len(set.Warnings) != 0 {
		t.Errorf("in the scene: %s %v %q, want detected %v", set.Source, got, set.Warnings, want)
	}
	set = lod.Detect([]lod.File{{Role: "model", JSON: gltf(0)}})
	want = []brief{{"model", "model", nil}}
	warnings := []string{"MSFT_lod levels outside the scene are not drawn: a_low"}
	if got := briefs(set.Levels); !reflect.DeepEqual(got, want) || !reflect.DeepEqual(set.Warnings, warnings) {
		t.Errorf("outside the scene: %v %q, want %v %q", got, set.Warnings, want, warnings)
	}
}

func TestDetectSkipsKeysThatAreFiles(t *testing.T) {
	set := lod.Detect([]lod.File{
		{Role: "model", JSON: glbJSON("body", "body_far")},
		{Role: "lod:far", JSON: glbJSON("body_far")},
	})
	want := []brief{{"model", "model", nil}, {"lod:far", "lod:far", nil}}
	if got := briefs(set.Levels); !reflect.DeepEqual(got, want) {
		t.Errorf("levels %v, want %v", got, want)
	}
	if set.Source != "files" {
		t.Errorf("source %q, want files", set.Source)
	}
	warnings := []string{"detected levels in model skipped: lod:far is a file of this version"}
	if !reflect.DeepEqual(set.Warnings, warnings) {
		t.Errorf("warnings %q, want %q", set.Warnings, warnings)
	}
}

func TestVisibleKeepsSharedNodes(t *testing.T) {
	set := lod.Resolve(carLevels(), carFiles())
	if set.Source != "registered" {
		t.Fatalf("source %q, want registered", set.Source)
	}
	all := []string{"body", "body_far", "wheel_a", "wheel_b"}
	for shown, want := range map[string][]string{"model": {"body_far"}, "lod:far": {"body"}} {
		if got := lod.Hidden(set, shown, "model", all); !reflect.DeepEqual(got, want) {
			t.Errorf("%s shown: hidden %q, want %q", shown, got, want)
		}
	}
	files := []lod.File{{Role: "model", JSON: glbJSON("body")}, {Role: "lod:far", JSON: glbJSON("body_far")}}
	plain := lod.Resolve(nil, files)
	for _, shown := range []string{"model", "lod:far"} {
		for _, f := range files {
			if got := lod.Hidden(plain, shown, f.Role, all); len(got) != 0 {
				t.Errorf("files, %s shown: %s hides %q", shown, f.Role, got)
			}
		}
	}
}

func TestResolveDetectsWhenStoredLevelsRefused(t *testing.T) {
	files := []lod.File{{Role: "model", JSON: glbJSON("body", "body_far")}}
	set := lod.Resolve(carLevels(), files) // wheel_* matches no node of these files
	want := []brief{{"model", "model", []string{"body"}}, {"lod:far", "model", []string{"body_far"}}}
	if got := briefs(set.Levels); set.Source != "detected" || !reflect.DeepEqual(got, want) {
		t.Errorf("%s %v, want detected %v", set.Source, got, want)
	}
	warnings := []string{"level model: pattern wheel_* matches no node of model"}
	if !reflect.DeepEqual(set.Warnings, warnings) {
		t.Errorf("warnings %q, want %q", set.Warnings, warnings)
	}
}

func TestName(t *testing.T) {
	for _, c := range []struct {
		level lod.Level
		want  string
	}{
		{lod.Level{Key: "model"}, "Model"},
		{lod.Level{Key: "lod:mid"}, "Mid"},
		{lod.Level{Key: "lod:far"}, "Far"},
		{lod.Level{Key: "lod:2"}, "2"},
		{lod.Level{Key: "model", Label: "Near"}, "Near"},
	} {
		if got := lod.Name(c.level); got != c.want {
			t.Errorf("Name(%+v) = %q, want %q", c.level, got, c.want)
		}
	}
}

func TestFixtureBodies(t *testing.T) {
	f, err := os.Open(filepath.Join(derivetest.Fixtures(t), "bodies.glb"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	raw, err := parts.ReadGLBJSON(f)
	if err != nil {
		t.Fatal(err)
	}
	set := lod.Detect([]lod.File{{Role: "model", JSON: raw}})
	want := []brief{{"model", "model", []string{"body"}}, {"lod:far", "model", []string{"body_far"}}}
	if got := briefs(set.Levels); set.Source != "detected" || !reflect.DeepEqual(got, want) {
		t.Errorf("%s %v, want detected %v", set.Source, got, want)
	}
}
