package install

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// failing installs, which fails as a verb of the system's does.
func (f *fixture) failing(opts Options) {
	f.t.Helper()
	f.confined()
	if err := Install(context.Background(), f.env, opts); err == nil {
		f.t.Fatalf("install with the system refusing a step succeeded:\n%s", f.out)
	}
	f.newCalls()
}

// failingOnce is failing for a system that is waited for, which gets two
// seconds.
func (f *fixture) failingOnce(opts Options) {
	f.t.Helper()
	f.confined()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := Install(ctx, f.env, opts); err == nil {
		f.t.Fatalf("install with the system refusing a step succeeded:\n%s", f.out)
	}
	f.newCalls()
}

// An update whose systemctl refuses a step once leaves the old server
// running on the old program. The next install, which finds every file as it
// is to be, restarts it all the same; the one after has nothing to do. So
// after a new program as after a new unit, and with each step that may fail.
// The tunnel, whose unit did not change, is never restarted.
func TestAFailedUpdateIsMendedByTheNextInstall(t *testing.T) {
	opts := Options{Agents: "none", NoWindows: true}
	updates := map[string]func(f *fixture){
		"a new program": func(f *fixture) { f.from(f.checkout("main")) },
		"a new unit":    func(f *fixture) { f.env.Server.Roots, f.env.Roots = []string{"/srv/art"}, true },
	}
	for what, update := range updates {
		for _, verb := range []string{"daemon-reload", "enable", "restart"} {
			t.Run(what+" and a failed "+verb, func(t *testing.T) {
				f := newFixture(t)
				f.install(opts)
				update(f)
				t.Setenv("SPIFFA_FAKE_SYSTEMCTL_FAILS", verb)
				f.failing(opts)
				f.failing(opts) // twice: the second finds the files written
				t.Setenv("SPIFFA_FAKE_SYSTEMCTL_FAILS", "")
				f.install(opts)
				f.wantCalls("the next install", append(unitCalls(), []string{"systemctl", "--user", "restart", "spiffa.service"})...)
				f.install(opts)
				f.wantCalls("the install after", unitCalls()...)
			})
		}
	}
}

// An update cut short between writing the unit and recording it is told by
// the record, not by the file.
func TestAnUpdateKilledBeforeItsRecordIsMended(t *testing.T) {
	f := newFixture(t)
	opts := Options{Agents: "none", NoWindows: true}
	f.install(opts)
	record := f.read(filepath.Join(f.env.Server.Home, "install.json"))
	f.env.Server.Roots, f.env.Roots = []string{"/srv/art"}, true
	t.Setenv("SPIFFA_FAKE_SYSTEMCTL_FAILS", "daemon-reload")
	f.failing(opts)
	f.write(filepath.Join(f.env.Server.Home, "install.json"), record, 0o600)
	t.Setenv("SPIFFA_FAKE_SYSTEMCTL_FAILS", "")
	f.install(opts)
	f.wantCalls("the next install", append(unitCalls(), []string{"systemctl", "--user", "restart", "spiffa.service"})...)
}

// On macOS an agent that could not be loaded anew is at the next install,
// also when launchd still runs the one whose file was moved away.
func TestAFailedUpdateIsMendedOnMacOS(t *testing.T) {
	opts := Options{Agents: "none"}
	domain := "gui/" + strconv.Itoa(os.Getuid())
	target := domain + "/" + launchdLabel
	for what, update := range map[string]func(f *fixture, file string){
		"a new program":          func(f *fixture, _ string) { f.from(f.checkout("main")) },
		"another home's roots":   func(f *fixture, _ string) { f.env.Server.Roots, f.env.Roots = []string{"/srv/art"}, true },
		"its file is moved away": func(f *fixture, file string) { _ = os.Rename(file, file+".moved") },
	} {
		t.Run(what, func(t *testing.T) {
			f := newFixture(t)
			f.env.OS, f.env.WSL = "darwin", false
			f.spiffaEnv("")
			file := filepath.Join(f.env.LaunchAgents, launchdLabel+".plist")
			f.install(opts)
			update(f, file)
			t.Setenv("SPIFFA_FAKE_LAUNCHCTL_FAILS", "bootout")
			f.failingOnce(opts)
			t.Setenv("SPIFFA_FAKE_LAUNCHCTL_FAILS", "")
			f.install(opts)
			calls := f.newCalls()
			for _, want := range [][]string{{"launchctl", "bootout", target}, {"launchctl", "bootstrap", domain, file}} {
				if !slices.ContainsFunc(calls, func(c []string) bool { return slices.Equal(c, want) }) {
					t.Errorf("the next install ran\n%s\nwant among them %q", callLines(calls), want)
				}
			}
			f.install(opts)
			f.wantCalls("the install after", []string{"launchctl", "print", domain}, []string{"launchctl", "print", target})
			if record := f.read(filepath.Join(f.env.Server.Home, "install.json")); strings.Contains(record, `"restart"`) {
				t.Errorf("install.json still records a restart to come:\n%s", record)
			}
		})
	}
}
