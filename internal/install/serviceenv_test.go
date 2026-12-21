package install

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/spiffa/spiffa/internal/svc"
	"github.com/spiffa/spiffa/internal/testenv"
)

// What a unit and a property list say of the server's variables is read back
// as install wrote it, whatever is in them.
func TestServiceEnvironmentIsReadBack(t *testing.T) {
	testenv.SkipOnWindows(t, "the paths of units and property lists")
	home := "/h/my 100% \"é\" & <co> $HOME\\x41\\"
	env := Env{OS: "linux", Home: "/h", SystemFolders: []string{"/usr/bin", "/h/it's a <bin> 5%"}}
	env.Server.Home, env.Server.Port, env.Server.Roots, env.Roots = home, 7531, []string{"/srv/a b", "/srv/c"}, true
	want := map[string]string{"SPIFFA_HOME": home, "SPIFFA_PORT": "7531", "SPIFFA_ROOTS": "/srv/a b:/srv/c",
		"PATH": "/h/.local/bin:/usr/bin:/h/it's a <bin> 5%"}
	j, err := (&installer{env: env}).serverJob(svc.Systemd)
	if err != nil {
		t.Fatal(err)
	}
	unit, err := unitText(j)
	if err != nil {
		t.Fatal(err)
	}
	list, err := plistText(launchdLabel, j, home+"/server.log")
	if err != nil {
		t.Fatal(err)
	}
	for text, kind := range map[string]svc.Kind{unit: svc.Systemd, list: svc.Launchd, environment("SPIFFA_HOME", "a\x01\x7f\tb"): ""} {
		file := filepath.Join(t.TempDir(), "service")
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := kind.Variables(file)
		if err != nil {
			t.Fatal(err)
		}
		want := want
		if kind == "" {
			want = map[string]string{"SPIFFA_HOME": "a\x01\x7f\tb"}
		}
		for name, value := range want {
			if got[name] != value {
				t.Errorf("%s is read as %q, want %q, from\n%s", name, got[name], value, text)
			}
		}
	}
}

// A program this window finds in a folder of its own session, such as a
// version manager's link for one shell, is noted for the service by the
// folder the link leads to, and any other as it is found.
func TestLasting(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	session, versions := filepath.Join(root, "session"), filepath.Join(root, "versions", "node-24")
	for _, dir := range []string{session, versions} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	shell, own := filepath.Join(session, "shell-1"), filepath.Join(root, "current")
	testenv.Symlink(t, versions, shell)
	testenv.Symlink(t, versions, own)
	for path, want := range map[string]string{
		filepath.Join(shell, "node"):    filepath.Join(versions, "node"),
		filepath.Join(own, "node"):      filepath.Join(own, "node"), // it follows the version the user sets
		filepath.Join(versions, "node"): filepath.Join(versions, "node"),
		filepath.Join(session, "node"):  filepath.Join(session, "node"), // nowhere better
		"":                              "",
	} {
		if got := lasting(path, []string{session}); got != want {
			t.Errorf("lasting(%q) = %q, want %q", path, got, want)
		}
	}
}

// The quick tunnel's command is read back from its unit and its property list
// as install wrote it, whatever is in the home's path, so that the settings
// file in it tells whose the service is.
func TestTunnelsCommandIsReadBack(t *testing.T) {
	testenv.SkipOnWindows(t, "the paths of units and property lists")
	home := "/h/my 100% \"é\" & <co> $HOME\\x41\\"
	args := []string{"tunnel", "--config", home + "/cloudflared.yml", "--no-autoupdate", "--url", "http://127.0.0.1:7532"}
	for _, clean := range []bool{false, true} {
		j := job{description: "a tunnel", program: "/h/bin/a cloudflared", args: args, clean: clean, restartSec: 5}
		unit, err := unitText(j)
		if err != nil {
			t.Fatal(err)
		}
		list, err := plistText(launchdTunnelLabel, j, home+"/tunnel.log")
		if err != nil {
			t.Fatal(err)
		}
		program, words := j.command()
		for text, kind := range map[string]svc.Kind{unit: svc.Systemd, list: svc.Launchd} {
			file := filepath.Join(t.TempDir(), "service")
			if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			if got, err := kind.Arguments(file); err != nil || !slices.Equal(got, append([]string{program}, words...)) {
				t.Errorf("%s: Arguments = %q, %v; want %q, from\n%s", kind, got, err, append([]string{program}, words...), text)
			}
		}
	}
}
