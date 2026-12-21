package install

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Where systemd has no session of the user's, as in a container the home
// was moved to, nothing runs the units: uninstall removes their files, and
// the links by which the next log in would start them, as systemctl disable
// does, and the rest too. While a server of systemd's answers, systemd is
// only out of reach from here: uninstall stops, with every item recorded, as
// the server would go on with nothing to stop it by.
func TestUninstallWithoutASessionOfSystemds(t *testing.T) {
	f := newFixture(t)
	f.install(Options{Agents: "none", NoWindows: true})
	units := f.home(".config", "systemd", "user")
	wants := filepath.Join(units, "default.target.wants")
	if err := os.MkdirAll(wants, 0o755); err != nil {
		t.Fatal(err)
	}
	// what systemctl enable makes, beside another program's
	for _, name := range []string{"spiffa.service", "spiffa-tunnel.service", "other.service"} {
		if err := os.Symlink(filepath.Join(units, name), filepath.Join(wants, name)); err != nil {
			t.Fatal(err)
		}
	}
	recorded := f.recorded()
	t.Setenv("SPIFFA_FAKE_NO_BUS", "1")

	log := "journalctl --user -u spiffa"
	f.env.ServerLog = func(context.Context) string { return log }
	f.confined()
	if err := Uninstall(t.Context(), f.env); err == nil || !strings.Contains(err.Error(), "Failed to connect to bus") || !strings.Contains(err.Error(), "systemd runs the server") {
		t.Errorf("uninstall while systemd's server answers: %v", err)
	}
	if got := f.recorded(); !slices.Equal(got, recorded) {
		t.Errorf("install.json records %q, want still %q", got, recorded)
	}
	if _, err := os.Lstat(filepath.Join(wants, "spiffa.service")); err != nil {
		t.Errorf("the link of a server that runs: %v", err)
	}

	// a server that a command started is not the units'
	log = filepath.Join(f.env.Server.Home, "server.log")
	f.uninstall()
	for _, name := range []string{"spiffa.service", "spiffa-tunnel.service"} {
		f.wantGone(filepath.Join(units, name))
		f.wantGone(filepath.Join(wants, name))
	}
	if _, err := os.Lstat(filepath.Join(wants, "other.service")); err != nil {
		t.Errorf("another program's link: %v", err)
	}
	f.wantGone(f.home(".local", "bin", "spiffa"))
	f.wantGone(filepath.Join(f.env.Server.Home, "install.json"))
	f.said("systemd has no session of yours")
}
