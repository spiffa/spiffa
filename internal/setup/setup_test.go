package setup

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/layout"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// TestMain lets the test binary stand in for node, npm, git, ffmpeg, ffprobe
// and systemctl.
func TestMain(m *testing.M) {
	says := func(line string) func([]string) int {
		return func([]string) int { fmt.Println(line); return 0 }
	}
	testenv.Dispatch(map[string]func([]string) int{
		"node": fakeNode, "npm": fakeNPM,
		"git":       says("git version 2.51.0"),
		"ffmpeg":    says("ffmpeg version 8.0.1-static Copyright (c) 2000-2025 the FFmpeg developers\nbuilt with gcc"),
		"ffprobe":   func([]string) int { fmt.Fprintln(os.Stderr, "ffprobe: no such library"); return 3 },
		"systemctl": func([]string) int { fmt.Println(os.Getenv(systemdVar)); return 0 },
	})
	os.Exit(m.Run())
}

// What the fakes read and write: calls is the file that gets a line for each
// download, and mode how it goes; browser is the headless shell playwright
// has, whose words tell how it is (works, damaged, bare); systemd is what
// systemctl says.
const (
	callsVar, modeVar, browserVar, nodeVar, systemdVar = "FAKE_CALLS", "FAKE_MODE", "FAKE_BROWSER", "FAKE_NODE_VERSION", "FAKE_SYSTEMD"
	// saidVar names a file with what Setup has said so far, which a slow
	// download goes by.
	saidVar = "FAKE_SAID"

	failing   = "fail"    // the download fails half-way
	hanging   = "hang"    // it never ends
	noNetwork = "offline" // it reaches no server
	slow      = "slow"    // it goes on once Setup has said how far it is
	early     = "early"   // it fails before it changes anything

	ownedByRoot = "cache" // npm cannot write in its cache

	works, damaged, bare = "works", "damaged", "bare"
)

// noteCall adds a download to the calls: where it ran, its arguments, and
// the variables that matter to it.
func noteCall(name string, args []string) {
	f, err := os.OpenFile(os.Getenv(callsVar), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	dir, _ := os.Getwd()
	fmt.Fprintf(f, "%s %s | in %s, PATH=%s, home %q, gc %q, temp %s, pid %d\n", name, strings.Join(args, " "), dir,
		os.Getenv("PATH"), os.Getenv("SPIFFA_HOME"), os.Getenv("PLAYWRIGHT_SKIP_BROWSER_GC"), os.TempDir(), os.Getpid())
}

// What npm and playwright say when they reach no server.
const (
	npmOffline = `npm warn exec a warning of npm's
npm error code EAI_AGAIN
npm error syscall getaddrinfo
npm error errno EAI_AGAIN
npm error request to https://registry.npmjs.org/sharp failed, reason: getaddrinfo EAI_AGAIN registry.npmjs.org
npm error     at ClientRequest.<anonymous> (/usr/lib/node_modules/npm/node_modules/minipass-fetch/lib/index.js:130:14)
npm error A complete log of this run can be found in: /home/u/.npm/_logs/2026-12-20T04_00_00_000Z-debug-0.log`
	npmFails = `npm error code EINTEGRITY
npm error sha512-x integrity checksum failed when using sha512
npm error     at somewhere (/npm/lib/index.js:1:1)
npm error A complete log of this run can be found in: /home/u/.npm/_logs/debug-0.log`
	npmCache = `npm error code EACCES
npm error syscall open
npm error path /home/u/.npm/_cacache/tmp/a
npm error errno EACCES
npm error
npm error Your cache folder contains root-owned files, due to a bug in
npm error previous versions of npm which has since been addressed.
npm error
npm error To permanently fix this problem, please run:
npm error   sudo chown -R 1000:1000 "/home/u/.npm"
npm error A complete log of this run can be found in: /home/u/.npm/_logs/debug-0.log`
	playwrightOffline = `Downloading Chrome Headless Shell 153.0.1.2 (playwright chromium-headless-shell v1243)
Error: getaddrinfo ENOTFOUND cdn.playwright.dev
    at GetAddrInfoReqWrap.onlookupall [as oncomplete] (node:dns:122:26)`
)

// awaitSaid waits until Setup has said line after what it had said before
// from, and is where the line ends.
func awaitSaid(from int, line string) (end int) {
	for until := time.Now().Add(5 * time.Minute); time.Now().Before(until); time.Sleep(5 * time.Millisecond) {
		said, err := os.ReadFile(os.Getenv(saidVar))
		if err != nil {
			panic(err)
		}
		if i := strings.Index(string(said[from:]), line); i >= 0 {
			return from + i + len(line)
		}
	}
	panic("Setup never said " + line)
}

// halfway leaves what a download has not all got yet in the temp folder,
// and goes on as the mode says; it returns only when the download goes on.
func halfway(name string, fails, offlineWords string) (code int, stop bool) {
	half := filepath.Join(os.TempDir(), "half-a-download")
	// what npm left there stays as it is: while it was written anew setup would
	// see it go, and count it twice
	if _, err := os.Stat(half); err != nil {
		if err := os.WriteFile(half, bytes.Repeat([]byte("half"), 1<<20), 0o600); err != nil {
			panic(err)
		}
	}
	switch os.Getenv(modeVar) {
	case name + " " + failing:
		fmt.Fprintln(os.Stderr, fails)
		return 1, true
	case name + " " + noNetwork:
		fmt.Fprintln(os.Stderr, offlineWords)
		return 1, true
	case name + " " + ownedByRoot:
		fmt.Fprintln(os.Stderr, npmCache)
		return 1, true
	case name + " " + hanging:
		time.Sleep(time.Hour)
	case name + " " + slow:
		// the download came, is unpacked, and goes; then a smaller one comes
		fmt.Println("|████████| 100% of 4.2 MiB")
		said := awaitSaid(0, "  ... unpacking, after")
		// setup may have looked how much there is before the file was, and
		// what came by now as it was said; the next look has seen the file
		said = awaitSaid(said, "  ... unpacking, after")
		if err := os.Remove(half); err != nil {
			panic(err)
		}
		fmt.Println("Chrome Headless Shell 153.0.1.2 downloaded to /cache")
		said = awaitSaid(said, "  ... 4 MB so far, after")
		if err := os.WriteFile(half, bytes.Repeat([]byte("half"), 1<<18), 0o600); err != nil {
			panic(err)
		}
		awaitSaid(said, "  ... 5 MB so far, after")
	}
	return 0, false
}

// fakeNPM is npm ci: it writes the packages it has, sharp's program among
// them when the optional ones are asked for, and last the file that tells
// they are all there.
func fakeNPM(args []string) int {
	noteCall("npm", args)
	if os.Getenv(modeVar) == "npm "+early {
		return 1
	}
	if err := errors.Join(os.RemoveAll("node_modules"), os.MkdirAll(filepath.Join("node_modules", "playwright-core"), 0o755)); err != nil {
		panic(err)
	}
	if code, stop := halfway("npm", npmFails, npmOffline); stop {
		return code
	}
	if slices.Contains(args, "--include=optional") {
		if err := os.WriteFile(filepath.Join("node_modules", "sharp"), nil, 0o644); err != nil {
			panic(err)
		}
	}
	if err := os.WriteFile(filepath.Join("node_modules", ".package-lock.json"), []byte("{}"), 0o644); err != nil {
		panic(err)
	}
	return 0
}

// fakeNode is node for --version, doctor.mjs and playwright-core's cli.js.
func fakeNode(args []string) int {
	says := func(answer map[string]any) int {
		line, _ := json.Marshal(answer)
		fmt.Println(string(line))
		if answer["error"] != nil {
			return 1
		}
		return 0
	}
	switch {
	case args[0] == "--version":
		fmt.Println(cmp.Or(os.Getenv(nodeVar), "v22.11.0"))
		return 0
	case filepath.Base(args[0]) == "doctor.mjs" && args[1] == "pictures":
		if _, err := os.Stat(filepath.Join(filepath.Dir(args[0]), "node_modules", "sharp")); err != nil {
			return says(map[string]any{"error": "Could not load the sharp module"})
		}
		return says(map[string]any{"version": "0.35.5"})
	case filepath.Base(args[0]) == "doctor.mjs":
		path := cmp.Or(os.Getenv("SPIFFA_CHROMIUM"), os.Getenv(browserVar))
		switch is, err := os.ReadFile(path); {
		case err != nil:
			return says(map[string]any{"error": "the headless Chromium is not installed: run spiffa setup, or set SPIFFA_CHROMIUM", "missing": true})
		case string(is) == damaged:
			return says(map[string]any{"error": "it crashed at once"})
		case string(is) == bare:
			return says(map[string]any{"error": "it needs system libraries", "fix": "run sudo install-deps"})
		}
		return says(map[string]any{"version": "153.0.1.2", "path": path})
	}
	noteCall("node", args)
	if code, stop := halfway("node", "Error: the disk is full\n    at somewhere", playwrightOffline); stop {
		return code
	}
	// one that has playwright's mark, damaged or not, is installed
	if _, err := os.Stat(os.Getenv(browserVar)); err != nil || slices.Contains(args, "--force") {
		is := works
		if mode := os.Getenv(modeVar); mode == "node "+bare || mode == "node "+damaged && !slices.Contains(args, "--force") {
			is = strings.TrimPrefix(mode, "node ")
		}
		if err := os.WriteFile(os.Getenv(browserVar), []byte(is), 0o600); err != nil {
			panic(err)
		}
	}
	return 0
}

// tools are the tools a binary holds, as small as Setup takes them.
var tools = fstest.MapFS{
	"package.json":      {Data: []byte(`{"name": "tools"}`)},
	"package-lock.json": {Data: []byte(`{}`)},
	"doctor.mjs":        {Data: []byte("// the fake node answers for it\n")},
}

// fixture is a home with no tools in it, and the fakes on the build PATH.
type fixture struct {
	*testing.T
	cfg        config.Config
	bin, calls string
	// browser is the headless shell playwright has.
	browser string
	out     bytes.Buffer
}

func newFixture(t *testing.T) *fixture {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{T: t, bin: filepath.Join(dir, "bin"), calls: filepath.Join(dir, "calls"), browser: filepath.Join(dir, "headless-shell")}
	home := filepath.Join(dir, "a home")
	if err := os.Mkdir(f.bin, 0o755); err != nil {
		t.Fatal(err)
	}
	testenv.FakeProgram(t, f.bin, "npm")
	t.Setenv(callsVar, f.calls)
	t.Setenv(browserVar, f.browser)
	t.Setenv(modeVar, "")
	t.Setenv(nodeVar, "")
	t.Setenv("SPIFFA_HOME", home)
	t.Setenv("SPIFFA_CHROMIUM", "")
	t.Setenv("PLAYWRIGHT_SKIP_BROWSER_GC", "")
	// port 1 is nobody's: no server answers there
	f.cfg = config.Config{Version: "1.2.3", Home: home, Host: "127.0.0.1", Port: 1, Node: testenv.FakeProgram(t, f.bin, "node"), BuildPath: f.bin}
	f.cfg.Layout = layout.Layout{Exe: filepath.Join(dir, "spiffa"), ToolsHome: filepath.Join(home, "tools"), DeriveDir: filepath.Join(home, "tools", "derive")}
	f.cfg.DeriveDir = f.cfg.Layout.DeriveDir
	f.cfg.Here = f.cfg.Programs
	return f
}

func (f *fixture) setup() error {
	_, err := f.install()
	return err
}

func (f *fixture) install() (installed bool, err error) {
	f.out.Reset()
	return Setup(f.Context(), f.cfg, tools, &f.out)
}

// chromium makes a headless shell of the user's own, which is so, for
// SPIFFA_CHROMIUM.
func (f *fixture) chromium(is string) string {
	f.Helper()
	path := filepath.Join(f.TempDir(), "chromium-"+is)
	if err := os.WriteFile(path, []byte(is), 0o600); err != nil {
		f.Fatal(err)
	}
	return path
}

// called are the downloads since the last call, each without where and how it
// ran, and the whole lines.
func (f *fixture) called() (calls, lines []string) {
	f.Helper()
	data, err := os.ReadFile(f.calls)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		f.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		call, _, _ := strings.Cut(line, " | ")
		calls, lines = append(calls, call), append(lines, line)
	}
	if err := os.WriteFile(f.calls, nil, 0o600); err != nil {
		f.Fatal(err)
	}
	return calls, lines
}

// whole checks that nothing but the tools and the lock is in the tools'
// home: no download that was not all got.
func (f *fixture) whole() {
	f.Helper()
	left, err := os.ReadDir(f.cfg.Layout.ToolsHome)
	if err != nil {
		f.Fatal(err)
	}
	for _, e := range left {
		if strings.HasPrefix(e.Name(), scratch) && e.IsDir() {
			f.Errorf("%s is left in the tools' home", e.Name())
		}
	}
}

func (f *fixture) npmCall() string {
	return "npm ci --include=optional --no-audit --no-fund --fetch-retries=1 --fetch-retry-mintimeout=1000 --fetch-retry-maxtimeout=3000"
}

func (f *fixture) browserCall(more ...string) string {
	return strings.Join(append(append([]string{"node", filepath.Join(f.cfg.DeriveDir, "node_modules", "playwright-core", "cli.js"), "install", "--only-shell"}, more...), "chromium"), " ")
}

// Setup unpacks the tools, installs their packages, then the browser, each
// said with its size before, in the tools' folder, on the build PATH, with
// none of Spiffa's settings, and leaves the browsers of other programs; a
// second one downloads nothing.
func TestSetupInstallsOnce(t *testing.T) {
	f := newFixture(t)
	if installed, err := f.install(); err != nil || !installed {
		t.Fatalf("setup: installed %t, %v\n%s", installed, err, &f.out)
	}
	calls, lines := f.called()
	if want := []string{f.npmCall(), f.browserCall()}; !slices.Equal(calls, want) {
		t.Fatalf("setup ran\n%q, want\n%q", calls, want)
	}
	for i, gc := range []string{"", "1"} {
		if want := fmt.Sprintf(" | in %s, PATH=%s, home \"\", gc %q, temp %s", f.cfg.DeriveDir, f.bin, gc, filepath.Join(f.cfg.Layout.ToolsHome, scratch)); !strings.Contains(lines[i], want) {
			t.Errorf("setup ran %q, want it with %q", lines[i], want)
		}
	}
	said := f.out.String()
	for _, want := range []string{"with npm (about 15 MB to download)", "into Playwright's cache (about 120 MB to download, and 400 MB of disk while it is unpacked)", "The headless Chromium works (153.0.1.2)."} {
		if !strings.Contains(said, want) {
			t.Errorf("setup says nothing of %q:\n%s", want, said)
		}
	}
	f.whole()
	if err := derive.Installed(f.cfg.DeriveDir); err != nil {
		t.Errorf("after setup: %v", err)
	}

	if installed, err := f.install(); err != nil || installed {
		t.Fatalf("a second setup: installed %t, %v", installed, err)
	}
	if calls, _ := f.called(); len(calls) > 0 {
		t.Errorf("a second setup ran %q, want nothing", calls)
	}
	if strings.Contains(f.out.String(), "MB") {
		t.Errorf("a second setup says it downloads:\n%s", &f.out)
	}
}

// Setup says nothing of a download it has not begun, and names the download
// before it runs.
func TestSetupSaysBeforeItDownloads(t *testing.T) {
	for _, program := range []string{"npm", "node"} {
		f := newFixture(t)
		t.Setenv(modeVar, program+" "+failing)
		if err := f.setup(); err == nil {
			t.Fatalf("setup with a failing %s succeeds", program)
		}
		if said := f.out.String(); !strings.Contains(said, "about 15 MB") || strings.Contains(said, "about 120 MB") != (program == "node") {
			t.Errorf("setup whose %s fails says:\n%s", program, said)
		}
	}
}

// With SPIFFA_CHROMIUM set setup installs no browser, and fails when that
// one does not work.
func TestSetupLeavesChromiumSetting(t *testing.T) {
	f := newFixture(t)
	f.cfg.Chromium = f.chromium(works)
	if err := f.setup(); err != nil {
		t.Fatal(err)
	}
	f.cfg.Chromium = f.chromium(damaged)
	if err := f.setup(); err == nil || !strings.Contains(err.Error(), "it crashed at once") {
		t.Errorf("setup with a SPIFFA_CHROMIUM that does not start: %v", err)
	}
	if calls, _ := f.called(); !slices.Equal(calls, []string{f.npmCall()}) {
		t.Errorf("setup with SPIFFA_CHROMIUM ran %q, want npm alone", calls)
	}
}

// sharp, which makes the thumbnails, runs on Node.js 20.9 or later.
func TestSetupNeedsNode20_9(t *testing.T) {
	for version, want := range map[string]bool{"v18.19.0": false, "v20.0.0": false, "v20.8.1": false, "v20.9.0": true, "v20.18.1": true, "v21.0.0": true,
		"v22.11.0": true, "v9.11.0": false, "v100.0.0": true, "": false, "node": false, "v22": false} {
		if got := nodeWorks(version); got != want {
			t.Errorf("nodeWorks(%q) = %t", version, got)
		}
	}
	f := newFixture(t)
	t.Setenv(nodeVar, "v20.8.1")
	if err := f.setup(); err == nil || !strings.Contains(err.Error(), "Node.js 20.8.1") || !strings.Contains(err.Error(), "need Node.js 20.9 or later") {
		t.Errorf("setup with Node.js 20.8: %v", err)
	}
	f.cfg.Node, f.cfg.Here.Node = "", ""
	if err := f.setup(); !errors.Is(err, config.ErrNoNode) || !strings.Contains(err.Error(), "Node.js 20.9 or later") {
		t.Errorf("setup without a node: %v, want %v", err, config.ErrNoNode)
	}
	if calls, _ := f.called(); len(calls) > 0 {
		t.Errorf("setup without a node it can use ran %q", calls)
	}
}

// Packages that are all there by npm's word and make no picture, as when the
// user's .npmrc leaves the optional ones out, sharp's program among them, are
// told by doctor, and installed again by setup.
func TestSetupMendsPackagesWithoutSharp(t *testing.T) {
	f := newFixture(t)
	if err := f.setup(); err != nil {
		t.Fatal(err)
	}
	f.called()
	if err := os.Remove(filepath.Join(f.cfg.DeriveDir, "node_modules", "sharp")); err != nil {
		t.Fatal(err)
	}
	if c := thumbnailTools(t.Context(), f.cfg); c.State != Fail || !strings.Contains(c.Detail, "Could not load the sharp module") || c.Fix != "run spiffa setup" {
		t.Errorf("doctor of tools whose sharp does not load: %+v", c)
	}
	if installed, err := f.install(); err != nil || !installed {
		t.Errorf("setup of tools whose sharp does not load: installed %t, %v", installed, err)
	}
	if calls, _ := f.called(); !slices.Equal(calls, []string{f.npmCall()}) {
		t.Errorf("setup of tools whose sharp does not load ran %q, want npm", calls)
	}
	if c := thumbnailTools(t.Context(), f.cfg); c.State != OK || !strings.HasPrefix(c.Detail, "sharp 0.35.5, ") {
		t.Errorf("doctor after that: %+v", c)
	}
}

// A browser that Playwright takes for installed and that does not start is
// installed again; one that is sound and lacks the system's libraries is
// left alone, with what installs them, and nothing is downloaded.
func TestSetupMendsADamagedBrowser(t *testing.T) {
	f := newFixture(t)
	if err := os.WriteFile(f.browser, []byte(damaged), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.setup(); err != nil {
		t.Fatalf("setup over a damaged browser: %v", err)
	}
	if calls, _ := f.called(); !slices.Equal(calls, []string{f.npmCall(), f.browserCall("--force")}) {
		t.Errorf("setup over a damaged browser ran %q", calls)
	}
	if said := f.out.String(); !strings.Contains(said, "The headless Chromium is damaged: installing it again (about 120 MB") {
		t.Errorf("setup over a damaged browser says:\n%s", said)
	}

	// and one that an install left damaged
	if err := os.Remove(f.browser); err != nil {
		t.Fatal(err)
	}
	t.Setenv(modeVar, "node "+damaged)
	if err := f.setup(); err != nil {
		t.Fatalf("setup whose install leaves a damaged browser: %v", err)
	}
	if calls, _ := f.called(); !slices.Equal(calls, []string{f.browserCall(), f.browserCall("--force")}) {
		t.Errorf("setup whose install leaves a damaged browser ran %q", calls)
	}
	t.Setenv(modeVar, "")

	if err := os.WriteFile(f.browser, []byte(bare), 0o600); err != nil {
		t.Fatal(err)
	}
	if installed, err := f.install(); installed || err == nil || err.Error() != "it needs system libraries: run sudo install-deps" {
		t.Errorf("setup with a browser that lacks its libraries: installed %t, %v", installed, err)
	}
	if calls, _ := f.called(); len(calls) > 0 || strings.Contains(f.out.String(), "MB") {
		t.Errorf("setup with a browser that lacks its libraries ran %q and says:\n%s", calls, &f.out)
	}

	// and one that setup itself installed on such a system
	if err := os.Remove(f.browser); err != nil {
		t.Fatal(err)
	}
	t.Setenv(modeVar, "node "+bare)
	if installed, err := f.install(); !installed || err == nil || !strings.HasSuffix(err.Error(), "run sudo install-deps") {
		t.Errorf("setup on a system without the libraries: installed %t, %v", installed, err)
	}
	if calls, _ := f.called(); !slices.Equal(calls, []string{f.browserCall()}) {
		t.Errorf("setup on a system without the libraries ran %q, want one install", calls)
	}
}

// The browser setup found to work is the one the server draws with, wherever
// this window's variables had Playwright look for it; once it is gone,
// Playwright's own is looked for again, and what fails waits for a setup.
func TestTheServerDrawsWithTheBrowserSetupFound(t *testing.T) {
	f := newFixture(t)
	if got := derive.Chromium(f.cfg); got != "" {
		t.Errorf("before setup the browser is %q, want playwright's own", got)
	}
	if err := f.setup(); err != nil {
		t.Fatal(err)
	}
	// the server's environment names another place
	t.Setenv(browserVar, filepath.Join(t.TempDir(), "elsewhere"))
	if got := derive.ToolsFor(f.cfg).Chromium; got != f.browser {
		t.Errorf("the server draws with %q, want %s", got, f.browser)
	}
	if c := browser(t.Context(), f.cfg); c.State != OK || c.Detail != "Chromium 153.0.1.2, "+f.browser {
		t.Errorf("doctor's browser: %+v", c)
	}
	own := f.cfg
	own.Chromium = f.chromium(works)
	if got := derive.ToolsFor(own).Chromium; got != own.Chromium {
		t.Errorf("with SPIFFA_CHROMIUM the server draws with %q", got)
	}
	if err := os.Remove(f.browser); err != nil {
		t.Fatal(err)
	}
	if gone := derive.ToolsFor(f.cfg); gone.Chromium != "" || gone.StampOf("browser") != "none" || gone.StampOf("gltf") == "none" {
		t.Errorf("once the browser is gone the tools are %q with the stamps %q", gone.Chromium, gone.Stamps)
	}
}

// A download says how far it is while it runs: how much came in all, also
// once it was unpacked and the next began, and meanwhile that it is unpacked.
// The download goes on only once each was said, however long that takes.
func TestSetupSaysHowFarItIs(t *testing.T) {
	before := progressEvery
	progressEvery = 20 * time.Millisecond
	t.Cleanup(func() { progressEvery = before })
	f := newFixture(t)
	t.Setenv(modeVar, "node "+slow)
	path := filepath.Join(t.TempDir(), "said")
	said, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer said.Close()
	t.Setenv(saidVar, path)
	if _, err := Setup(t.Context(), f.cfg, tools, said); err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// each once, whatever the looks between say again
	var lines []string
	for _, line := range regexp.MustCompile(`(?m)^  \.\.\. (.*), after \d+ s$`).FindAllStringSubmatch(string(text), -1) {
		if len(lines) == 0 || lines[len(lines)-1] != line[1] {
			lines = append(lines, line[1])
		}
	}
	if i := slices.Index(lines, "unpacking"); i < 0 || !slices.Equal(lines[i:], []string{"unpacking", "4 MB so far", "5 MB so far"}) {
		t.Errorf("setup with a slow download says how far it is as %q, in\n%s", lines, text)
	}
}

// Without a connection setup says so in a line, with where npm's log is, and
// never a stack trace; another failure of npm's is told in npm's first words,
// with the command npm says mends it, which spiffa setup alone would not. The
// error tells what is off: with the packages there, what the browser draws.
func TestSetupSaysWhyADownloadFailed(t *testing.T) {
	for mode, want := range map[string]string{
		"npm " + ownedByRoot: `installing the npm packages: npm says: Your cache folder contains root-owned files, due to a bug in; npm says to run: sudo chown -R 1000:1000 "/home/u/.npm" (npm's log: /home/u/.npm/_logs/debug-0.log)`,
		"npm " + noNetwork:   "installing the npm packages: no connection to the npm registry (EAI_AGAIN): run spiffa setup again once there is one (npm's log: /home/u/.npm/_logs/2026-12-20T04_00_00_000Z-debug-0.log)",
		"npm " + failing:     "installing the npm packages: npm says: sha512-x integrity checksum failed when using sha512 (npm's log: /home/u/.npm/_logs/debug-0.log)",
		"node " + noNetwork:  "installing the headless Chromium: no connection to Playwright's server (ENOTFOUND): run spiffa setup again once there is one",
		"node " + failing:    "installing the headless Chromium: Playwright says: the disk is full",
	} {
		f := newFixture(t)
		t.Setenv(modeVar, mode)
		err := f.setup()
		if err == nil || err.Error() != want {
			t.Errorf("setup with %s: %v, want %s", mode, err, want)
		}
		off := offPictures
		if strings.HasPrefix(mode, "node ") {
			off = offBrowser
		}
		if u, _ := errors.AsType[Unfinished](err); u.Off != off {
			t.Errorf("setup with %s says that %q is off, want %q", mode, u.Off, off)
		}
	}
}

// Setup without an npm says where it looked.
func TestSetupNeedsNPM(t *testing.T) {
	f := newFixture(t)
	f.cfg.BuildPath = t.TempDir()
	if err := f.setup(); err == nil || !strings.Contains(err.Error(), "npm is not on the PATH the tools run with ("+f.cfg.BuildPath+")") {
		t.Errorf("setup without npm: %v", err)
	}
}

// A download that fails half-way leaves neither packages that look
// installed nor what it downloaded, says why, and the next setup goes on
// from there.
func TestSetupCleansUpAfterAFailure(t *testing.T) {
	f := newFixture(t)
	modules := filepath.Join(f.cfg.DeriveDir, "node_modules")
	t.Setenv(modeVar, "npm "+failing)
	if err := f.setup(); err == nil || !strings.Contains(err.Error(), "npm says: ") {
		t.Errorf("setup whose npm fails: %v", err)
	}
	if _, err := os.Lstat(modules); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("after npm failed %s is there (%v)", modules, err)
	}
	f.whole()
	t.Setenv(modeVar, "node "+failing)
	if installed, err := f.install(); err == nil || !installed || !strings.Contains(err.Error(), "installing the headless Chromium: ") {
		t.Errorf("setup whose browser fails: installed %t, %v; want the packages installed", installed, err)
	}
	f.whole()
	if calls, _ := f.called(); !slices.Equal(calls, []string{f.npmCall(), f.npmCall(), f.browserCall()}) {
		t.Errorf("the two setups ran %q", calls)
	}

	// and what a killed one left there goes with the next
	if err := os.Mkdir(filepath.Join(f.cfg.Layout.ToolsHome, scratch+"123"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(modeVar, "")
	if err := f.setup(); err != nil {
		t.Fatal(err)
	}
	f.whole()
	if calls, _ := f.called(); !slices.Equal(calls, []string{f.browserCall()}) {
		t.Errorf("the setup after the browser's failure ran %q, want the browser's install alone", calls)
	}
}

// Packages of an older version stay when npm could not begin to replace
// them.
func TestSetupKeepsOlderPackagesNPMLeft(t *testing.T) {
	f := newFixture(t)
	if err := f.setup(); err != nil {
		t.Fatal(err)
	}
	packages := filepath.Join(f.cfg.DeriveDir, "node_modules", ".package-lock.json")
	before := time.Now().Add(-24 * time.Hour)
	if err := os.Chtimes(packages, before, before); err != nil {
		t.Fatal(err)
	}
	t.Setenv(modeVar, "npm "+early)
	if err := f.setup(); err == nil {
		t.Fatal("setup whose npm fails succeeds")
	}
	if _, err := os.Stat(packages); err != nil {
		t.Errorf("the older packages: %v", err)
	}
	if derive.Installed(f.cfg.DeriveDir) == nil {
		t.Error("the older packages are taken for this version's")
	}
}

// A setup that is stopped ends at once, its download with it, and leaves
// nothing of it.
func TestSetupStops(t *testing.T) {
	for _, program := range []string{"npm", "node"} {
		f := newFixture(t)
		t.Setenv(modeVar, program+" "+hanging)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { _, err := Setup(ctx, f.cfg, tools, &bytes.Buffer{}); done <- err }()
		var pid int
		derivetest.Eventually(t, program+" to hang", func() bool {
			half, _ := filepath.Glob(filepath.Join(f.cfg.Layout.ToolsHome, scratch+"*", "half-a-download"))
			data, _ := os.ReadFile(f.calls)
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			if last := lines[len(lines)-1]; strings.HasPrefix(last, program+" ") {
				_, at, _ := strings.Cut(last, ", pid ")
				pid, _ = strconv.Atoi(at)
			}
			return len(half) == 1 && pid > 0
		})
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("a stopped setup: %v, want %v", err, context.Canceled)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("a stopped setup still waits for %s", program)
		}
		derivetest.Eventually(t, program+" to end", func() bool { return !proc.Alive(pid) })
		f.whole()
		if _, err := os.Lstat(filepath.Join(f.cfg.DeriveDir, "node_modules")); (err == nil) != (program == "node") {
			t.Errorf("after a setup stopped in %s, node_modules: %v", program, err)
		}
	}
}

// Two setups at once install once: the second waits for the first.
func TestSetupsTakeTurns(t *testing.T) {
	f := newFixture(t)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() { _, errs[i] = Setup(t.Context(), f.cfg, tools, &bytes.Buffer{}) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	if calls, _ := f.called(); !slices.Equal(calls, []string{f.npmCall(), f.browserCall()}) {
		t.Errorf("two setups at once ran %q, want each install once", calls)
	}
}

// npm ci empties node_modules, so setup leaves one that is a link to
// another folder's packages.
func TestSetupLeavesLinkedPackages(t *testing.T) {
	f := newFixture(t)
	shared := t.TempDir()
	if err := os.WriteFile(filepath.Join(shared, "theirs"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(f.cfg.DeriveDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := links.Dir(shared, filepath.Join(f.cfg.DeriveDir, "node_modules")); err != nil {
		t.Fatal(err)
	}
	if err := f.setup(); err == nil || !strings.Contains(err.Error(), "is a link") {
		t.Errorf("setup with a link for node_modules: %v", err)
	}
	if calls, _ := f.called(); len(calls) > 0 {
		t.Errorf("setup with a link for node_modules ran %q", calls)
	}
	if _, err := os.Stat(filepath.Join(shared, "theirs")); err != nil {
		t.Errorf("the folder the link leads to: %v", err)
	}
}

// A browser that setup finds to work changes the stamp of the pictures
// drawn with it, and of no other, so that those that failed for want of one
// are made once the server starts again; tools setup has not seen keep the
// stamp they had.
func TestSetupGivesFailedPicturesAnotherTry(t *testing.T) {
	f := newFixture(t)
	t.Setenv(modeVar, "node "+failing)
	if err := f.setup(); err == nil {
		t.Fatal("setup whose browser fails succeeds")
	}
	before := derive.ToolsFor(f.cfg)
	if before.StampOf("browser") != before.StampOf("gltf") || before.StampOf("gltf") == "none" {
		t.Errorf("without a browser the stamps are %q", before.Stamps)
	}
	t.Setenv(modeVar, "")
	if err := f.setup(); err != nil {
		t.Fatal(err)
	}
	after := derive.ToolsFor(f.cfg)
	if after.StampOf("browser") == before.StampOf("browser") || after.StampOf("gltf") != before.StampOf("gltf") {
		t.Errorf("the stamps were %q without a browser and are %q with one", before.Stamps, after.Stamps)
	}
	if refused := after.Refused(); refused.StampOf("browser") != "none" {
		t.Errorf("the stamps of refused tools are %q", refused.Stamps)
	}
}

// names are the checks' names.
func names(checks []Check) (out []string) {
	for _, c := range checks {
		out = append(out, c.Name)
	}
	return out
}

// Doctor has a check for each part and program, in order: with a path and a
// version for one that works, and for one that does not what is off and what
// to do.
func TestDoctorNamesEachTool(t *testing.T) {
	f := newFixture(t)
	if err := f.setup(); err != nil {
		t.Fatal(err)
	}
	testenv.FakeProgram(t, f.bin, "git")
	t.Setenv("PATH", f.bin)
	f.cfg.FFprobe = testenv.FakeProgram(t, f.bin, "ffprobe")
	f.cfg.Here = f.cfg.Programs
	f.cfg.Remote = config.Remote{Mode: config.RemoteURL, Host: "spiffa.example.test", Listen: "127.0.0.1:7730"}
	checks := Doctor(t.Context(), f.cfg)
	if want := []string{"spiffa", "home", "server", "service", "remote", "git", "node", "thumbnail tools", "headless browser", "ffmpeg", "ffprobe"}; !slices.Equal(names(checks), want) {
		t.Fatalf("doctor checks %q, want %q", names(checks), want)
	}
	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	for i, want := range []Check{
		{State: OK, Detail: "1.2.3, " + f.cfg.Layout.Exe},
		{State: OK, Detail: f.cfg.Home},
		{State: OK, Detail: "not running; a command that needs it starts it"},
		{State: OK, Detail: "none; a command that needs the server starts it"},
		{State: OK, Detail: "url, https://spiffa.example.test; the server is not running"},
		{State: OK, Detail: "git version 2.51.0, " + filepath.Join(f.bin, "git"+exe)},
		{State: OK, Detail: "v22.11.0, " + f.cfg.Node},
		{State: OK, Detail: "sharp 0.35.5, " + f.cfg.DeriveDir},
		{State: OK, Detail: "Chromium 153.0.1.2, " + f.browser},
		{State: Missing, Detail: "not installed", Off: "video and sound previews", Fix: "install ffmpeg, put it on the PATH or set SPIFFA_FFMPEG, then run spiffa setup"},
		{State: Fail, Detail: f.cfg.FFprobe + " does not run: ffprobe" + exe + ": exit status 3: ffprobe: no such library", Off: "video and sound previews",
			Fix: "install ffmpeg, which it comes with, put it on the PATH or set SPIFFA_FFPROBE, then run spiffa setup"},
	} {
		want.Name = checks[i].Name
		if checks[i] != want {
			t.Errorf("doctor's check is\n%+v, want\n%+v", checks[i], want)
		}
	}
	f.cfg.FFmpeg = testenv.FakeProgram(t, f.bin, "ffmpeg")
	f.cfg.Here = f.cfg.Programs
	if c := ffmpeg(t.Context(), f.cfg); c.State != OK || c.Detail != "ffmpeg version 8.0.1-static, "+f.cfg.FFmpeg {
		t.Errorf("an ffmpeg that works is %+v", c)
	}
}

// What is not there, too old or does not start is told as such, and doctor
// installs nothing and makes no home.
func TestDoctorSaysWhatIsMissing(t *testing.T) {
	f := newFixture(t)
	state := func(name string) Check {
		t.Helper()
		checks := Doctor(t.Context(), f.cfg)
		i := slices.Index(names(checks), name)
		if c := checks[i]; c.State == OK || c.Off == "" || c.Fix == "" {
			t.Errorf("doctor's %s is %+v, want what is off and what to do", name, c)
		}
		return checks[i]
	}
	if c := state("thumbnail tools"); c.State != Missing || c.Fix != "run spiffa setup" {
		t.Errorf("without the tools: %+v", c)
	}
	if c := state("headless browser"); c.State != Missing || !strings.Contains(c.Detail, "not looked for") {
		t.Errorf("the browser without the tools: %+v", c)
	}
	if _, err := os.Lstat(f.cfg.Home); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("doctor made the home (%v)", err)
	}
	if calls, _ := f.called(); len(calls) > 0 {
		t.Errorf("doctor ran %q", calls)
	}
	if err := f.setup(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(os.Getenv(browserVar)); err != nil {
		t.Fatal(err)
	}
	if c := state("headless browser"); c.State != Missing || c.Fix != "run spiffa setup" {
		t.Errorf("without the browser: %+v", c)
	}
	f.cfg.Chromium = f.chromium(damaged)
	if c := state("headless browser"); c.State != Fail || c.Detail != "it crashed at once" || !strings.Contains(c.Fix, "SPIFFA_CHROMIUM") {
		t.Errorf("a browser that does not start: %+v", c)
	}
	f.cfg.Chromium = f.chromium(bare)
	if c := state("headless browser"); c.State != Fail || c.Detail != "it needs system libraries" || c.Fix != "run sudo install-deps" {
		t.Errorf("a browser without its libraries: %+v", c)
	}
	if err := f.setup(); err == nil || err.Error() != "it needs system libraries: run sudo install-deps" {
		t.Errorf("setup with a browser without its libraries: %v", err)
	}
	t.Setenv(nodeVar, "v20.8.1")
	if c := state("node"); c.State != Fail || !strings.Contains(c.Detail, "is Node.js 20.8.1") {
		t.Errorf("Node.js 20.8: %+v", c)
	}
	f.cfg.Node, f.cfg.Here.Node = "", ""
	if c := state("node"); c.State != Missing {
		t.Errorf("no node: %+v", c)
	}
	if c := state("headless browser"); c.State != Missing || !strings.Contains(c.Fix, "Node.js") {
		t.Errorf("the browser without a node: %+v", c)
	}
	t.Setenv("PATH", t.TempDir())
	if c := state("git"); c.State != Missing {
		t.Errorf("no git: %+v", c)
	}
	// a file where the home is to be
	if err := os.RemoveAll(f.cfg.Home); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.cfg.Home, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if c := state(HomeCheck); c.State != Fail || !strings.Contains(c.Detail, "is not a folder") {
		t.Errorf("a home that is a file: %+v", c)
	}
}

// doctor.mjs starts the headless shell the tests use, tells one that is not
// installed from one that does not start, and says how to install the
// libraries one lacks.
func TestDoctorStartsTheBrowser(t *testing.T) {
	shell := derivetest.HeadlessShell(t)
	f := newFixture(t)
	f.cfg.Node = testenv.Tool(t, "node")
	f.cfg.BuildPath = filepath.Dir(f.cfg.Node)
	f.cfg.DeriveDir = derivetest.Dir()
	f.cfg.Chromium = shell
	if c := browser(t.Context(), f.cfg); c.State != OK || !strings.HasPrefix(c.Detail, "Chromium 1") || !strings.HasSuffix(c.Detail, ", "+shell) {
		t.Errorf("the tests' headless shell %s: %+v", shell, c)
	}
	if c := thumbnailTools(t.Context(), f.cfg); c.State != OK || !strings.HasPrefix(c.Detail, "sharp 0.") {
		t.Errorf("the checkout's tools: %+v", c)
	}
	f.cfg.Chromium = filepath.Join(t.TempDir(), "gone")
	if c := browser(t.Context(), f.cfg); c.State != Fail || !strings.Contains(c.Detail, f.cfg.Chromium) {
		t.Errorf("a SPIFFA_CHROMIUM that is not there: %+v", c)
	}
	if runtime.GOOS != "windows" {
		f.cfg.Chromium = filepath.Join(t.TempDir(), "bare")
		says := "#!/bin/sh\necho \"$0: error while loading shared libraries: libnspr4.so: cannot open shared object file: No such file or directory\" >&2\nexit 127\n"
		if err := os.WriteFile(f.cfg.Chromium, []byte(says), 0o755); err != nil {
			t.Fatal(err)
		}
		if c := browser(t.Context(), f.cfg); c.State != Fail || !strings.HasSuffix(c.Detail, "are not installed, such as libnspr4.so") ||
			!strings.Contains(c.Fix, filepath.Join(f.cfg.DeriveDir, "node_modules", "playwright-core", "cli.js")+`" install-deps chromium`) {
			t.Errorf("a headless shell that lacks a library: %+v", c)
		}
	}
	f.cfg.Chromium = ""
	t.Setenv("PLAYWRIGHT_BROWSERS_PATH", t.TempDir())
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TEMP", tmp)
	if c := browser(t.Context(), f.cfg); c.State != Missing || c.Detail != "the headless Chromium is not installed: run spiffa setup, or set SPIFFA_CHROMIUM" {
		t.Errorf("no headless shell of playwright's: %+v", c)
	}
	if left, err := os.ReadDir(tmp); err != nil || len(left) > 0 {
		t.Errorf("a browser that did not start left %v (%v) in the temp folder", left, err)
	}
}

// Doctor finds a service that does not run the server: its unit's file or its
// program is gone, systemd does not know it, it fails, also while systemd
// waits to start it once more, it was stopped, or another Spiffa's has its
// name there; and what to do for each.
func TestDoctorAsksTheService(t *testing.T) {
	f := newFixture(t)
	testenv.FakeProgram(t, f.bin, "systemctl")
	t.Setenv("PATH", f.bin)
	unit := filepath.Join(t.TempDir(), "spiffa.service")
	program := filepath.Join(t.TempDir(), "spiffa")
	record, err := json.Marshal(map[string]any{"items": []map[string]string{{"kind": "systemd-unit", "path": unit, "content": "x", "program": program}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.MkdirAll(f.cfg.Home, 0o700), os.WriteFile(filepath.Join(f.cfg.Home, "install.json"), record, 0o600)); err != nil {
		t.Fatal(err)
	}
	if c := service(t.Context(), f.cfg); c.State != Fail || c.Detail != "systemd unit spiffa.service: its file "+unit+" is gone" || c.Fix != "run spiffa install again" || c.Off == "" {
		t.Errorf("a unit whose file is gone: %+v", c)
	}
	if err := os.WriteFile(unit, []byte("[Service]\nEnvironment=\"SPIFFA_HOME="+f.cfg.Home+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := service(t.Context(), f.cfg); c.State != Fail || c.Detail != "systemd unit spiffa.service: its program "+program+" is gone" || c.Fix != "run spiffa install again" {
		t.Errorf("a unit whose program is gone: %+v", c)
	}
	if err := os.WriteFile(program, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	const name, start, mend = "systemd unit spiffa.service", "run spiffa start", "mend what its log says, then run spiffa start"
	theirs := filepath.Join(t.TempDir(), "spiffa.service")
	if err := os.WriteFile(theirs, []byte("[Service]\nEnvironment=SPIFFA_HOME=/h/.spiffa\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for says, want := range map[string]Check{
		"FragmentPath=" + theirs + "\nLoadState=loaded\nActiveState=active\nSubState=running": {State: Fail, Fix: "start this one with spiffa start",
			Detail: name + ": the Spiffa of /h/.spiffa runs as the service spiffa.service here"},
		"LoadState=loaded\nActiveState=active\nSubState=running":          {State: OK, Detail: name + " (active)"},
		"LoadState=loaded\nActiveState=activating\nSubState=start":        {State: OK, Detail: name + " (activating)"},
		"LoadState=loaded\nActiveState=activating\nSubState=auto-restart": {State: Fail, Fix: mend, Detail: name + ": it failed, and systemd starts it again and again; journalctl --user -u spiffa says why"},
		"LoadState=loaded\nActiveState=failed\nSubState=failed":           {State: Fail, Fix: mend, Detail: name + ": it failed; journalctl --user -u spiffa says why"},
		"ActiveState=inactive\nLoadState=loaded\nSubState=dead":           {State: Fail, Fix: start, Detail: name + ": it is stopped"},
		"LoadState=not-found\nActiveState=inactive\nSubState=dead":        {State: Fail, Fix: "run spiffa install again", Detail: name + ": systemd does not run it (not-found)"},
	} {
		t.Setenv(systemdVar, says)
		if c := service(t.Context(), f.cfg); c.State != want.State || c.Detail != want.Detail || c.Fix != want.Fix {
			t.Errorf("a service of which systemd says %q: %+v, want %+v", says, c, want)
		}
	}
}

// What spiffa setup found to work in this window, the server uses too,
// whatever its PATH has: the Node.js, ffmpeg and ffprobe. A setting of the
// server's own still wins, and once a program is gone its PATH is asked. A
// Node.js too old for the tools gives way to the one noted.
func TestTheServerRunsTheProgramsSetupFound(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{"ffmpeg", "git"} {
		testenv.FakeProgram(t, f.bin, name)
	}
	// the server's PATH, with a node of its own
	others := filepath.Join(filepath.Dir(f.bin), "server bin")
	if err := os.Mkdir(others, 0o755); err != nil {
		t.Fatal(err)
	}
	itsNode := testenv.FakeProgram(t, others, "node")
	for _, name := range []string{"SPIFFA_NODE", "SPIFFA_FFMPEG", "SPIFFA_FFPROBE", "SPIFFA_BUILD_PATH", "SPIFFA_DERIVE", "SPIFFA_PORT"} {
		t.Setenv(name, "")
	}
	load := func(path string) config.Config {
		t.Helper()
		t.Setenv("PATH", path)
		cfg, err := config.Load("1.2.3")
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	if cfg := load(others); cfg.Node != itsNode || cfg.FFmpeg != "" {
		t.Fatalf("before setup the server finds %+v", cfg.Programs)
	}
	f.cfg = load(f.bin)
	here := f.cfg.Programs
	if here.Node == "" || here.Node == itsNode || here.FFmpeg == "" {
		t.Fatalf("this window finds %+v", here)
	}
	if installed, err := f.install(); err != nil || !installed {
		t.Fatalf("setup: installed %t, %v", installed, err)
	}
	served := load(others)
	if tools := derive.ToolsFor(served); tools.Node != here.Node || tools.FFmpeg != here.FFmpeg {
		t.Errorf("after setup the server runs %s and %s, want %+v", tools.Node, tools.FFmpeg, here)
	}
	if first := filepath.SplitList(served.BuildPath)[0]; first != f.bin {
		t.Errorf("the tools' PATH starts with %s, want the folder of the node, %s", first, f.bin)
	}
	if served.Here.Node != itsNode {
		t.Errorf("the server's own PATH has %s, want %s", served.Here.Node, itsNode)
	}
	t.Setenv("SPIFFA_NODE", itsNode)
	if cfg := load(others); cfg.Node != itsNode {
		t.Errorf("with SPIFFA_NODE the server runs %s", cfg.Node)
	}
	t.Setenv("SPIFFA_NODE", "")

	// nothing new is nothing for the server, from a window that has none too
	f.cfg = load(f.bin)
	if installed, err := f.install(); err != nil || installed {
		t.Errorf("a second setup: installed %t, %v", installed, err)
	}
	t.Setenv("SPIFFA_BUILD_PATH", f.bin)
	f.cfg = load(t.TempDir())
	if installed, err := f.install(); err != nil || installed || load(others).Node != here.Node {
		t.Errorf("a setup in a window without a node: installed %t, %v; the server runs %s", installed, err, load(others).Node)
	}
	t.Setenv("SPIFFA_BUILD_PATH", "")
	if err := os.Remove(here.Node); err != nil {
		t.Fatal(err)
	}
	if cfg := load(others); cfg.Node != itsNode || cfg.FFmpeg != here.FFmpeg {
		t.Errorf("once the node setup found is gone the server runs %+v", cfg.Programs)
	}
}

// Doctor tells how the programs of the server are, not of this window: of the
// one that runs, as its health tells, or else of the one the service starts,
// as its unit's variables have it; and says where this window's are others.
func TestDoctorJudgesTheServersPrograms(t *testing.T) {
	f := newFixture(t)
	if err := f.setup(); err != nil {
		t.Fatal(err)
	}
	f.cfg.FFmpeg = testenv.FakeProgram(t, f.bin, "ffmpeg")
	testenv.FakeProgram(t, f.bin, "git")
	f.cfg.Here = f.cfg.Programs
	t.Setenv("PATH", f.bin)
	others := filepath.Join(filepath.Dir(f.bin), "server bin")
	if err := os.Mkdir(others, 0o755); err != nil {
		t.Fatal(err)
	}
	itsNode := testenv.FakeProgram(t, others, "node")
	itsGit := testenv.FakeProgram(t, others, "git")
	is := func(checks []Check, name string) Check {
		return checks[slices.Index(names(checks), name)]
	}
	judge := func(how string, node string) {
		t.Helper()
		checks := Doctor(t.Context(), f.cfg)
		if c := is(checks, "node"); c.State != OK || c.Detail != "v22.11.0, "+node+"; this window finds "+f.cfg.Node {
			t.Errorf("%s: %+v", how, c)
		}
		if c := is(checks, "git"); c.State != OK || c.Detail != "git version 2.51.0, "+itsGit+"; this window finds "+filepath.Join(f.bin, filepath.Base(itsGit)) {
			t.Errorf("%s: %+v", how, c)
		}
		if c := is(checks, "ffmpeg"); c.State != Missing || c.Detail != "the server finds none; this window finds "+f.cfg.FFmpeg || c.Fix != "run spiffa setup, which notes it for the server" || c.Off == "" {
			t.Errorf("%s: %+v", how, c)
		}
		if c := is(checks, "thumbnail tools"); c.State != OK {
			t.Errorf("%s: %+v", how, c)
		}
	}

	// the service's, with a unit of this home and port, and nothing noted
	if err := os.Remove(filepath.Join(f.cfg.Layout.ToolsHome, "programs.json")); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(t.TempDir(), "spiffa.service")
	// as install writes them: in quotes for a space
	text := fmt.Sprintf("[Service]\nEnvironment=\"SPIFFA_HOME=%s\"\nEnvironment=SPIFFA_PORT=%d\nEnvironment=\"PATH=%s\"\n", f.cfg.Home, f.cfg.Port, others)
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	record, err := json.Marshal(map[string]any{"items": []map[string]string{{"kind": "systemd-unit", "path": unit, "content": text, "program": program}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.WriteFile(unit, []byte(text), 0o600), os.WriteFile(filepath.Join(f.cfg.Home, "install.json"), record, 0o600)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"SPIFFA_NODE", "SPIFFA_FFMPEG", "SPIFFA_FFPROBE", "SPIFFA_DERIVE"} {
		t.Setenv(name, filepath.Join(t.TempDir(), "this window's")) // the service has none of them
	}
	if runtime.GOOS != "windows" { // which has no units
		judge("the service's", itsNode)
	}

	// the one that runs, whatever the service would
	its := f.cfg.Home
	health := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(api.Health{OK: true, Version: "1.2.3", PID: 1, Home: its, Remote: api.RemoteStatus{Mode: "quick-tunnel"},
			Programs: &api.ServerPrograms{Git: itsGit, Node: itsNode, DeriveDir: f.cfg.DeriveDir, BuildPath: others}})
	}))
	defer health.Close()
	f.cfg.Port = health.Listener.Addr().(*net.TCPAddr).Port
	judge("the one that runs", itsNode)
	f.cfg.Remote = config.Remote{Mode: config.RemoteOff}
	if c := is(Doctor(t.Context(), f.cfg), "remote"); c.State != Fail || !strings.HasPrefix(c.Detail, "off by the settings, and quick-tunnel in the server that runs") {
		t.Errorf("with remote access off in the settings and on in the server: %+v", c)
	}

	// another home's server on the port tells nothing of this one's
	f.cfg.Home = filepath.Join(t.TempDir(), "another")
	checks := Doctor(t.Context(), f.cfg)
	if c := is(checks, "server"); c.State != Fail || !strings.Contains(c.Detail, "has the Spiffa server of ") {
		t.Errorf("beside another home's server: %+v", c)
	}
	if c := is(checks, "node"); c.State != OK || c.Detail != "v22.11.0, "+f.cfg.Node {
		t.Errorf("beside another home's server: %+v", c)
	}
}

// Doctor finds a database that Spiffa cannot open: without it nothing works.
func TestDoctorOpensTheDatabase(t *testing.T) {
	f := newFixture(t)
	s, err := store.Open(f.cfg.Home)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if c := home(t.Context(), f.cfg); c.State != OK {
		t.Errorf("a home with a database: %+v", c)
	}
	if err := os.WriteFile(filepath.Join(f.cfg.Home, "spiffa.db"), bytes.Repeat([]byte("no database "), 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := home(t.Context(), f.cfg); c.State != Fail || !strings.Contains(c.Detail, "spiffa.db") || !strings.Contains(c.Fix, "snapshots") {
		t.Errorf("a home whose database is damaged: %+v", c)
	}
}
