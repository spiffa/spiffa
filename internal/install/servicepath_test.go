package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/testenv"
)

// programs puts programs that print a version into the folder dir of the
// test's, and returns it.
func (f *fixture) programs(dir string, names ...string) string {
	f.t.Helper()
	dir = filepath.Join(f.root, filepath.FromSlash(dir))
	for _, name := range names {
		f.write(filepath.Join(dir, name), "#!/bin/sh\necho "+name+" 1\n", 0o755)
	}
	return dir
}

// pathOf is a PATH of folders.
func pathOf(folders ...string) string { return strings.Join(folders, string(os.PathListSeparator)) }

// The service has the folders of the programs the server runs, each as
// install's window finds it, in the user's own folders too, and nothing
// else of that window: not its other folders, nor one of a session, whose
// own git is passed over, and whose link to a version manager's node is the
// folder it leads to. Install from another shell that finds the same
// programs changes nothing; from one that finds another node, it does.
func TestServicePathHasTheProgramsFolders(t *testing.T) {
	testenv.SkipOnWindows(t, "Windows' task runs with the user's own PATH")
	f := newFixture(t)
	bin := f.env.Path
	brew := f.programs("homebrew/bin", "git", "ffmpeg", "ffprobe", "node") // an older node
	versions := f.programs("versions/node-24/bin", "node", "npm")
	session := f.programs("run/agent-1/bin", "git", "spiffa-helper")
	shell := func(name string) string {
		t.Helper()
		link := filepath.Join(f.root, "run", name)
		if err := os.Symlink(versions, link); err != nil {
			t.Fatal(err)
		}
		return link
	}
	opts := Options{Agents: "none", NoWindows: true}
	unit := f.home(".config", "systemd", "user", "spiffa.service")

	f.env.Path = pathOf(session, shell("shell-1"), f.programs("my tools 100%", "other"), brew, bin)
	f.install(opts)
	want := f.servicePath(versions, brew)
	if text := f.read(unit); !strings.Contains(text, "\nEnvironment=PATH="+want+"\n") {
		t.Fatalf("the server's unit has another PATH than %s:\n%s", want, text)
	}
	for name, dir := range map[string]string{"git": brew, "node": versions, "npm": versions, "ffmpeg": brew, "ffprobe": brew} {
		if got, err := proc.LookPathIn(name, want); err != nil || got != filepath.Join(dir, name) {
			t.Errorf("the service finds %s at %s, %v; want it in %s", name, got, err, dir)
		}
	}
	if tunnel := f.read(f.home(".config", "systemd", "user", "spiffa-tunnel.service")); strings.Contains(tunnel, "Environment=") {
		t.Errorf("the tunnel's unit has a PATH:\n%s", tunnel)
	}
	if out := f.out.String(); strings.Contains(out, "The service will not") {
		t.Errorf("install finds fault with the service's PATH:\n%s", out)
	}

	f.newCalls()
	f.env.Path = pathOf(shell("shell-2"), bin, brew)
	f.install(opts)
	f.wantCalls("an install from another shell", unitCalls()...)

	newer := f.programs("versions/node-26/bin", "node", "npm")
	f.env.Path = pathOf(newer, brew, bin)
	f.install(opts)
	if text := f.read(unit); !strings.Contains(text, "\nEnvironment=PATH="+f.servicePath(newer, brew)+"\n") {
		t.Errorf("the server's unit after an install with another node:\n%s", text)
	}
	f.wantCalls("an install with another node", append(unitCalls(), []string{"systemctl", "--user", "restart", "spiffa.service"})...)
}

// A folder with what systemd reads otherwise is quoted.
func TestServicePathIsQuoted(t *testing.T) {
	f := newFixture(t)
	tools := f.programs("my tools 100%", "git")
	f.env.Path = pathOf(tools, f.env.Path)
	f.install(Options{Agents: "none", NoWindows: true})
	want := "\nEnvironment=\"PATH=" + strings.ReplaceAll(f.servicePath(tools), "%", "%%") + "\"\n"
	if text := f.read(f.home(".config", "systemd", "user", "spiffa.service")); !strings.Contains(text, want) {
		t.Errorf("the server's unit has no %q:\n%s", want, text)
	}
}

// A version manager's shim runs the manager, which it finds on the PATH:
// one the service's lacks is told, with what to do, and once that is done
// install has nothing to say. So is a program that only the session has.
func TestInstallTellsOfProgramsTheServiceCannotRun(t *testing.T) {
	testenv.SkipOnWindows(t, "fakes a version manager with a POSIX shell script")
	f := newFixture(t)
	shims := filepath.Join(f.root, "shims")
	f.write(filepath.Join(shims, "node"), "#!/bin/sh\nexec manager node \"$@\"\n", 0o755)
	manager := f.programs("manager/bin", "manager")
	session := f.programs("run/agent-1/bin", "git")
	f.env.Path = pathOf(session, shims, manager, f.env.Path)
	opts := Options{Agents: "none", NoWindows: true}
	f.install(opts)
	local := f.home(".local", "bin")
	f.said("The service will not be able to run " + filepath.Join(shims, "node") + ": it runs another program, which is on your PATH and not on the service's")
	f.said("Link what it runs into " + local + ", and install again.")
	f.said("The service will not find git: it is only in " + session + " here, a temporary folder.")

	if err := os.Symlink(filepath.Join(manager, "manager"), filepath.Join(local, "manager")); err != nil {
		t.Fatal(err)
	}
	f.programs("usr/bin", "git")
	f.out.Reset()
	f.install(opts)
	if out := f.out.String(); strings.Contains(out, "The service will not") {
		t.Errorf("install once the service can run them says:\n%s", out)
	}
}

// A program that runs nowhere is not the service's PATH's fault.
func TestInstallLeavesABrokenProgramAlone(t *testing.T) {
	testenv.SkipOnWindows(t, "fakes a program with a POSIX shell script")
	f := newFixture(t)
	dir := filepath.Join(f.root, "broken")
	f.write(filepath.Join(dir, "ffmpeg"), "#!/bin/sh\nexit 1\n", 0o755)
	f.env.Path = pathOf(dir, f.env.Path)
	f.install(Options{Agents: "none", NoWindows: true})
	if out := f.out.String(); strings.Contains(out, "The service will not") {
		t.Errorf("install says:\n%s", out)
	}
}
