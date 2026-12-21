package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/setup"
	"github.com/spiffa/spiffa/internal/testenv"
)

// spiffa doctor succeeds while something is missing, and says what; with
// --strict it fails, and names it; with a home it cannot use it always
// fails. --json prints the checks whichever way it ends.
func TestDoctorExitStatus(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	// no node to start, and no ffmpeg: a setting that names no program
	e = e.with("SPIFFA_REMOTE=off", "SPIFFA_NODE="+filepath.Join(e.dir, "no-node"), "SPIFFA_FFMPEG="+filepath.Join(e.dir, "no-ffmpeg"))
	out := e.ok("doctor")
	for _, want := range []string{"ok       home              " + e.home + "\n", "\nok       remote            off\n", "\nfail     ffmpeg            ", "off: video and sound previews\n", "fix: install ffmpeg"} {
		if !strings.Contains(out, want) {
			t.Errorf("doctor says nothing of %q:\n%s", want, out)
		}
	}
	if said := e.fails("doctor", "--strict"); !strings.HasPrefix(said, "spiffa: not ok: node, ") || !strings.Contains(said, "ffmpeg") {
		t.Errorf("doctor --strict without node and ffmpeg: %q", said)
	}
	checks := func(args ...string) (byName map[string]setup.Check, code int) {
		t.Helper()
		said, _, code := e.run(args...)
		var list []setup.Check
		if err := json.Unmarshal([]byte(said), &list); err != nil {
			t.Fatalf("spiffa %q printed no JSON: %v\n%s", args, err, said)
		}
		byName = map[string]setup.Check{}
		for _, c := range list {
			byName[c.Name] = c
		}
		return byName, code
	}
	if got, code := checks("doctor", "--json"); code != 0 || got["home"].State != setup.OK || got["ffmpeg"].State != setup.Fail || got["ffmpeg"].Fix == "" {
		t.Errorf("doctor --json (exit %d): %+v", code, got)
	}
	if got, code := checks("doctor", "--json", "--strict"); code != 1 || got["home"].State != setup.OK {
		t.Errorf("doctor --json --strict (exit %d): %+v", code, got)
	}
	if h := e.health(); h != nil {
		t.Errorf("doctor started the server: %+v", h)
	}

	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		return // no mode keeps this user from writing in a folder of its own
	}
	if err := os.Mkdir(e.home, 0o500); err != nil { // doctor made none
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(e.home, 0o700) })
	if got, code := checks("doctor", "--json"); code != 1 || got["home"].State != setup.Fail || got["git"].State != setup.OK {
		t.Errorf("doctor --json of a home it cannot write in (exit %d): %+v", code, got)
	}
	if said := e.fails("doctor"); !strings.HasPrefix(said, "spiffa: Spiffa's home cannot be used: "+e.home) {
		t.Errorf("doctor of a home it cannot write in: %q", said)
	}
}

// spiffa setup without a node it can run says so, after it unpacked the
// tools this binary holds.
func TestSetupCommand(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	node := filepath.Join(e.dir, "no-node")
	e = e.with("SPIFFA_NODE=" + node)
	if said := e.fails("setup"); !strings.Contains(said, "no-node") {
		t.Errorf("setup without a node: %q", said)
	}
	unpacked, err := filepath.Glob(filepath.Join(e.home, "tools", "derive", "*.mjs"))
	if err != nil || !slices.ContainsFunc(unpacked, func(path string) bool { return filepath.Base(path) == "doctor.mjs" }) {
		t.Errorf("setup unpacked %q, %v; want doctor.mjs among them", unpacked, err)
	}
}

// withTools has e run node and npm scripts of the test's: npm does what the
// shell script npm says, and doctor.mjs finds that everything works.
func (e *env) withTools(npm string) *env {
	e.t.Helper()
	testenv.SkipOnWindows(e.t, "fakes node and npm with POSIX shell scripts")
	for name, script := range map[string]string{
		"node": `case "$1" in --version) echo v22.11.0;; *doctor.mjs) echo '{"version":"1.2.3","path":"/nowhere"}';; esac`,
		"npm":  npm,
	} {
		if err := os.WriteFile(filepath.Join(e.bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			e.t.Fatal(err)
		}
	}
	return e.with("SPIFFA_NODE="+filepath.Join(e.bin, "node"), "SPIFFA_BUILD_PATH="+e.bin+":/usr/bin:/bin")
}

// installs is an npm that installs the packages, for withTools.
const installs = "mkdir -p node_modules && echo {} > node_modules/.package-lock.json"

// spiffa setup starts a server that runs again once it installed something,
// as the server takes the tools when it starts, and says so before it does;
// with nothing to install it leaves the server as it is.
func TestSetupStartsTheServerAgain(t *testing.T) {
	t.Parallel()
	e := newEnv(t).withTools(installs)
	e.ok("start")
	before := e.health()
	if before == nil {
		t.Fatal("no server")
	}
	if out := e.ok("setup"); !strings.HasSuffix(out, "\nRestarting Spiffa ...\nSpiffa runs again.\n") {
		t.Errorf("setup beside a server with nothing to make says:\n%s", out)
	}
	after := e.health()
	if after == nil || after.PID == before.PID {
		t.Fatalf("after setup the server is %+v, was %+v; want another", after, before)
	}
	if out := e.ok("setup"); strings.Contains(out, "Restarting") {
		t.Errorf("a setup with nothing to install says:\n%s", out)
	}
	if now := e.health(); now == nil || now.PID != after.PID {
		t.Errorf("a setup with nothing to install leaves the server %+v, was %+v", now, after)
	}
}

// What could not be made as the Node.js that setup noted went, as with an
// update of it, is made once setup found another, and also when the same one
// is back: setup says so then, and only then.
func TestSetupHasWhatFailedForWantOfAToolMade(t *testing.T) {
	t.Parallel()
	e := newEnv(t).withTools(installs)
	script, err := os.ReadFile(filepath.Join(e.bin, "node"))
	if err != nil {
		t.Fatal(err)
	}
	// it makes what a picture gets too: node thumb.mjs SOURCE OUT
	text := strings.Replace(string(script), "esac", `*thumb.mjs|*grid.mjs) cp "$2" "$3"; echo '{"tool":"a test'"'"'s"}';; esac`, 1)
	folders := []string{t.TempDir(), t.TempDir()} // of one version, then of the next
	node := func(i int) string { return filepath.Join(folders[i], "node") }
	put := func(i int) {
		t.Helper()
		if err := os.WriteFile(node(i), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	window := func(i int) *env {
		return e.with("SPIFFA_NODE=", "SPIFFA_ROOTS="+e.dir, "PATH="+strings.Join([]string{folders[i], e.bin, os.Getenv("PATH")}, string(os.PathListSeparator)))
	}
	publish := func(w *env, name string) {
		t.Helper()
		pic := filepath.Join(e.dir, name+".png")
		if err := os.WriteFile(pic, testPNG(t, len(name)), 0o600); err != nil {
			t.Fatal(err)
		}
		w.ok("publish", name, "--kind", "image", "--file", "image="+pic)
	}
	making := func() (now api.Making) {
		t.Helper()
		e.call("GET", "/api/derivatives", nil, &now)
		return now
	}
	const says = "\nRestarting Spiffa ...\nSpiffa now makes the missing thumbnails.\n"

	put(0)
	w := window(0)
	w.ok("setup")
	w.ok("start")
	if err := os.Remove(node(0)); err != nil {
		t.Fatal(err)
	}
	publish(w, "a")
	failed := func() bool { now := making(); return now.Wanting > 0 && now.Queued == 0 }
	derivetest.Eventually(t, "the thumbnail to fail", failed)
	put(1)
	w = window(1)
	if out := w.ok("setup"); !strings.HasSuffix(out, says) {
		t.Errorf("setup once another Node.js is there says:\n%s", out)
	}
	derivetest.Eventually(t, "the thumbnail", func() bool { now := making(); return now.Wanting == 0 && now.Queued == 0 })
	if out := w.ok("setup"); strings.Contains(out, "Restarting") || strings.Contains(out, "missing") {
		t.Errorf("setup with all made says:\n%s", out)
	}

	if err := os.Remove(node(1)); err != nil {
		t.Fatal(err)
	}
	publish(w, "bb")
	derivetest.Eventually(t, "the next thumbnail to fail", failed)
	put(1)
	if out := w.ok("setup"); !strings.HasSuffix(out, says) {
		t.Errorf("setup once the same Node.js is back says:\n%s", out)
	}
	derivetest.Eventually(t, "the next thumbnail", func() bool { now := making(); return now.Wanting == 0 && now.Queued == 0 })
}

// testPNG is a small picture of its own for each n.
func testPNG(t *testing.T, n int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 8, 8+n))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// A server that setup stopped and that does not start again is told as what it
// is, with what to do, and setup fails, as install does; neither says that the
// server runs again.
func TestSetupSaysThatTheServerIsStopped(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"setup"}, {"install", "--no-windows", "--no-service", "--agents", "none", "--owner"}} {
		e := newEnv(t)
		blobs := filepath.Join(e.home, "blobs")
		// a server that runs goes on with its folder moved, and no other starts
		// where a file is in its place
		e = e.withTools(installs + " && mv '" + blobs + "' '" + blobs + ".old' && echo > '" + blobs + "'")
		home := t.TempDir()
		e = e.with("SPIFFA_REMOTE=", "HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"))
		e.ok("start")
		out, errOut, code := e.run(args...)
		if want := "spiffa: Spiffa is stopped: run spiffa start (the server did not start; see " + filepath.Join(e.home, "server.log") + ")\n"; code != 1 || errOut != want {
			t.Errorf("%s whose server does not start again: exit %d, %q; want %q", args[0], code, errOut, want)
		}
		if !strings.HasSuffix(out, "\nRestarting Spiffa ...\n") {
			t.Errorf("%s whose server does not start again says:\n%s", args[0], out)
		}
		if h := e.startingHealth(); h != nil {
			t.Errorf("%+v runs", h)
		}
	}
}

// The server that spiffa install's unit runs is restarted through systemd,
// also by a copy of Spiffa that the unit does not run: it stays the unit's. A
// copy with another home tells systemd nothing, whatever its home's
// install.json and unit say: the spiffa.service that systemd runs is not its.
func TestSetupRestartsTheUnit(t *testing.T) {
	t.Parallel()
	u := newEnv(t).withUnit()
	u.ok("start")
	before := u.pid()
	u.wantCalls("spiffa start", "--user start spiffa.service")

	// other homes on ports of their own, with systemctl and npm as u has them
	copied := newEnv(t) // its install.json is the unit's, as in a copied home
	copied.record(filepath.Join(t.TempDir(), "spiffa.service"))
	record, err := os.ReadFile(filepath.Join(u.home, "install.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(copied.home, "install.json"), record, 0o600); err != nil {
		t.Fatal(err)
	}
	another := newEnv(t) // it has a spiffa.service of its own, which systemd does not run
	another.record(filepath.Join(t.TempDir(), "spiffa.service"))
	for what, e := range map[string]*env{"a copied home": copied, "another home with a unit": another} {
		e.bin, e.pinned = u.bin, true
		w := e.withTools(installs)
		w.ok("start")
		first := w.health()
		if out := w.ok("setup"); !strings.HasSuffix(out, "\nSpiffa runs again.\n") {
			t.Errorf("setup of %s says:\n%s", what, out)
		}
		if h := w.health(); first == nil || h == nil || h.PID == first.PID || h.Home != w.home {
			t.Errorf("after setup of %s its server is %+v, was %+v", what, h, first)
		}
		w.ok("stop")
		u.wantCalls("start, setup and stop of " + what)
		if h := u.health(); h == nil || h.PID != before || u.pid() != before {
			t.Errorf("after setup of %s the unit's server is %+v, want pid %d still", what, h, before)
		}
	}

	// another copy of Spiffa for the unit's home: the unit runs another file
	if err := os.Remove(u.program); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(u.bin, "systemctl"), u.program); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(u.bin, "systemctl")
	text, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	// what the unit then starts is this binary still
	if !strings.Contains(string(text), "'"+u.program+"' serve ") {
		t.Fatal("the stand-in for systemctl no longer runs the unit's program as this test expects")
	}
	if err := os.WriteFile(script, []byte(strings.Replace(string(text), "'"+u.program+"' serve ", "'"+exe+"' serve ", 1)), 0o755); err != nil {
		t.Fatal(err)
	}
	if out := u.withTools(installs).ok("setup"); !strings.HasSuffix(out, "\nRestarting Spiffa ...\nSpiffa runs again.\n") {
		t.Errorf("setup beside the unit's server says:\n%s", out)
	}
	u.wantCalls("spiffa setup of another copy", "--user restart spiffa.service")
	if h := u.health(); h == nil || h.PID == before || h.PID != u.pid() || h.Log != "journalctl --user -u spiffa" {
		t.Errorf("after setup the server is %+v, want the unit's, pid %d, and not %d", h, u.pid(), before)
	}
}

// An install over an older one starts the service's server again once, with
// the unit and the programs that setup notes for it, when nothing was to be
// downloaded. Only a download has it start before, and then once more.
func TestInstallStartsTheServerAgainOnce(t *testing.T) {
	t.Parallel()
	for what, c := range map[string]struct {
		noted, downloads bool
		want             []string
	}{
		"new programs to note": {want: []string{"--user daemon-reload", "--user enable --now spiffa.service", "--user restart spiffa.service"}},
		"a download too":       {downloads: true, want: []string{"--user daemon-reload", "--user enable --now spiffa.service", "--user restart spiffa.service", "--user restart spiffa.service"}},
	} {
		t.Run(what, func(t *testing.T) {
			systemdOnly(t)
			u := newEnv(t).withUnit()
			w := *u
			w.env = u.withTools(installs).with("XDG_CONFIG_HOME=", "SPIFFA_REMOTE=off")
			w.ok("setup")
			w.ok("start")
			w.wantCalls("spiffa start", "--user start spiffa.service")
			if err := os.Remove(filepath.Join(u.home, "tools", "programs.json")); err != nil {
				t.Fatal(err)
			}
			if c.downloads {
				if err := os.RemoveAll(filepath.Join(u.home, "tools", "derive", "node_modules")); err != nil {
					t.Fatal(err)
				}
			}
			out := w.ok("install", "--no-windows", "--agents", "none", "--owner")
			w.wantCalls("spiffa install", c.want...)
			if strings.Contains(out, "Restarting Spiffa ...") != c.downloads {
				t.Errorf("install says\n%s", out)
			}
			// install does not wait for a server that the unit starts
			derivetest.Eventually(t, "the unit's server to be ready", func() bool { h := w.health(); return h != nil && h.PID == u.pid() })
		})
	}
}

// A program put in the place of the one that the server runs is what runs once
// it installs itself, though its version says the same: it is told by its file.
// So it is by a service and without one, once, and not when it is the same.
func TestInstallRunsTheProgramThatIsThere(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, service := range []bool{true, false} {
		t.Run(map[bool]string{true: "by a service", false: "without a service"}[service], func(t *testing.T) {
			e := newEnv(t)
			program := filepath.Join(t.TempDir(), filepath.Base(exe))
			put := func() {
				t.Helper()
				// as make release and an update do; Windows lets go of the name of
				// a program that runs, and not of the file
				if err := os.Rename(program, program+".before"); err != nil && !errors.Is(err, fs.ErrNotExist) {
					t.Fatal(err)
				}
				data, err := os.ReadFile(exe)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(program, data, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			put()
			var u *unit
			args := []string{"install", "--no-windows", "--agents", "none", "--owner"}
			if service {
				systemdOnly(t)
				u = e.withUnit()
				if err := errors.Join(os.Remove(u.program), os.Symlink(program, u.program)); err != nil {
					t.Fatal(err)
				}
				e = u.env
			} else {
				// install writes in the home folder
				e = e.with("HOME=" + t.TempDir())
				args = append(args, "--no-service")
			}
			e = e.withTools(installs).with("XDG_CONFIG_HOME=", "SPIFFA_REMOTE=off")
			run := func(args ...string) string {
				t.Helper()
				cmd := e.command(args...)
				cmd.Path = program
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("spiffa %s: %v\n%s", args[0], err, out)
				}
				return string(out)
			}
			ready := func(not int) (pid int) {
				t.Helper()
				derivetest.Eventually(t, "a server", func() bool {
					h := e.health()
					if h == nil || h.PID == not {
						return false
					}
					pid = h.PID
					return true
				})
				return pid
			}
			run("setup")
			run(args...)
			run("start")
			first := ready(0)
			if same, known := proc.Runs(first, program); !same || !known {
				t.Fatalf("the server runs its program: %t, known %t", same, known)
			}
			if out := run(args...); strings.Contains(out, "Restarting") {
				t.Errorf("an install of the same program says\n%s", out)
			}
			if now := ready(0); now != first {
				t.Errorf("an install of the same program started the server again: pid %d, was %d", now, first)
			}

			put()
			if same, known := proc.Runs(first, program); same || !known {
				t.Errorf("the server runs the program in the place of its own: %t, known %t", same, known)
			}
			if service {
				u.wantCalls("what came before", u.told()...)
			}
			out := run(args...)
			second := ready(first)
			if same, _ := proc.Runs(second, program); !same {
				t.Errorf("after install the server does not run the program that is there; install says\n%s", out)
			}
			if service {
				u.wantCalls("install of another program", "--user daemon-reload", "--user enable --now spiffa.service", "--user restart spiffa.service")
			}
			run("stop")
		})
	}
}

// Ctrl+C in spiffa setup says how to go on, and nothing of a context.
func TestInterruptedSetupSaysHowToGoOn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	started := filepath.Join(e.dir, "npm-started")
	cmd := e.withTools("echo > '" + started + "'; sleep 60").command("setup")
	var said bytes.Buffer
	cmd.Stderr = &said
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	derivetest.Eventually(t, "npm to run", func() bool { _, err := os.Stat(started); return err == nil })
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	want := "spiffa: stopped, with no thumbnails and previews of pictures, models and scenes, and captures until spiffa setup has run, which goes on from here\n"
	if err := cmd.Wait(); err == nil || said.String() != want {
		t.Errorf("setup interrupted in its downloads: %v, %q; want %q", err, &said, want)
	}
}

// Ctrl+C while install downloads what thumbnails need ends that alone: Spiffa
// is installed by then, and install says how to go on.
func TestInterruptedSetupLeavesSpiffaInstalled(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	started := filepath.Join(e.dir, "npm-started")
	e = e.withTools("echo > '" + started + "'; sleep 60")
	home := t.TempDir()
	e = e.with("SPIFFA_REMOTE=", "HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"))
	cmd := e.command("install", "--no-windows", "--no-service", "--agents", "none", "--owner")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	derivetest.Eventually(t, "npm to run", func() bool { _, err := os.Stat(started); return err == nil })
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("install interrupted in its downloads: %v, want it to succeed\n%s", err, &out)
	}
	if said := out.String(); !strings.Contains(said, "Spiffa is installed from ") || !strings.HasSuffix(said, "until spiffa setup has run, which goes on from here.\n") {
		t.Errorf("install interrupted in its downloads says:\n%s", said)
	}
	if _, err := os.Readlink(filepath.Join(home, ".local", "bin", "spiffa")); err != nil {
		t.Errorf("the link: %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.home, "install.json")); err != nil {
		t.Errorf("install.json: %v", err)
	}
}
