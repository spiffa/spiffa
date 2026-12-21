package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/cli"
	"github.com/spiffa/spiffa/internal/testenv"
)

// The module is published under its repository's path.
func TestModulePathIsTheRepository(t *testing.T) {
	if got, want := reflect.TypeOf(cli.Program{}).PkgPath(), "github.com/spiffa/spiffa/internal/cli"; got != want {
		t.Errorf("package path %q, want %q", got, want)
	}
}

// make release ends by restarting spiffa.service, when it runs, on the build
// just made: when ~/.local/bin/spiffa, the program spiffa install's unit runs,
// links to that build. Otherwise it runs no systemctl.
func TestReleaseRestartsTheUnitThatRunsIt(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has systemd units")
	}
	makePath, err := exec.LookPath("make")
	if err != nil {
		t.Skip("no make:", err)
	}
	root := t.TempDir()
	home, bin := filepath.Join(root, "home"), filepath.Join(root, "bin")
	calls := filepath.Join(root, "calls")
	build := filepath.Join(root, "checkout", "spiffa", "dist", "spiffa-linux-amd64")
	other := filepath.Join(root, "other", "spiffa-linux-amd64")
	for path, content := range map[string]string{
		build: "#!/bin/sh\n", other: "#!/bin/sh\n",
		filepath.Join(bin, "systemctl"): "#!/bin/sh\necho \"$*\" >> '" + calls + "'\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(home, ".local", "bin", "spiffa")
	restartUnit := func(target string) string {
		t.Helper()
		_ = os.Remove(link)
		_ = os.Remove(calls)
		if target != "" {
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command(makePath, "--no-print-directory", "restart-unit", "RELEASE="+build)
		var env []string
		for _, v := range os.Environ() {
			if name, _, _ := strings.Cut(v, "="); name != "MAKEFLAGS" && name != "MFLAGS" && name != "MAKELEVEL" {
				env = append(env, v)
			}
		}
		cmd.Env = append(env, "HOME="+home, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("make restart-unit: %v\n%s", err, out)
		}
		data, _ := os.ReadFile(calls)
		return string(data)
	}
	if got := restartUnit(build); got != "--user try-restart spiffa.service\n" {
		t.Errorf("with ~/.local/bin/spiffa linked to the build, systemctl ran %q", got)
	}
	// a link to a link to the build is the build too
	hop := filepath.Join(root, "hop")
	if err := os.Symlink(build, hop); err != nil {
		t.Fatal(err)
	}
	if got := restartUnit(hop); got != "--user try-restart spiffa.service\n" {
		t.Errorf("with ~/.local/bin/spiffa linked to the build through another link, systemctl ran %q", got)
	}
	for name, target := range map[string]string{"another build": other, "no link": "", "a link to nothing": filepath.Join(root, "gone")} {
		if got := restartUnit(target); got != "" {
			t.Errorf("with %s, systemctl ran %q", name, got)
		}
	}
}

// buildFolder is a folder with a copy of the Makefile, a dist/ and a go of
// its own.
type buildFolder struct {
	*testing.T
	dir, bin string
}

// newBuildFolder is one with files in dist/. Its go writes the system and
// processor it is to build for into its -o file, or fails.
func newBuildFolder(t *testing.T, files map[string]string) *buildFolder {
	t.Helper()
	testenv.SkipOnWindows(t, "fakes go with a POSIX shell script")
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("no make:", err)
	}
	makefile, err := os.ReadFile("Makefile")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	f := &buildFolder{T: t, dir: filepath.Join(root, "spiffa"), bin: filepath.Join(root, "bin")}
	f.write(filepath.Join(f.dir, "Makefile"), string(makefile))
	f.write(filepath.Join(f.bin, "go"), `#!/bin/sh
test "$1" = env && { echo `+runtime.GOOS+`; echo `+runtime.GOARCH+`; exit; }
test -n "$FAKE_GO_FAILS" && { echo "compile error" >&2; exit 1; }
while [ $# -gt 0 ]; do [ "$1" = -o ] && { printf 'new build for %s/%s' "$GOOS" "$GOARCH" > "$2"; exit 0; }; shift; done
exit 2
`)
	for name, content := range files {
		f.write(f.dist(name), content)
	}
	return f
}

func (f *buildFolder) write(path, content string) {
	f.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		f.Fatal(err)
	}
}

func (f *buildFolder) dist(name string) string { return filepath.Join(f.dir, "dist", name) }

// make runs the Makefile's target in the folder, with a go that fails when
// fails says so.
func (f *buildFolder) make(target string, fails bool) error {
	f.Helper()
	cmd := exec.Command("make", "--no-print-directory", "-C", f.dir, target)
	var env []string
	for _, v := range os.Environ() {
		if name, _, _ := strings.Cut(v, "="); name != "MAKEFLAGS" && name != "MFLAGS" && name != "MAKELEVEL" && name != "FAKE_GO_FAILS" {
			env = append(env, v)
		}
	}
	if fails {
		env = append(env, "FAKE_GO_FAILS=1")
	}
	cmd.Env = append(env, "PATH="+f.bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w\n%s", err, out)
	}
	return nil
}

// holds checks what dist/ has: each name's file with the content given.
func (f *buildFolder) holds(when string, want map[string]string) {
	f.Helper()
	entries, err := os.ReadDir(f.dist(""))
	if err != nil {
		f.Fatal(err)
	}
	got := map[string]string{}
	for _, e := range entries {
		data, err := os.ReadFile(f.dist(e.Name()))
		if err != nil {
			f.Fatal(err)
		}
		got[e.Name()] = string(data)
	}
	if !maps.Equal(got, want) {
		f.Errorf("dist/ %s holds %q, want %q", when, got, want)
	}
}

// make release builds this machine's binary, such as dist/spiffa-linux-amd64,
// into a temporary file beside it and renames that over the old file: a build
// that fails leaves the old file, and the links to it, as they were, and
// dist/ is never deleted. The test runs the Makefile's binary target in a
// folder of its own.
func TestReleaseReplacesTheBuildAtOnce(t *testing.T) {
	name := "spiffa-" + runtime.GOOS + "-" + runtime.GOARCH
	f := newBuildFolder(t, map[string]string{name: "old build", "notes": "kept"})
	build, link := f.dist(name), filepath.Join(f.dir, "spiffa-link")
	if err := os.Symlink(build, link); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(build)
	if err != nil {
		t.Fatal(err)
	}

	if err := f.make("binary", true); err == nil {
		t.Error("make binary succeeded with a go build that fails")
	}
	f.holds("after a failed build", map[string]string{name: "old build", "notes": "kept"})

	if err := f.make("binary", false); err != nil {
		t.Fatalf("make binary: %v", err)
	}
	after, err := os.Stat(build)
	if err != nil {
		t.Fatal(err)
	}
	built := "new build for " + runtime.GOOS + "/" + runtime.GOARCH
	if data, err := os.ReadFile(link); err != nil || string(data) != built {
		t.Errorf("after a build the link reads %q, %v; want the new build", data, err)
	}
	if os.SameFile(before, after) || after.Mode().Perm() != 0o755 {
		t.Errorf("the new build is the old file rewritten (%t) or has mode %v; want a new file of mode 0755", os.SameFile(before, after), after.Mode())
	}
	f.holds("after a build", map[string]string{name: built, "notes": "kept"})
}

// make dist builds the binaries that the installers for macOS and Windows
// carry, with the page that is built, and leaves every other file in dist/,
// which the installed unit runs one of.
func TestDistBuildsTheInstallersBinaries(t *testing.T) {
	before := map[string]string{"spiffa-linux-amd64": "the installed build", "spiffa-darwin-arm64": "old build", "notes": "kept"}
	f := newBuildFolder(t, before)
	if err := f.make("dist", false); err == nil || !strings.Contains(err.Error(), "run make page first") {
		t.Errorf("make dist without a page: %v", err)
	}
	page, source := filepath.Join(f.dir, "web", "dist", "index.html"), filepath.Join(f.dir, "page", "src", "main.jsx")
	f.write(page, "a page")
	f.write(source, "its source")
	built := time.Now()
	changed := func(at time.Time) {
		t.Helper()
		if err := errors.Join(os.Chtimes(page, built, built), os.Chtimes(source, at, at)); err != nil {
			t.Fatal(err)
		}
	}
	changed(built.Add(time.Minute))
	if err := f.make("dist", false); err == nil || !strings.Contains(err.Error(), "is older than page/src/main.jsx: run make page first") {
		t.Errorf("make dist with a page older than its sources: %v", err)
	}
	f.holds("after make dist refused an old page", before)
	changed(built.Add(-time.Minute))
	if err := f.make("dist", true); err == nil {
		t.Error("make dist succeeded with a go build that fails")
	}
	f.holds("after a failed make dist", before)
	if err := f.make("dist", false); err != nil {
		t.Fatalf("make dist: %v", err)
	}
	f.holds("after make dist", map[string]string{
		"spiffa-linux-amd64": "the installed build", "notes": "kept",
		"spiffa-darwin-amd64":      "new build for darwin/amd64",
		"spiffa-darwin-arm64":      "new build for darwin/arm64",
		"spiffa-windows-amd64.exe": "new build for windows/amd64",
	})
}
