package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/files"
)

// writePNG writes a w×h PNG into dir and returns its path.
func writePNG(t *testing.T, dir, name string, w, h int) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// pngSize is the size of the PNG at path.
func pngSize(t *testing.T, path string) image.Point {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cfg, err := png.DecodeConfig(f)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return image.Pt(cfg.Width, cfg.Height)
}

// The camera and pin of a model note, as the page writes them.
const (
	noteCamera = `"camera": {"position": [1, 1.6, 1], "target": [0, 1.6, 0], "fov": 28, "projection": "perspective"}`
	notePin    = `"pin": {"point": [0.5, 0.25, 0.5], "normal": [0, 0, 1], "node": "box", "mesh": "box", "triangle": 0, "barycentric": [0.2, 0.3, 0.5], "file": "original"}`
)

// spiffa threads --images DIR writes each thread's pictures, its preview and
// the crops around its Screenshot's pins into DIR, and names each file
// under the thread.
func TestCLIThreadsImagesDir(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := e.writeFiles("hero.glb")
	shot := writePNG(t, files, "shot.png", 1400, 900)
	preview := writePNG(t, files, "preview.png", 800, 600)
	e.ok("publish", "hero", "--kind", "model", "--file", "model="+filepath.Join(files, "hero.glb"))
	var screenshot, pinned api.Thread
	e.call(http.MethodPost, "/api/assets/hero/-/threads", map[string]any{"body": "1. the corner",
		"anchor": json.RawMessage(`{"kind": "model", ` + noteCamera + `, "view": {"role": "model", "size": [1400, 900]}, "screenshot": {"image": [1400, 900], "panels": [{"label": "A · v1", "asset": "hero", "version": 1, "role": "model", "profile": "three"}]}}`),
		"data": map[string]any{"pins": []map[string]any{
			{"n": 1, "screen": []int{200, 300}, "text": "the corner", "panel": 0, "pin": nil},
			{"n": 2, "screen": []int{1300, 800}, "text": "", "panel": 0, "pin": nil},
		}, "shapes": []any{}},
		"attachments": []map[string]any{{"path": shot, "role": "screenshot"}}}, &screenshot)
	e.call(http.MethodPost, "/api/assets/hero/-/threads", map[string]any{"body": "the corner is sharp",
		"anchor":      json.RawMessage(`{"kind": "model", ` + notePin + `, ` + noteCamera + `}`),
		"attachments": []map[string]any{{"path": preview, "role": "preview"}}}, &pinned)

	dir := filepath.Join(t.TempDir(), "pictures")
	out := e.with("CLAUDECODE=1").ok("threads", "hero", "--images", dir)
	for name, size := range map[string]image.Point{
		id8(screenshot.ID) + "-screenshot.png": {1400, 900},
		id8(screenshot.ID) + "-pin-1.png":      {512, 512},
		id8(screenshot.ID) + "-pin-2.png":      {512, 512},
		id8(pinned.ID) + "-preview.png":        {800, 600},
	} {
		path := filepath.Join(dir, name)
		if got := pngSize(t, path); got != size {
			t.Errorf("%s is %v, want %v", name, got, size)
		}
		if !strings.Contains(out, path) {
			t.Errorf("spiffa threads does not name %s:\n%s", path, out)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 4 {
		t.Errorf("%d files in the folder, want 4", len(entries))
	}
	for _, want := range []string{
		"### screenshot 1400×900, 2 pins: 1 off the model, 2 off the model; camera front-3/4 left [" + id8(screenshot.ID) + "] · v1",
		"  image, screenshot: " + filepath.Join(dir, id8(screenshot.ID)+"-screenshot.png"),
		"  image, crop of the screenshot around pin 2: " + filepath.Join(dir, id8(screenshot.ID)+"-pin-2.png"),
		"  image, preview: " + filepath.Join(dir, id8(pinned.ID)+"-preview.png"),
		"### surface: box at (0.500, -0.500, 0.250) Blender, camera front-3/4 left [" + id8(pinned.ID) + "] · v1 · awaiting an agent\nCurrent on v1\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("spiffa threads does not say %q:\n%s", want, out)
		}
	}
	// without --images the pictures are named by their addresses only
	if out := e.ok("threads", "hero"); strings.Contains(out, dir) || !strings.Contains(out, "  attached: screenshot, image/png, "+e.url()+"/api/blobs/") {
		t.Errorf("spiffa threads without --images:\n%s", out)
	}
}

// spiffa threads --images writes Spiffa's shot of a note on a model without a
// picture of its own, once it is made, as <thread>-shot.png, beside the
// pictures attached to its replies, a preview too: each picture its own
// file.
func TestCLIThreadsImagesShot(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := e.writeFiles("hero.glb")
	preview := writePNG(t, files, "preview.png", 40, 30)
	shot, err := os.ReadFile(writePNG(t, t.TempDir(), "shot.png", 800, 600))
	if err != nil {
		t.Fatal(err)
	}
	// the browser lane is off: the test makes the shot
	e.vars = append(e.vars, "SPIFFA_DERIVE_LANES=gltf")
	e.ok("publish", "hero", "--kind", "model", "--file", "model="+filepath.Join(files, "hero.glb"))
	var th api.Thread
	e.call(http.MethodPost, "/api/assets/hero/-/threads", map[string]any{"body": "from here", "anchor": json.RawMessage(`{"kind": "model", ` + noteCamera + `}`)}, &th)

	dir := filepath.Join(t.TempDir(), "pictures")
	out := e.ok("threads", "hero", "--images", dir)
	if entries, _ := os.ReadDir(dir); len(entries) != 0 || !strings.Contains(out, "\n  image, preview from the note's camera: being drawn; spiffa threads --images writes it once it is made\n") {
		t.Errorf("a shot not made yet: %d files:\n%s", len(entries), out)
	}
	e.with("CLAUDECODE=1").ok("comment", id8(th.ID), "the hat from the front", "--attach", preview, "--role", "preview")
	var v api.VersionDetail
	e.call(http.MethodGet, "/api/assets/hero/-/versions/1", nil, &v)
	derivetest.FinishDerived(t, e.home, v.Files[0].Hash, derive.ModelShotRecipe, shot)

	out = e.ok("threads", "hero", "--images", dir)
	for name, size := range map[string]image.Point{id8(th.ID) + "-preview.png": {40, 30}, id8(th.ID) + "-shot.png": {800, 600}} {
		if got := pngSize(t, filepath.Join(dir, name)); got != size {
			t.Errorf("%s is %v, want %v", name, got, size)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Errorf("%d files in the folder, want 2", len(entries))
	}
	for _, want := range []string{
		"\n  image, preview.png (preview): " + filepath.Join(dir, id8(th.ID)+"-preview.png") + "\n",
		"\n  image, preview from the note's camera, drawn in Three.js: " + filepath.Join(dir, id8(th.ID)+"-shot.png") + "\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("spiffa threads does not say %q:\n%s", want, out)
		}
	}
}

// spiffa threads --images writes Spiffa's crop of a note on a spot of a
// picture, once it is made, as <thread>-crop.png.
func TestCLIThreadsImagesWritesCrops(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	dir := e.writeFiles()
	big := writePNG(t, dir, "big.png", 1024, 1024)
	// the image lane is off: the test makes the crop
	e.vars = append(e.vars, "SPIFFA_DERIVE_LANES=gltf")
	e.ok("publish", "sheet", "--kind", "image", "--file", "image="+big)
	var th api.Thread
	e.call(http.MethodPost, "/api/assets/sheet/-/threads", map[string]any{"body": "the sleeve", "fileRole": "image",
		"anchor": map[string]any{"kind": "image", "name": "big.png", "point": []float64{0.5, 0.25}}}, &th)

	pictures := filepath.Join(t.TempDir(), "pictures")
	out := e.ok("threads", "sheet", "--images", pictures)
	if entries, _ := os.ReadDir(pictures); len(entries) != 0 ||
		!strings.Contains(out, "\n  image, crop of the picture at 256,0–768,512 around the note: being made; spiffa threads --images writes it once it is made\n") {
		t.Errorf("a crop not made yet: %d files:\n%s", len(entries), out)
	}
	var v api.VersionDetail
	e.call(http.MethodGet, "/api/assets/sheet/-/versions/1", nil, &v)
	crop, err := os.ReadFile(writePNG(t, t.TempDir(), "crop.png", 512, 512))
	if err != nil {
		t.Fatal(err)
	}
	derivetest.FinishDerived(t, e.home, v.Files[0].Hash, derive.RegionRecipe, crop)

	out = e.ok("threads", "sheet", "--images", pictures)
	path := filepath.Join(pictures, id8(th.ID)+"-crop.png")
	if got := pngSize(t, path); got != image.Pt(512, 512) {
		t.Errorf("the crop is %v, want 512×512", got)
	}
	if entries, _ := os.ReadDir(pictures); len(entries) != 1 {
		t.Errorf("%d files in the folder, want 1", len(entries))
	}
	for _, want := range []string{"### big.png at 512,256 [" + id8(th.ID) + "] · v1",
		"\n  image, crop of the picture at 256,0–768,512 around the note: " + path + "\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("spiffa threads does not say %q:\n%s", want, out)
		}
	}
}

// spiffa threads --images with --json writes the pictures and gives each
// thread's files in its images. A picture the server cannot give leaves no
// file, is named with why, and the next one is written. spiffa comment
// refuses --role without --attach.
func TestCLIThreadsImagesEdges(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	dir := e.writeFiles("hero.png")
	front := writePNG(t, dir, "front.png", 40, 30)
	back := writePNG(t, dir, "back.png", 20, 10)
	e.ok("publish", "hero", "--kind", "image", "--file", "image="+filepath.Join(dir, "hero.png"))
	var th api.Thread
	e.call(http.MethodPost, "/api/assets/hero/-/threads", map[string]any{"body": "which view?"}, &th)
	claude := e.with("CLAUDECODE=1")
	if got := claude.fails("comment", id8(th.ID), "this one", "--role", "screenshot"); got != "spiffa: --role goes with --attach: give the files to attach\n" {
		t.Errorf("spiffa comment --role without --attach: %q", got)
	}
	claude.ok("comment", id8(th.ID), "these two", "--attach", front, "--attach", back, "--role", "screenshot")
	first, second := id8(th.ID)+"-screenshot.png", id8(th.ID)+"-screenshot-2.png"

	pictures := filepath.Join(t.TempDir(), "json")
	var list []struct {
		ID     string   `json:"id"`
		Images []string `json:"images"`
	}
	if err := json.Unmarshal([]byte(e.ok("threads", "hero", "--images", pictures, "--json")), &list); err != nil {
		t.Fatal(err)
	}
	if want := []string{filepath.Join(pictures, first), filepath.Join(pictures, second)}; len(list) != 1 || list[0].ID != th.ID || !slices.Equal(list[0].Images, want) {
		t.Fatalf("spiffa threads --images --json: %+v, want the images %v", list, want)
	}
	for i, size := range []image.Point{{40, 30}, {20, 10}} {
		if got := pngSize(t, list[0].Images[i]); got != size {
			t.Errorf("%s is %v, want %v", list[0].Images[i], got, size)
		}
	}

	// the first picture's file is gone from Spiffa's store
	blobs, err := files.Open(e.home)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(blobs.Path(threads(e, "hero")[0].Comments[1].Attachments[0].Hash)); err != nil {
		t.Fatal(err)
	}
	pictures = filepath.Join(t.TempDir(), "broken")
	out := e.ok("threads", "hero", "--images", pictures)
	if _, err := os.Stat(filepath.Join(pictures, first)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a picture the server could not give left a file: %v", err)
	}
	if got := pngSize(t, filepath.Join(pictures, second)); got != image.Pt(20, 10) {
		t.Errorf("%s is %v, want 20×10", second, got)
	}
	if !strings.Contains(out, "\n  image, front.png (screenshot): could not get it: ") {
		t.Errorf("spiffa threads does not name the picture it could not get:\n%s", out)
	}
}

// spiffa publish --profile ID publishes with a render profile's newest done
// build of the arguments --copy and --arg give: with none, it asks for one
// and waits for it, or waits for the one queued or running, then
// publishes; it says how the build stands as it waits, and stops waiting
// after its longest wait; --profile ID:BUILD names an exact build; a build
// that fails is shown with the end of its log. spiffa profile builds lists a
// profile's builds with their states.
func TestCLIPublishProfileFlags(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := e.writeFiles("hero.glb")
	glb := "model=" + filepath.Join(files, "hero.glb")
	dir := derivetest.FakeFolder(t, "A")
	// a build that holds the lane until the test opens its gate, and one
	// that cannot start
	gate := filepath.Join(t.TempDir(), "open")
	quoted, err := json.Marshal(gate)
	if err != nil {
		t.Fatal(err)
	}
	script := "import { existsSync } from 'node:fs';\nwhile (!existsSync(" + string(quoted) + ")) await new Promise((wake) => setTimeout(wake, 20));\n"
	if err := os.WriteFile(filepath.Join(dir, "gate.mjs"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	e.publishFrom(files, dir)
	e.putFolder("fake", dir, derivetest.FakeBuild)
	e.putFolder("gate", dir, "node gate.mjs")
	e.putFolder("broken", dir, "node nope.mjs --copy {copy}")
	agent := e.with("CLAUDECODE=1")
	builds := func(id string, args map[string]string) []api.ProfileBuild {
		t.Helper()
		var list []api.ProfileBuild
		e.call(http.MethodGet, "/api/profiles/"+id+"/builds", nil, &list)
		return slices.DeleteFunc(list, func(b api.ProfileBuild) bool { return !maps.Equal(b.Args, args) })
	}
	recorded := func(n int) string {
		t.Helper()
		var v api.VersionDetail
		e.call(http.MethodGet, "/api/assets/hero/-/versions/"+strconv.Itoa(n), nil, &v)
		return string(v.Profile)
	}

	// no build yet: one is asked for, waited for, then published with
	out := agent.ok("publish", "hero", "--kind", "model", "--file", glb, "--profile", "fake")
	main := builds("fake", map[string]string{"copy": "main"})
	if len(main) != 1 || main[0].State != "done" || recorded(1) != `{"id":"fake","build":"`+main[0].Build+`"}` {
		t.Fatalf("published v1 with %s; the builds %+v", recorded(1), main)
	}
	if !regexp.MustCompile(`^Build [0-9a-f]{8} of fake \(copy main\) is queued: waiting for it\nPublished hero v1: `).MatchString(out) {
		t.Errorf("publish --profile without a build: %q", out)
	}

	// the gate's build runs until the gate opens, and try-x's is queued behind it
	agent.ok("profile", "build", "gate")
	for until := time.Now().Add(30 * time.Second); builds("gate", nil)[0].State != "running"; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatalf("the gate's build: %+v", builds("gate", nil))
		}
	}
	queued := agent.ok("profile", "build", "fake", "--copy", "try-x")
	tryX, gated := builds("fake", map[string]string{"copy": "try-x"}), builds("gate", nil)
	if len(tryX) != 1 || !strings.Contains(queued, id8(tryX[0].ID)) {
		t.Fatalf("spiffa profile build of try-x: %q; its builds %+v", queued, tryX)
	}
	// a wait for either says how its build stands, and stops at its longest
	short := agent.with("SPIFFA_TEST_BUILD_LINES=50ms", "SPIFFA_TEST_BUILD_WAIT=1s")
	for _, c := range []struct {
		profile    []string
		name, then string
	}{
		{[]string{"fake", "--copy", "try-x"}, "Build " + id8(tryX[0].ID) + " of fake (copy try-x)", `queued behind 1 build`},
		{[]string{"gate"}, "Build " + id8(gated[0].ID) + " of gate", `running for \d+ s`},
	} {
		out, errOut, code := short.run(append([]string{"publish", "hero", "--file", glb, "--profile"}, c.profile...)...)
		name := regexp.QuoteMeta(c.name)
		if !regexp.MustCompile(`^` + name + ` is ` + c.then + `: waiting for it\n(` + name + ` is ` + c.then + `\n)+$`).MatchString(out) {
			t.Errorf("publish --profile %v as it waits: %q", c.profile, out)
		}
		stopped := `^spiffa: the build is still ` + c.then + `: spiffa publish again once it is done \(spiffa profile builds ` + c.profile[0] + `\)\n$`
		if code != 1 || !regexp.MustCompile(stopped).MatchString(errOut) {
			t.Errorf("publish --profile %v at its longest wait: exit %d, %q", c.profile, code, errOut)
		}
	}
	if n, m := len(builds("fake", map[string]string{"copy": "try-x"})), len(builds("gate", nil)); n != 1 || m != 1 {
		t.Errorf("the waits asked for builds: %d of try-x and %d of gate, want 1 each", n, m)
	}
	want := "Build " + id8(tryX[0].ID) + " of fake (copy try-x): queued behind 1 build\nBuild " + id8(main[0].ID) + " of fake (copy main): done\n"
	if got := agent.ok("profile", "builds", "fake"); got != want {
		t.Errorf("spiffa profile builds fake: %q, want %q", got, want)
	}

	// a build of the arguments that is queued is waited for, not asked for
	// again, and published with once the gate opens
	publish := agent.command("publish", "hero", "--file", glb, "--profile", "fake", "--copy", "try-x")
	stdout, err := publish.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	publish.Stderr = &stderr
	if err := publish.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewReader(stdout)
	first, err := lines.ReadString('\n')
	if want := "Build " + id8(tryX[0].ID) + " of fake (copy try-x) is queued behind 1 build: waiting for it\n"; first != want {
		t.Errorf("publish --copy while a build is queued: %q (%v), want %q", first, err, want)
	}
	if err := os.WriteFile(gate, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	rest, err := io.ReadAll(lines)
	if err == nil {
		err = publish.Wait()
	}
	if err != nil || !regexp.MustCompile(`(?m)^Published hero v2: `).Match(rest) {
		t.Fatalf("publish --copy once the gate opened: %v\n%s%s", err, rest, stderr.Bytes())
	}
	tryX = builds("fake", map[string]string{"copy": "try-x"})
	if len(tryX) != 1 || tryX[0].State != "done" || recorded(2) != `{"id":"fake","build":"`+tryX[0].Build+`"}` {
		t.Fatalf("published v2 with %s; the builds of try-x %+v", recorded(2), tryX)
	}

	// an exact build, by the start of its output hash
	agent.ok("publish", "hero", "--file", glb, "--profile", "fake:"+main[0].Build[:12])
	if got := recorded(3); got != `{"id":"fake","build":"`+main[0].Build+`"}` {
		t.Errorf("published v3 with %s, want build %s", got, main[0].Build)
	}

	// a build that fails: the end of its log, and no version
	got := agent.fails("publish", "hero", "--file", glb, "--profile", "broken")
	if !strings.HasPrefix(got, "spiffa: broken has no done build of copy main; the last build of these arguments failed: the build failed (exit 1): see the log\nThe end of its log:\n") ||
		!strings.Contains(got, "Cannot find module") {
		t.Errorf("publish with a build that fails: %q", got)
	}
	if n := len(builds("broken", map[string]string{"copy": "main"})); n != 1 {
		t.Errorf("%d builds of broken, want 1", n)
	}

	// another refusal is printed as it is, and asks for no build
	if got := agent.fails("publish", "hero", "--kind", "image", "--file", glb, "--profile", "fake", "--copy", "try-y"); got != "spiffa: that slug is taken by a model asset\n" {
		t.Errorf("publish --profile on a slug taken: %q", got)
	}
	if tryY := builds("fake", map[string]string{"copy": "try-y"}); len(tryY) != 0 {
		t.Errorf("a publish refused for its slug asked for builds %+v", tryY)
	}

	for args, want := range map[string]string{
		"publish hero --file " + glb + " --copy try-x":       "--copy and --arg go with --profile",
		"publish hero --file " + glb + " --profile fake:abc": "build abc: give the build's output hash, or its first 12 hex digits",
	} {
		if got := agent.fails(strings.Fields(args)...); !strings.HasPrefix(got, "spiffa: "+want) {
			t.Errorf("spiffa %s: %q, want %q", args, got, want)
		}
	}
}

// A server whose SPIFFA_DERIVE_LANES leave out the build lane refuses a
// build in words, which spiffa profile build prints, and spiffa publish
// --profile without a done build prints at once, waiting for nothing.
func TestCLIBuildLaneOff(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := e.writeFiles("hero.glb")
	dir := derivetest.FakeFolder(t, "A")
	e.publishFrom(files, dir)
	e.vars = append(e.vars, "SPIFFA_DERIVE_LANES=gltf")
	e.putFolder("fake", dir, derivetest.FakeBuild)
	if got := e.fails("profile", "build", "fake"); got != "spiffa: the build lane is off on this server\n" {
		t.Errorf("spiffa profile build: %q", got)
	}
	got := e.fails("publish", "hero", "--kind", "model", "--file", "model="+filepath.Join(files, "hero.glb"), "--profile", "fake")
	if got != "spiffa: fake has no done build of copy main; the build lane is off on this server\n" {
		t.Errorf("spiffa publish --profile: %q", got)
	}
}

// spiffa comment adds a reply with local files attached, each with
// --role (attachment unless given) and its base name; its text may come
// from stdin.
func TestCLICommentAttaches(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := e.writeFiles("notes.txt", "hero.png")
	e.ok("publish", "hero", "--kind", "image", "--file", "image="+filepath.Join(files, "hero.png"))
	var th api.Thread
	e.call(http.MethodPost, "/api/assets/hero/-/threads", map[string]any{"body": "which hat?"}, &th)
	claude := e.with("CLAUDECODE=1")
	claude.stdin = "the red one\n\nas in **v2**\n"
	claude.dir = files
	if out := claude.ok("comment", id8(th.ID), "-", "--attach", "notes.txt", "--attach", filepath.Join(files, "hero.png"), "--role", "screenshot"); out != "thread "+id8(th.ID)+" updated\n" {
		t.Errorf("spiffa comment: %q", out)
	}
	claude.ok("comment", id8(th.ID), "and a note", "--attach", "notes.txt")
	got := threads(e, "hero")[0].Comments
	if len(got) != 3 || got[1].Body != "the red one\n\nas in **v2**" || got[1].Author != "Claude Code" || got[2].Body != "and a note" {
		t.Fatalf("the comments %+v", got)
	}
	for i, want := range []struct{ role, name string }{{"screenshot", "notes.txt"}, {"screenshot", "hero.png"}} {
		a := got[1].Attachments[i]
		if a.Role != want.role || !jsonIs(t, a.Meta, `{"name": "`+want.name+`"}`) {
			t.Errorf("attachment %d: %+v (meta %s), want %s as %s", i+1, a, a.Meta, want.name, want.role)
		}
	}
	if a := got[2].Attachments; len(a) != 1 || a[0].Role != "attachment" || !jsonIs(t, a[0].Meta, `{"name": "notes.txt"}`) {
		t.Errorf("the second comment's attachments %+v", a)
	}
	if out := e.ok("threads", "hero"); !strings.Contains(out, "  attached: notes.txt (attachment), text/plain") {
		t.Errorf("spiffa threads does not name the attachment:\n%s", out)
	}
	for args, want := range map[string]string{
		"comment":                               errCommentUsage.Error(),
		"comment " + id8(th.ID):                 errCommentUsage.Error(),
		"comment " + id8(th.ID) + " x --attach": "--attach needs a value",
	} {
		if got := claude.fails(strings.Fields(args)...); !strings.HasPrefix(got, "spiffa: "+want) {
			t.Errorf("spiffa %s: %q, want %q", args, got, want)
		}
	}
}

// spiffa threads --images names a picture note's crop it cannot get as a
// crop, by the note's anchor, and a crop Spiffa could not make as MCP does.
func TestCLIThreadsImagesCropMissed(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	dir := e.writeFiles()
	big := writePNG(t, dir, "big.png", 1024, 1024)
	// the image lane is off: the test fails the crop
	e.vars = append(e.vars, "SPIFFA_DERIVE_LANES=gltf")
	e.ok("publish", "sheet", "--kind", "image", "--file", "image="+big)
	e.call(http.MethodPost, "/api/assets/sheet/-/threads", map[string]any{"body": "the sleeve", "fileRole": "image",
		"anchor": map[string]any{"kind": "image", "name": "big.png", "point": []float64{0.5, 0.25}}}, nil)

	pictures := filepath.Join(t.TempDir(), "pictures")
	mend := derivetest.BreakWrites(t, e.home, "derivatives", "INSERT", "1")
	if out := e.ok("threads", "sheet", "--images", pictures); !strings.Contains(out, "\n  image, crop of the picture around the note: could not get it: ") {
		t.Errorf("a crop not to be had:\n%s", out)
	}
	mend()

	e.ok("threads", "sheet", "--images", pictures) // asks for the crop
	var v api.VersionDetail
	e.call(http.MethodGet, "/api/assets/sheet/-/versions/1", nil, &v)
	derivetest.FailDerived(t, e.home, v.Files[0].Hash, derive.RegionRecipe, "the picture is broken")
	if out := e.ok("threads", "sheet", "--images", pictures); !strings.Contains(out, "\n  image, crop of the picture at 256,0–768,512 around the note: Spiffa could not make it\n") {
		t.Errorf("a crop that failed:\n%s", out)
	}
}
