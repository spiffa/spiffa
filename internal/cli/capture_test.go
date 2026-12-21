package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
	"github.com/spiffa/spiffa/web"
)

// captureEnv is an env whose server serves the page this checkout built
// (make page) and has its derive tools (SPIFFA_DERIVE), with the browser lane
// off so that no thumbnail opens a browser of its own, and whose commands
// keep their temporary files, a launched browser's profile among them, in
// a folder of the test's (tmp). It may publish from the test files of
// fixtures.mjs (files) and from the folders in roots. Without a page build
// the test is skipped, unless make check requires one (SPIFFA_REQUIRE_BUILD=1).
func captureEnv(t *testing.T, roots ...string) (e *env, files, tmp string) {
	t.Helper()
	if _, err := fs.Stat(web.Page, "dist/index.html"); err != nil {
		if os.Getenv("SPIFFA_REQUIRE_BUILD") == "1" {
			t.Fatalf("no page build to capture: %v", err)
		}
		t.Skip("no page build to capture: run make page")
	}
	e = newEnv(t)
	files, tmp = derivetest.Fixtures(t), t.TempDir()
	e.vars = append(e.vars, "SPIFFA_DERIVE="+derivetest.Dir(), "SPIFFA_DERIVE_LANES=gltf,image,gzip,build", "TMPDIR="+tmp,
		"SPIFFA_BUILD_PATH="+derivetest.BuildPath(t))
	e.publishFrom(append([]string{files}, roots...)...)
	return e, files, tmp
}

// publishModel publishes the test file fixture as the model of slug's next
// version.
func (e *env) publishModel(slug, files, fixture string) {
	e.t.Helper()
	e.ok("publish", slug, "--kind", "model", "--file", "model="+filepath.Join(files, fixture))
}

// fakeLook is the fake profile (page/tests/profiles/fake) bundled with its
// three into one module, as harness.mjs's buildProfile makes it, in a
// folder of the test's: its path.
func fakeLook(t *testing.T) string {
	t.Helper()
	testenv.Tool(t, "node") // runs esbuild
	page := filepath.Join(derivetest.Dir(), "..", "page")
	out := filepath.Join(t.TempDir(), "look.js")
	esbuild, err := exec.LookPath(filepath.Join(page, "node_modules", ".bin", "esbuild"))
	if err != nil {
		t.Fatalf("the page's packages are not installed (npm ci in page/): %v", err)
	}
	cmd := exec.Command(esbuild, filepath.Join(page, "tests", "profiles", "fake", "index.js"),
		"--bundle", "--format=esm", "--log-level=warning", "--outfile="+out)
	if said, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bundling the fake profile: %v\n%s", err, said)
	}
	return out
}

// lookBuild is the build command of lookFolder's folder, and lookFolder a
// profile folder whose build writes the fake profile (fakeLook) as
// out/entry.js, with the copy it was built for in a comment at its end, so
// that each copy's build is a module of its own.
const lookBuild = "node build.mjs --copy {copy}"

func lookFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	look, err := os.ReadFile(fakeLook(t))
	if err != nil {
		t.Fatal(err)
	}
	build := `import { appendFileSync, copyFileSync, mkdirSync } from 'node:fs';
const name = process.argv[process.argv.indexOf('--copy') + 1];
mkdirSync('out', { recursive: true });
copyFileSync('look.js', 'out/entry.js');
appendFileSync('out/entry.js', '\n// copy ' + name + '\n');
`
	for name, data := range map[string][]byte{"look.js": look, "build.mjs": []byte(build)} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// gate registers the profile gate, whose build holds the build lane until
// the test calls the open it answers, and starts that build: once it runs,
// every other build asked for stays queued.
func (e *env) gate(dir string) (open func()) {
	e.t.Helper()
	path := filepath.Join(e.t.TempDir(), "open")
	quoted, err := json.Marshal(path)
	if err != nil {
		e.t.Fatal(err)
	}
	script := "import { existsSync } from 'node:fs';\nwhile (!existsSync(" + string(quoted) + ")) await new Promise((wake) => setTimeout(wake, 20));\n"
	if err := os.WriteFile(filepath.Join(dir, "gate.mjs"), []byte(script), 0o644); err != nil {
		e.t.Fatal(err)
	}
	e.putProfile(store.Profile{ID: "gate", Form: "folder", Path: dir, BuildCommand: []string{"node", "gate.mjs"}, Out: "out", Entry: "entry.js"})
	e.ok("profile", "build", "gate")
	e.awaitBuild("gate", "", "running")
	opened := false
	open = func() {
		if !opened {
			opened = true
			if err := os.WriteFile(path, nil, 0o644); err != nil {
				e.t.Fatal(err)
			}
		}
	}
	e.t.Cleanup(open)
	return open
}

// builds are a profile's builds of the copy named (any, for ""), the
// newest first.
func (e *env) builds(id, copy string) []api.ProfileBuild {
	e.t.Helper()
	var list []api.ProfileBuild
	e.call(http.MethodGet, "/api/profiles/"+id+"/builds", nil, &list)
	return slices.DeleteFunc(list, func(b api.ProfileBuild) bool { return copy != "" && b.Args["copy"] != copy })
}

// awaitBuild waits up to a minute for the newest build of a profile's copy
// (any, for "") to be in state.
func (e *env) awaitBuild(id, copy, state string) api.ProfileBuild {
	e.t.Helper()
	for until := time.Now().Add(time.Minute); ; time.Sleep(50 * time.Millisecond) {
		list := e.builds(id, copy)
		if len(list) > 0 && list[0].State == state {
			return list[0]
		}
		if time.Now().After(until) {
			e.t.Fatalf("the newest build of %s (copy %q) is not %s: %+v", id, copy, state, list)
		}
	}
}

// greySpread is the standard deviation of a picture's grey levels: 0 for
// a blank one.
func greySpread(img image.Image) float64 {
	var sum, squares, n float64
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			grey := (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(bl)) / 257
			sum += grey
			squares += grey * grey
			n++
		}
	}
	mean := sum / n
	return math.Sqrt(squares/n - mean*mean)
}

// picture is the PNG at path, which must be w × h and not blank.
func picture(t *testing.T, path string, w, h int) image.Image {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	if b := img.Bounds(); b.Dx() != w || b.Dy() != h || greySpread(img) <= 4 {
		t.Fatalf("%s is %v with grey levels spread %.2f, want %d × %d and not blank", path, b, greySpread(img), w, h)
	}
	return img
}

// differing is the share of two pictures' pixels that differ by more than
// 8 in a channel.
func differing(a, b image.Image) float64 {
	n, all := 0, 0
	bounds := a.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r1, g1, b1, a1 := a.At(x, y).RGBA()
			r2, g2, b2, a2 := b.At(x, y).RGBA()
			all++
			for _, d := range []int{int(r1) - int(r2), int(g1) - int(g2), int(b1) - int(b2), int(a1) - int(a2)} {
				if d/257 > 8 || d/257 < -8 {
					n++
					break
				}
			}
		}
	}
	return float64(n) / float64(all)
}

// noneLeft fails the test when a path exists, or a browser is still running
// with the run's temporary folder tmp on its command line, or the profile
// folder a launched browser kept there is left.
func noneLeft(t *testing.T, tmp string, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s was written", path)
		}
	}
	list := exec.Command("ps", "-eo", "args")
	if runtime.GOOS == "windows" {
		list = exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "(Get-CimInstance Win32_Process).CommandLine")
	}
	ps, err := list.Output()
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(ps)) {
		if strings.Contains(line, "chrome-headless-shell") && strings.Contains(line, tmp) {
			t.Errorf("a browser is left with the run's folder: %s", line)
		}
	}
	entries, _ := os.ReadDir(tmp)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "spiffa-browser-") {
			t.Errorf("the browser's profile folder %s is left", entry.Name())
		}
	}
}

// b64 is a value as base64url JSON, as the address's ps, mo, line and
// stand keys hold one.
func b64(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(data)
}

// spiffa capture of a model at a named view writes a PNG of the size asked
// for, not blank, and prints a line for it: the file, its size and the
// backend that drew it; with --measure, the time a frame too.
func TestCaptureWritesPNG(t *testing.T) {
	t.Parallel()
	e, files, tmp := captureEnv(t)
	e.publishModel("box", files, "box.glb")
	out := filepath.Join(t.TempDir(), "front.png")
	if got := e.ok("capture", "box", "--view", "front", "--size", "320x240", "--out", out); got != out+" 320×240 webgl2\n" {
		t.Errorf("spiffa capture printed %q", got)
	}
	picture(t, out, 320, 240)
	noneLeft(t, tmp)

	// without --out: ./<slug>-v<n>.png in the folder it runs in; --measure
	// adds the time a frame
	got := e.ok("capture", "box", "1", "--size", "200x100", "--measure", "5")
	path := filepath.Join(e.dir, "box-v1.png")
	if !regexp.MustCompile(`^` + regexp.QuoteMeta(path) + ` 200×100 webgl2\n\d+\.\d\d ms a frame over 5 frames \(read\)\n$`).MatchString(got) {
		t.Errorf("spiffa capture --measure printed %q", got)
	}
	picture(t, path, 200, 100)
}

// spiffa capture --shots takes every shot in one page load, one PNG each in
// the --out folder, named after the shot; --json prints capture.mjs's
// answer.
func TestCaptureShotsOnePageLoad(t *testing.T) {
	t.Parallel()
	e, files, _ := captureEnv(t)
	e.publishModel("box", files, "box.glb")
	e.stdin = `[{"name": "material", "view": {"preset": "front"}}, {"name": "clay", "view": {"preset": "front", "o": "clay"}, "size": "160x120"}]`
	dir := filepath.Join(t.TempDir(), "shots")
	var said struct {
		Loads int `json:"loads"`
		Shots []struct {
			Name, Out     string
			Width, Height int
		} `json:"shots"`
	}
	if err := json.Unmarshal([]byte(e.ok("capture", "box", "--shots", "-", "--size", "320x240", "--out", dir, "--json")), &said); err != nil {
		t.Fatal(err)
	}
	material, clay := filepath.Join(dir, "material.png"), filepath.Join(dir, "clay.png")
	if said.Loads != 1 || len(said.Shots) != 2 || said.Shots[0].Out != material || said.Shots[1].Out != clay || said.Shots[1].Width != 160 {
		t.Errorf("spiffa capture --json: %+v", said)
	}
	front := picture(t, material, 320, 240)
	picture(t, clay, 160, 120)
	// the clay shot drawn at the material one's size
	e.stdin = `[{"name": "clay", "view": {"preset": "front", "o": "clay"}}]`
	e.ok("capture", "box", "--shots", "-", "--size", "320x240", "--out", dir)
	if share := differing(front, picture(t, clay, 320, 240)); share < 0.01 {
		t.Errorf("the clay shot differs from the material one in %.3f %% of its pixels", share*100)
	}

	for stdin, want := range map[string]string{
		`[]`:                             "--shots: give one shot or more",
		`[{"name": "a/b"}]`:              `--shots: shot "a/b": give a name of letters, digits, '.', '_' and '-'`,
		`[{"name": "a"}, {"name": "a"}]`: `--shots: two shots are named "a"`,
		`{"name": "a"}`:                  "--shots: give a JSON array of shots",
	} {
		e.stdin = stdin
		if got := e.fails("capture", "box", "--shots", "-"); !strings.HasPrefix(got, "spiffa: "+want) {
			t.Errorf("shots %s: %q, want %q", stdin, got, want)
		}
	}
}

// spiffa capture --no-overlays leaves the SVG layers out of the picture (a
// lineup's names here), --hold takes the same picture, and --json answers
// each shot's panels as info() tells of them, the page's console and its
// requests to another origin.
func TestCaptureHoldNoOverlaysJSON(t *testing.T) {
	t.Parallel()
	e, files, _ := captureEnv(t)
	e.publishModel("box", files, "box.glb")
	line := b64([]map[string]any{{"asset": "box", "version": 1, "label": "Box"}})
	dir := t.TempDir()
	named, bare := filepath.Join(dir, "named.png"), filepath.Join(dir, "bare.png")
	e.ok("capture", "box", "--query", "line="+line, "--size", "320x240", "--out", named)
	var said struct {
		Shots []struct {
			Panels []struct {
				Label, State, Profile string
			} `json:"panels"`
		} `json:"shots"`
		Console []struct {
			Type, Text string
		} `json:"console"`
		OffOrigin []string `json:"offOrigin"`
	}
	got := e.ok("capture", "box", "--query", "line="+line, "--size", "320x240", "--out", bare, "--hold", "--no-overlays", "--json")
	if err := json.Unmarshal([]byte(got), &said); err != nil {
		t.Fatalf("spiffa capture --json printed %q: %v", got, err)
	}
	if len(said.Shots) != 1 || len(said.Shots[0].Panels) != 1 || said.Shots[0].Panels[0].State != "ready" || said.Shots[0].Panels[0].Profile != "three" ||
		said.Console == nil || said.OffOrigin == nil || len(said.OffOrigin) != 0 {
		t.Errorf("spiffa capture --json: %s", got)
	}
	for _, m := range said.Console {
		if m.Type != "warning" {
			t.Errorf("the page's console: %+v", m)
		}
	}
	if share := differing(picture(t, named, 320, 240), picture(t, bare, 320, 240)); share == 0 {
		t.Errorf("--no-overlays left the lineup's names in the picture")
	}
}

// spiffa capture --thread ID looks from a note's camera with its view: the
// picture is the one --cam of that camera takes, byte for byte. A prefix
// no thread of the asset starts with is refused.
func TestCaptureThreadUsesItsCamera(t *testing.T) {
	t.Parallel()
	e, files, _ := captureEnv(t)
	e.publishModel("box", files, "box.glb")
	camera := `"camera": {"position": [1.5, 1.2, 2], "target": [0, 0, 0], "fov": 35, "projection": "perspective"}`
	view := `"view": {"role": "model", "backend": "webgl2", "size": [800, 600]}`
	var th api.Thread
	e.call(http.MethodPost, "/api/assets/box/-/threads", map[string]any{"body": "this corner",
		"anchor": json.RawMessage(`{"kind": "model", ` + notePin + `, ` + camera + `, ` + view + `}`)}, &th)

	dir := t.TempDir()
	note, cam := filepath.Join(dir, "note.png"), filepath.Join(dir, "cam.png")
	e.ok("capture", "box", "--thread", th.ID[:6], "--size", "320x240", "--out", note)
	e.ok("capture", "box", "--cam", "1.5,1.2,2,0,0,0,35", "--size", "320x240", "--out", cam)
	picture(t, note, 320, 240)
	a, _ := os.ReadFile(note)
	b, _ := os.ReadFile(cam)
	if !bytes.Equal(a, b) {
		t.Errorf("the note's capture differs from the --cam capture of its camera")
	}

	if got := e.fails("capture", "box", "--thread", "abcd"); got != "spiffa: no thread abcd on box\n" {
		t.Errorf("an unknown thread: %q", got)
	}
	if got := e.fails("capture", "box", "--thread", "abc"); !strings.HasPrefix(got, "spiffa: --thread abc: give at least 4 characters") {
		t.Errorf("a thread prefix too short: %q", got)
	}
}

// A capture that fails says the page's state in its words, writes no
// picture and leaves no browser.
func TestCaptureFailsWithPageState(t *testing.T) {
	t.Parallel()
	e, files, tmp := captureEnv(t)
	e.publishModel("bad", files, "corrupt.glb")
	out := filepath.Join(t.TempDir(), "bad.png")
	if got := e.fails("capture", "bad", "--out", out); got != "spiffa: capture: bad v1 is not ready: model-failed: Couldn't load this model\n" {
		t.Errorf("a corrupt model: %q", got)
	}
	noneLeft(t, tmp, out)
}

// A view that is not ready within --timeout fails naming the state it is
// in, writes no picture and leaves no browser.
func TestCaptureTimesOut(t *testing.T) {
	t.Parallel()
	look := fakeLook(t)
	e, files, tmp := captureEnv(t, filepath.Dir(look))
	e.publishModel("box", files, "box.glb")
	e.putProfile(store.Profile{ID: "fake", Title: "Fake", Form: "folder", Path: filepath.Dir(look), Entry: filepath.Base(look)})
	e.ok("profile", "record", "fake", "--dir", filepath.Dir(look), "--entry", filepath.Base(look), "--owner")
	out := filepath.Join(t.TempDir(), "stalled.png")
	// the limit is only that it does not hang: the browser's start on a slow
	// machine comes on top of the 5 s
	start := time.Now()
	got := e.fails("capture", "box", "--profile", "fake", "--query", "ps="+b64(map[string]bool{"stall": true}), "--timeout", "5", "--out", out)
	if took := time.Since(start); took > time.Minute || !strings.HasPrefix(got, "spiffa: capture: box v1 was not ready after 5 s: loading") {
		t.Errorf("a look that stalls, after %v: %q", took, got)
	}
	noneLeft(t, tmp, out)
}

// spiffa capture never takes a Three.js picture in place of the look asked
// for, or the asset's own look: a look with no build, one being built and
// one whose build failed each fail in the page's words, with no picture.
func TestCaptureRefusesFallbackLook(t *testing.T) {
	t.Parallel()
	folder := lookFolder(t)
	e, files, tmp := captureEnv(t, folder)
	e.publishModel("box", files, "box.glb")
	e.publishModel("char-test", files, "box.glb")
	e.putProfile(store.Profile{ID: "fake", Title: "Fake", Form: "folder", Path: folder, BuildCommand: strings.Fields(lookBuild),
		ArgDefaults: map[string]string{"copy": "main"}, Out: "out", Entry: "entry.js", Kinds: []string{"model"}, DefaultFor: []string{"char-*"}})
	e.putProfile(store.Profile{ID: "broken", Title: "Broken", Form: "folder", Path: folder, BuildCommand: []string{"node", "nope.mjs", "--copy", "{copy}"},
		ArgDefaults: map[string]string{"copy": "main"}, Out: "out", Entry: "entry.js"})
	out := filepath.Join(t.TempDir(), "look.png")
	refused := func(want string, args ...string) {
		t.Helper()
		got := e.fails(append([]string{"capture"}, append(args, "--out", out)...)...)
		if !strings.Contains(got, want) {
			t.Errorf("spiffa capture %v: %q, want it to say %q", args, got, want)
		}
		noneLeft(t, tmp, out)
	}
	refused("has no build yet", "box", "--profile", "fake")
	refused("asked for fake but drew three", "char-test")

	open := e.gate(folder)
	e.ok("profile", "build", "fake")
	refused("Building", "box", "--profile", "fake")
	open()
	e.ok("profile", "build", "broken")
	e.awaitBuild("broken", "", "failed")
	refused("Couldn't build", "box", "--profile", "broken")
}

// spiffa capture --copy NAME captures in the newest done build of that copy
// of the look; with none it asks for one and waits for it within
// --timeout. A copy's name that is not one is refused before anything
// runs.
func TestCaptureCopy(t *testing.T) {
	t.Parallel()
	folder := lookFolder(t)
	e, files, tmp := captureEnv(t, folder)
	e.publishModel("box", files, "box.glb")
	e.putProfile(store.Profile{ID: "fake", Title: "Fake", Form: "folder", Path: folder, BuildCommand: strings.Fields(lookBuild),
		ArgDefaults: map[string]string{"copy": "main"}, Out: "out", Entry: "entry.js"})
	e.ok("profile", "build", "fake", "--copy", "a")
	e.awaitBuild("fake", "a", "done")
	out := filepath.Join(t.TempDir(), "a.png")
	e.ok("capture", "box", "--profile", "fake", "--copy", "a", "--size", "320x240", "--out", out)
	picture(t, out, 320, 240)

	e.gate(folder)
	none := filepath.Join(t.TempDir(), "b.png")
	start := time.Now()
	got := e.with("CLAUDECODE=1").fails("capture", "box", "--profile", "fake", "--copy", "b", "--timeout", "5", "--out", none)
	if took := time.Since(start); took > time.Minute || !regexp.MustCompile(`^Build ([0-9a-f]{8}) of fake \(copy b\) is queued behind 1 build: waiting for it\n`+
		`spiffa: no done build of fake \(copy b\) after 5 s: building \(Build ([0-9a-f]{8}) is queued behind 1 build\)\n$`).MatchString(got) {
		t.Errorf("--copy b with its build held queued, after %v: %q", took, got)
	}
	if b := e.builds("fake", "b"); len(b) != 1 || b[0].State != "queued" {
		t.Errorf("the builds of copy b: %+v, want one queued", b)
	}
	noneLeft(t, tmp, none)

	// refused before any request: no server is started for it
	other := newEnv(t)
	if got := other.fails("capture", "box", "--copy", "B;x"); got != "spiffa: --copy B;x: give a copy's name of 1 to 40 lowercase letters, digits and '-', a letter or digit first\n" {
		t.Errorf("--copy B;x: %q", got)
	}
	if other.health() != nil {
		t.Errorf("--copy B;x started the server")
	}
}

// devtoolsShell is a headless shell the test starts with a DevTools port
// of its own, as the GPU Chrome is reached: its port and its ws address.
func devtoolsShell(t *testing.T) (port int, ws string) {
	t.Helper()
	port = freePort(t)
	// the profile is a folder of its own, removed once the shell's helper
	// processes have let go of it: on Windows they hold its files a moment after
	// the shell ends, which t.TempDir's removal does not wait for
	profile, err := os.MkdirTemp("", "devtools-shell-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for until := time.Now().Add(time.Minute); os.RemoveAll(profile) != nil && time.Now().Before(until); {
			time.Sleep(200 * time.Millisecond)
		}
	})
	shell := exec.Command(derivetest.HeadlessShell(t),
		"--remote-debugging-port="+strconv.Itoa(port), "--user-data-dir="+profile,
		// Ubuntu 24.04 lets no unprivileged program make the sandbox's namespaces;
		// Playwright's own launches add this too
		"--no-sandbox", "--use-gl=angle", "--use-angle=swiftshader", "--enable-unsafe-swiftshader", "about:blank")
	if err := shell.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = shell.Process.Kill()
		_ = shell.Wait()
	})
	for until := time.Now().Add(15 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		var v struct {
			WS string `json:"webSocketDebuggerUrl"`
		}
		if devtools(port, "version", &v) == nil && v.WS != "" {
			return port, v.WS
		}
		if time.Now().After(until) {
			t.Fatalf("the headless shell did not answer on port %d", port)
		}
	}
}

// devtools reads /json/<what> of the DevTools port into out.
func devtools(port int, what string, out any) error {
	c := http.Client{Timeout: 2 * time.Second}
	res, err := c.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/json/" + what)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return json.NewDecoder(res.Body).Decode(out)
}

// Without SPIFFA_CHROMIUM a capture is taken in the headless shell that
// playwright-core installed for its own version.
func TestCaptureWithPlaywrightsOwnShell(t *testing.T) {
	t.Parallel()
	e, files, _ := captureEnv(t)
	derivetest.HeadlessShell(t)
	e.vars = append(e.vars, "SPIFFA_CHROMIUM=")
	e.publishModel("box", files, "box.glb")
	out := filepath.Join(t.TempDir(), "own.png")
	if got := e.ok("capture", "box", "--size", "320x240", "--out", out); got != out+" 320×240 webgl2\n" {
		t.Errorf("spiffa capture printed %q", got)
	}
	picture(t, out, 320, 240)
}

// With no browser installed a capture says how to install one, and with no
// node how to get that, in a line.
func TestCaptureSaysWhatIsMissing(t *testing.T) {
	t.Parallel()
	e, files, _ := captureEnv(t)
	e.publishModel("box", files, "box.glb")
	none := e.with("SPIFFA_CHROMIUM=", "PLAYWRIGHT_BROWSERS_PATH="+t.TempDir())
	if got := none.fails("capture", "box", "--out", "x.png"); got != "spiffa: capture: the headless Chromium is not installed: run spiffa setup, or set SPIFFA_CHROMIUM\n" {
		t.Errorf("capture with no browser: %q", got)
	}
	// the server runs already, so only the command has no node
	bare := e.with("SPIFFA_NODE=", "PATH="+t.TempDir())
	if got := bare.fails("capture", "box", "--out", "x.png"); got != "spiffa: Node.js 20.9 or later is not installed: put it on the PATH or set SPIFFA_NODE, then run spiffa setup\n" {
		t.Errorf("capture with no node: %q", got)
	}
}

// spiffa capture --cdp captures in the browser at that address in a context
// of its own, and leaves the browser running without it.
func TestCaptureCDPLeavesBrowser(t *testing.T) {
	t.Parallel()
	e, files, _ := captureEnv(t)
	e.publishModel("box", files, "box.glb")
	port, ws := devtoolsShell(t)
	out := filepath.Join(t.TempDir(), "cdp.png")
	if got := e.ok("capture", "box", "--cdp", ws, "--size", "320x240", "--out", out); got != out+" 320×240 webgl2\n" {
		t.Errorf("spiffa capture --cdp printed %q", got)
	}
	picture(t, out, 320, 240)
	var version map[string]any
	if err := devtools(port, "version", &version); err != nil {
		t.Fatalf("the shell no longer answers /json/version: %v", err)
	}
	// the browser lets go of the page's service worker a moment after the
	// capture's context closed, and on a busy machine many
	var left []string
	derivetest.Eventually(t, "the shell to let go of the capture's targets", func() bool {
		var targets []struct{ Type, URL string }
		if err := devtools(port, "list", &targets); err != nil {
			t.Fatal(err)
		}
		left = left[:0]
		for _, target := range targets {
			if target.URL != "about:blank" {
				left = append(left, target.Type+" "+target.URL)
			}
		}
		return len(left) == 0
	})
}

// spiffa capture --cdp at an address no browser answers fails at once,
// naming the address, with no picture.
func TestCaptureCDPGone(t *testing.T) {
	t.Parallel()
	e, files, tmp := captureEnv(t)
	e.publishModel("box", files, "box.glb")
	ws := "ws://127.0.0.1:" + strconv.Itoa(freePort(t)) + "/devtools/browser/x"
	out := filepath.Join(t.TempDir(), "gone.png")
	start := time.Now()
	got := e.fails("capture", "box", "--cdp", ws, "--out", out)
	if took := time.Since(start); took > time.Minute || !strings.HasPrefix(got, "spiffa: capture: no browser at "+ws+": ") {
		t.Errorf("a cdp address no browser answers, after %v: %q", took, got)
	}
	noneLeft(t, tmp, out)
}

// An agent captures too, and recalls the owner's bookmarks without
// changing them: --view 1-9 looks from the bookmark's camera with its view.
func TestCaptureUnderAgent(t *testing.T) {
	t.Parallel()
	e, files, _ := captureEnv(t)
	e.publishModel("box", files, "box.glb")
	saved := map[string]any{"camera": map[string]any{"position": []float64{1.5, 1.2, 2}, "target": []float64{0, 0, 0}, "fov": 35, "projection": "perspective"},
		"view": map[string]any{"role": "model", "override": "clay"}}
	e.call(http.MethodPut, "/api/assets/box/-/views/3", saved, nil)
	meta := func() string {
		var a api.AssetDetail
		e.call(http.MethodGet, "/api/assets/box", nil, &a)
		return string(a.Meta)
	}
	before := meta()

	agent := e.with("CLAUDECODE=1")
	dir := t.TempDir()
	bookmark, cam := filepath.Join(dir, "bookmark.png"), filepath.Join(dir, "cam.png")
	agent.ok("capture", "box", "--view", "3", "--size", "320x240", "--out", bookmark)
	agent.ok("capture", "box", "--cam", "1.5,1.2,2,0,0,0,35", "--query", "o=clay", "--size", "320x240", "--out", cam)
	picture(t, bookmark, 320, 240)
	a, _ := os.ReadFile(bookmark)
	b, _ := os.ReadFile(cam)
	if !bytes.Equal(a, b) {
		t.Errorf("the bookmark's capture differs from the capture of its camera in clay")
	}
	if after := meta(); after != before {
		t.Errorf("the capture changed the asset's meta: %s, was %s", after, before)
	}
	if got := agent.fails("capture", "box", "--view", "4"); got != "spiffa: box has no bookmark 4\n" {
		t.Errorf("an empty bookmark: %q", got)
	}
}

// A note's or a bookmark's view becomes the address's keys as Go to view
// shows it: an orthographic camera, the look's build and settings, the
// overlays and the pose; a view with no look is Three.js, and a named view
// counts only without a camera.
func TestCaptureAnchorKeys(t *testing.T) {
	t.Parallel()
	for anchor, want := range map[string]string{
		`{"camera": {"position": [1, 2, 3], "target": [0, 0.85, 0], "fov": 28, "projection": "orthographic", "height": 2.5},
		  "view": {"role": "lod:far", "override": "clay", "profile": {"id": "look", "build": "abc", "settings": {"ground": false}},
		           "xray": true, "concept": 0.5, "fit": "figure", "figure": true, "preset": "front", "stand": {"count": 16}},
		  "pose": {"clip": "wave", "time": 1.24, "shapes": "manual", "morphs": {"Smile": 1}}}`: "cam=1.000,2.000,3.000,0.000,0.850,0.000,28.000,2.500&clip=wave&concept=0.5&figure=1&fit=figure" +
			"&mo=" + b64(map[string]int{"Smile": 1}) + "&o=clay&ortho=1&profile=look:abc&ps=" + b64(map[string]bool{"ground": false}) +
			"&role=lod:far&shapes=manual&stand=" + b64(map[string]int{"count": 16}) + "&t=1.240&xray=1",
		`{"view": {"override": "none", "preset": "side", "pose": {"clip": "idle", "time": 0.5, "shapes": "rules"}}}`: "clip=idle&preset=side&profile=three&t=0.500",
		`{"camera": {"position": [1, 1, 1], "target": [0, 0, 0], "fov": 40, "projection": "perspective"}}`:           "cam=1.000,1.000,1.000,0.000,0.000,0.000,40.000",
		`{"view": {"role": "model", "level": "lod:far", "override": "none"}}`:                                        "profile=three&role=lod:far",
	} {
		keys := url.Values{}
		if err := anchorKeys(keys, json.RawMessage(anchor)); err != nil {
			t.Fatal(err)
		}
		if got, _ := url.QueryUnescape(keys.Encode()); got != want {
			t.Errorf("the keys of %s:\n got %s\nwant %s", anchor, got, want)
		}
	}
	if err := anchorKeys(url.Values{}, json.RawMessage(`null`)); err == nil || err.Error() != "it keeps no view to look from" {
		t.Errorf("a general thread: %v", err)
	}
}

// A thread's or a bookmark's orthographic projection goes with its camera:
// --cam gives a perspective camera, and a named view takes the camera's
// place. The look's settings go when --profile or --copy names another look,
// and stay for another build of the same one.
func TestCaptureReplacedKeys(t *testing.T) {
	t.Parallel()
	ortho := `{"camera": {"position": [1, 2, 3], "target": [0, 0, 0], "fov": 28, "projection": "orthographic", "height": 2.5},
		"view": {"profile": {"id": "look", "build": "abc", "settings": {"ground": false}}}}`
	anchored := func() url.Values {
		keys := url.Values{}
		if err := anchorKeys(keys, json.RawMessage(ortho)); err != nil {
			t.Fatal(err)
		}
		if keys.Get("ortho") != "1" || !keys.Has("ps") {
			t.Fatalf("the anchor's keys: %s", keys.Encode())
		}
		return keys
	}

	keys := anchored()
	camKeys(keys, "1,1,1,0,0,0,40")
	if keys.Has("ortho") || keys.Get("cam") != "1,1,1,0,0,0,40" {
		t.Errorf("--cam over an orthographic note: %s", keys.Encode())
	}
	keys = anchored()
	if err := viewKeys(keys, api.AssetDetail{}, "front"); err != nil {
		t.Fatal(err)
	}
	if keys.Has("ortho") || keys.Has("cam") || keys.Get("preset") != "front" {
		t.Errorf("--view front over an orthographic note: %s", keys.Encode())
	}

	for profile, kept := range map[string]bool{"other": false, "other:def": false, "three": false, "look": true, "look:def": true} {
		keys = anchored()
		setLook(keys, profile)
		if keys.Get("profile") != profile || keys.Has("ps") != kept {
			t.Errorf("--profile %s over the look look:abc: %s, want its settings kept %v", profile, keys.Encode(), kept)
		}
	}
}
