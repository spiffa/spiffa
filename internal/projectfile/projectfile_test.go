package projectfile

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/scene"
	"github.com/spiffa/spiffa/internal/testenv"
)

func TestMain(m *testing.M) {
	gittest.Isolate()
	os.Exit(m.Run())
}

func TestParseRefusesUnknownAndBadFields(t *testing.T) {
	for data, field := range map[string]string{
		`{"nmae":"x"}`:           "nmae",
		`{"name":"X Y"}`:         "name",
		`{"assets":"../a.json"}`: "assets",
		`{"profiles":{"three":{"form":"file","path":"a","entry":"b.js"}}}`:               "three",
		`{"useRules":[{"match":"a-*","use":"fun"}]}`:                                     "use",
		`{"useRules":[{"match":"[","use":"game"}]}`:                                      "useRules",
		`{"sceneStyles":{"Town":"s.json"}}`:                                              "sceneStyles",
		`{"profiles":{"p":{"form":"box","path":"a","entry":"b.js"}}}`:                    "form",
		`{"profiles":{"p":{"form":"file","entry":"b.js"}}}`:                              "path",
		`{"profiles":{"p":{"form":"file","path":"a"}}}`:                                  "entry",
		`{"profiles":{"p":{"form":"file","path":"a","entry":"b.js","timeoutSec":1801}}}`: "timeoutSec",
		`{"profiles":{"p":{"form":"file","path":"a","entry":"b.js","kinds":["sound"]}}}`: "kinds",
		`{"profiles":{"p":{"form":"file","path":"a","entry":"b.js","ui":"../ui.json"}}}`: "ui",
		`{"profiles":{"p":{"form":"file","path":"a","entry":"b.js","nope":1}}}`:          "nope",
		// what Spiffa could not use of the module, refused when the file is read
		`{"profiles":{"p":{"form":"file","path":"a","entry":"game.mjs"}}}`:                                        "entry",
		`{"profiles":{"p":{"form":"file","path":"a","entry":"./b.js"}}}`:                                          "entry",
		`{"profiles":{"p":{"form":"folder","path":"a","entry":"b.js","out":"dist/"}}}`:                            "out",
		`{"profiles":{"p":{"form":"folder","path":"a","entry":"b.js","build":["node","b.mjs"]}}}`:                 "out",
		`{"profiles":{"p":{"form":"folder","path":"a","entry":"b.js","build":["node"],"out":"."}}}`:               "out",
		`{"profiles":{"p":{"form":"folder","path":"a","entry":"b.js","build":["n"],"out":"node_modules/x"}}}`:     "node_modules",
		`{"profiles":{"p":{"form":"folder","path":"a","entry":"b.js","build":["n","{copy}"],"out":"o"}}}`:         "{copy}",
		`{"profiles":{"p":{"form":"folder","path":"a","entry":"b.js","build":["n"],"out":"o","args":{"x":"y"}}}}`: "{x}",
		`{"profiles":{"p":{"form":"file","path":"a","entry":"b.js","defaultFor":["["]}}}`:                         "defaultFor",
		`{"profiles":{"p":{"form":"file","path":"a","entry":"b.js","names":{"x":"1bad"}}}}`:                       "1bad",
		`{"profiles":{"p":{"form":"file","path":"a","entry":"b.js","names":{"x":1}}}}`:                            "names",
	} {
		if _, err := Parse([]byte(data)); err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("Parse(%s) = %v, want an error naming %s", data, err, field)
		}
	}
}

func TestParseKeepsGoodFieldsAndDefaultsAssets(t *testing.T) {
	s, err := Parse([]byte(`{"name":"demo","roots":["~/a"],"profiles":{"p":{"form":"folder","path":"r","entry":"i.js",
		"timeoutSec":60,"kinds":["model","scene"],"ui":{"tabs":1}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "demo" || s.Assets != "assets.json" || s.Profiles["p"].TimeoutSec != 60 || string(s.Profiles["p"].UI) != `{"tabs":1}` {
		t.Fatalf("Parse = %+v", s)
	}
}

// volume is the drive of the tests' folders on Windows, whose absolute paths
// name one; "" elsewhere.
var volume = filepath.VolumeName(os.TempDir())

func TestResolve(t *testing.T) {
	for p, want := range map[string]string{
		"~/x":               "/home/u/x",
		volume + "/a/../b/": "/b",
		"tools/s":           "/repo/tools/s",
		"../other":          "/other",
	} {
		if got, err := Resolve(volume+"/repo", volume+"/home/u", p); err != nil || got != filepath.FromSlash(volume+want) {
			t.Errorf("Resolve(%q) = %q, %v, want %q", p, got, err, volume+want)
		}
	}
	if _, err := Resolve("/repo", "/home/u", ""); err == nil {
		t.Error("Resolve of an empty path gives no error")
	}
}

func TestReadAtHeadNotTheWorkingTree(t *testing.T) {
	ctx := context.Background()
	r := gittest.New(t)
	r.Commit("GUIDE.md", "one", "guide")
	file := `{"guide":"GUIDE.md"}`
	head := r.Commit(FileName, file, "settings")
	write(t, filepath.Join(r.Dir, "GUIDE.md"), "two")
	write(t, filepath.Join(r.Dir, FileName), `{"guide":"GUIDE.md","name":"x"}`)

	snap, settings, heads, err := Read(ctx, r.Dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	want := Snapshot{File: file, Files: map[string]string{"GUIDE.md": "one"}}
	if !reflect.DeepEqual(snap, want) || settings.Guide != "GUIDE.md" || settings.Name != "" {
		t.Fatalf("Read = %+v, %+v, want %+v", snap, settings, want)
	}
	if !reflect.DeepEqual(heads, map[string]string{r.Dir: head}) {
		t.Fatalf("heads = %v, want %s at %s", heads, r.Dir, head)
	}
}

func TestReadAFileInAnotherRepository(t *testing.T) {
	ctx := context.Background()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	other := gittest.New(t)
	if err := os.Rename(other.Dir, filepath.Join(home, "other")); err != nil {
		t.Fatal(err)
	}
	other = other.Checkout(filepath.Join(home, "other"))
	otherHead := other.Commit("style.json", `{}`, "style")
	write(t, filepath.Join(other.Dir, "style.json"), `{"shapes":5}`)

	r := gittest.New(t)
	mainHead := r.Commit(FileName, `{"sceneStyles":{"town":"~/other/style.json"}}`, "settings")
	snap, settings, heads, err := Read(ctx, r.Dir, home)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Files["~/other/style.json"] != `{}` || settings.SceneStyles["town"] != "~/other/style.json" {
		t.Fatalf("Read = %+v", snap)
	}
	if !reflect.DeepEqual(heads, map[string]string{r.Dir: mainHead, other.Dir: otherHead}) {
		t.Fatalf("heads = %v", heads)
	}

	plain := filepath.Join(home, "plain")
	write(t, filepath.Join(plain, "style.json"), `{}`)
	r.Commit(FileName, `{"sceneStyles":{"town":"~/plain/style.json"}}`, "plain")
	if _, _, _, err := Read(ctx, r.Dir, home); err == nil || !strings.Contains(err.Error(), "outside any git repository") ||
		!strings.Contains(err.Error(), "~/plain/style.json") {
		t.Fatalf("Read of a style in a plain folder = %v", err)
	}
}

func TestReadRefusesAnUncommittedOrBadStyle(t *testing.T) {
	ctx := context.Background()
	r := gittest.New(t)
	write(t, filepath.Join(r.Dir, "style.json"), `{}`)
	r.Commit(FileName, `{"sceneStyles":{"town":"style.json"}}`, "settings")
	if _, _, _, err := Read(ctx, r.Dir, t.TempDir()); err == nil || !strings.Contains(err.Error(), "not committed at HEAD") ||
		!strings.Contains(err.Error(), "style.json") {
		t.Fatalf("Read of an uncommitted style = %v", err)
	}

	r.Commit("style.json", `{"shapes":5}`, "bad style")
	_, parseErr := scene.ParseStyle([]byte(`{"shapes":5}`))
	if _, _, _, err := Read(ctx, r.Dir, t.TempDir()); err == nil || !strings.Contains(err.Error(), parseErr.Error()) {
		t.Fatalf("Read of a bad style = %v, want %v", err, parseErr)
	}
}

func TestReadRefusesAFileOverTheLimit(t *testing.T) {
	r := gittest.New(t)
	r.Commit("GUIDE.md", strings.Repeat("x", MaxFile+1), "big guide")
	r.Commit(FileName, `{"guide":"GUIDE.md"}`, "settings")
	if _, _, _, err := Read(context.Background(), r.Dir, t.TempDir()); err == nil || !strings.Contains(err.Error(), "GUIDE.md") {
		t.Fatalf("Read of a guide over the limit = %v", err)
	}
}

func TestNoFileIsTheDefaults(t *testing.T) {
	r := gittest.New(t)
	snap, settings, heads, err := Read(context.Background(), r.Dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(snap, Snapshot{}) || snap.Fingerprint() != "" || settings.Assets != "assets.json" {
		t.Fatalf("Read = %+v, %+v", snap, settings)
	}
	if len(heads) != 1 || heads[r.Dir] == "" {
		t.Fatalf("heads = %v", heads)
	}
	if s, err := snap.Settings(); err != nil || s.Assets != "assets.json" {
		t.Fatalf("Snapshot{}.Settings() = %+v, %v", s, err)
	}
}

func TestFingerprintCoversNamedFiles(t *testing.T) {
	a := Snapshot{File: `{"guide":"G"}`, Files: map[string]string{"G": "one", "s.json": "{}"}}
	b := Snapshot{File: `{"guide":"G"}`, Files: map[string]string{"G": "two", "s.json": "{}"}}
	if a.Fingerprint() == b.Fingerprint() {
		t.Fatal("snapshots differing in the guide fingerprint alike")
	}
	if len(a.Fingerprint()) != 64 || strings.ToLower(a.Fingerprint()) != a.Fingerprint() {
		t.Fatalf("fingerprint %q is no lowercase hex SHA-256", a.Fingerprint())
	}
	for range 20 {
		c := Snapshot{File: a.File, Files: map[string]string{}}
		for k, v := range a.Files {
			c.Files[k] = v
		}
		if c.Fingerprint() != a.Fingerprint() {
			t.Fatal("the fingerprint depends on map order")
		}
	}
}

func TestUI(t *testing.T) {
	folder := t.TempDir()
	write(t, filepath.Join(folder, "ui.json"), `{"tabs":2}`)
	write(t, filepath.Join(folder, "list.json"), `[1]`)
	for ui, want := range map[string]string{`{"tabs":1}`: `{"tabs":1}`, `"ui.json"`: `{"tabs":2}`, ``: ``} {
		got, err := UI(Profile{UI: json.RawMessage(ui)}, folder)
		if err != nil || string(got) != want {
			t.Errorf("UI(%s) = %s, %v, want %s", ui, got, err, want)
		}
	}
	if _, err := UI(Profile{UI: json.RawMessage(`"list.json"`)}, folder); err == nil || !strings.Contains(err.Error(), "list.json") {
		t.Errorf("UI of a file that is no object = %v", err)
	}
}

func TestWidens(t *testing.T) {
	before := Settings{Roots: []string{"~/a"}, Profiles: map[string]Profile{"p": {Form: "folder", Path: "r", Build: []string{"make"}}}}
	after := Settings{Roots: []string{"~/a", volume + "/b"}, Profiles: map[string]Profile{
		"p": {Form: "folder", Path: "r", Build: []string{"make", "x"}},
		"q": {Form: "file", Path: "q.js"},
	}}
	got, err := Widens(before, after, "/repo", "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	want := []Widening{
		{Kind: "root", Root: filepath.FromSlash(volume + "/b"), Change: "new"},
		{Kind: "profile", Profile: "p", Change: "command"},
		{Kind: "profile", Profile: "q", Change: "new"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Widens = %+v, want %+v", got, want)
	}

	retitled := Settings{Roots: before.Roots, Profiles: map[string]Profile{"p": {Title: "P", Form: "folder", Path: "r", Build: []string{"make"}}}}
	if got, err := Widens(before, retitled, "/repo", "/home/u"); err != nil || len(got) != 0 {
		t.Fatalf("Widens of a new title = %+v, %v", got, err)
	}

	moved := Settings{Profiles: map[string]Profile{"p": {Form: "folder", Path: "~/r", Build: []string{"make"}, Args: map[string]string{"q": "1"}}}}
	got, err = Widens(before, moved, "/repo", "/home/u")
	want = []Widening{{Kind: "profile", Profile: "p", Change: "command"}, {Kind: "profile", Profile: "p", Change: "folder"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Widens of new args and folder = %+v, %v, want %+v", got, err, want)
	}
}

func write(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A whole file that is null is no settings.
func TestParseRefusesNull(t *testing.T) {
	if _, err := Parse([]byte(" null\n")); err == nil || !strings.Contains(err.Error(), "JSON object") {
		t.Errorf("Parse(null) = %v, want an error asking for a JSON object", err)
	}
}

// With more than one bad entry the error is about the same one each time:
// the first by name.
func TestParseNamesTheFirstBadEntry(t *testing.T) {
	data := `{"sceneStyles":{"z":"", "b":"", "a":"x.json"}, "profiles":{"y":{"form":"box"}, "c":{"form":"box"}}}`
	for range 20 {
		if _, err := Parse([]byte(data)); err == nil || !strings.Contains(err.Error(), "sceneStyles b") {
			t.Fatalf("Parse = %v, want the error about style b", err)
		}
	}
	data = `{"profiles":{"y":{"form":"box"}, "c":{"form":"box"}, "x":{"form":"box"}}}`
	for range 20 {
		if _, err := Parse([]byte(data)); err == nil || !strings.Contains(err.Error(), "profile c") {
			t.Fatalf("Parse = %v, want the error about profile c", err)
		}
	}
}

// A main checkout with no commit yet is an error that names it, returned
// with no heads.
func TestReadOfARepositoryWithNoCommitNamesIt(t *testing.T) {
	git := testenv.Tool(t, "git")
	dir := testenv.TempDir(t)
	if out, err := exec.Command(git, "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	if _, _, _, err := Read(context.Background(), dir, t.TempDir()); err == nil || !strings.Contains(err.Error(), dir) {
		t.Errorf("Read of a repository with no commit = %v, want an error naming %s", err, dir)
	}
}

// A read that fails on a file in another repository returns the HEADs it
// read until then, that one's too.
func TestReadReturnsTheHeadsReadOnAnError(t *testing.T) {
	r := gittest.New(t)
	other := gittest.New(t)
	guide := filepath.Join(other.Dir, "G.md")
	write(t, guide, "be brief\n")
	r.Commit(FileName, `{"guide":"`+filepath.ToSlash(guide)+`"}`, "settings")
	_, _, heads, err := Read(context.Background(), r.Dir, t.TempDir())
	if err == nil || len(heads) != 2 || heads[r.Dir] == "" || heads[other.Dir] == "" {
		t.Errorf("Read with an uncommitted guide = %v, %v; want an error and both heads", heads, err)
	}
}

// A bare main checkout, the folder a bare repository's worktrees share,
// is read at its HEAD with no working tree: spiffa.json and the files it
// names in the repository.
func TestReadABareMain(t *testing.T) {
	ctx := context.Background()
	r := gittest.New(t)
	r.Commit("GUIDE.md", "one", "guide")
	file := `{"name":"atlas","guide":"GUIDE.md"}`
	head := r.Commit(FileName, file, "settings")
	bare := filepath.Join(t.TempDir(), "atlas.git")
	r.Git("clone", "-q", "--bare", r.Dir, bare)

	snap, settings, heads, err := Read(ctx, bare, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	want := Snapshot{File: file, Files: map[string]string{"GUIDE.md": "one"}}
	if !reflect.DeepEqual(snap, want) || settings.Name != "atlas" {
		t.Fatalf("Read = %+v, %+v, want %+v", snap, settings, want)
	}
	if !reflect.DeepEqual(heads, map[string]string{bare: head}) {
		t.Fatalf("heads = %v, want %s at %s", heads, bare, head)
	}
}
