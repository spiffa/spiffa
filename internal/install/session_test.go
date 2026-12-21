package install

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/cloudflared"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/svc"
	"github.com/spiffa/spiffa/internal/testenv"
	"github.com/spiffa/spiffa/internal/tunnel"
)

// beside is the fixture of another Spiffa of the same log-in session: its
// user's folder is home and its reviews are in spiffaHome. The session's
// systemd and launchd go on with the services of f.
func (f *fixture) beside(home, spiffaHome string) *fixture {
	f.t.Helper()
	f.t.Setenv("SPIFFA_FAKE_UNITS", filepath.Join(f.env.ConfigHome, "systemd", "user"))
	g := *f
	g.env.Home, g.env.ConfigHome, g.env.LaunchAgents = home, filepath.Join(home, ".config"), filepath.Join(home, "Library", "LaunchAgents")
	g.env.Server.Home = spiffaHome
	f.t.Setenv("HOME", home)
	f.t.Setenv("XDG_CONFIG_HOME", g.env.ConfigHome)
	f.t.Setenv("SPIFFA_HOME", spiffaHome)
	g.out.Reset()
	g.newCalls()
	f.t.Cleanup(func() { f.seen = g.seen })
	return &g
}

// acts are the calls among those since the last look that change what a
// service manager runs.
func (f *fixture) acts() (acts []string) {
	f.t.Helper()
	for _, call := range f.newCalls() {
		line := strings.Join(call, " ")
		if !strings.Contains(line, " show-environment") && !strings.Contains(line, " print ") && !strings.Contains(line, "/Query") {
			acts = append(acts, line)
		}
	}
	return acts
}

// A Spiffa whose log-in session runs the service of another home's Spiffa
// leaves that one alone, whatever its install.json lists: install goes on
// without a service and says whose runs there, uninstall stops, disables and
// reloads nothing, and the service's state is not told as its own.
func TestAnotherHomesUnitsAreLeftAlone(t *testing.T) {
	f := newFixture(t)
	opts := Options{NoWindows: true, Agents: "none"}
	f.install(opts)
	units := filepath.Join(f.env.ConfigHome, "systemd", "user")
	theirs := map[string]string{}
	for _, name := range []string{"spiffa.service", "spiffa-tunnel.service"} {
		theirs[filepath.Join(units, name)] = f.read(filepath.Join(units, name))
	}
	const says = "The Spiffa of %s runs as the service here; start this one with spiffa start."
	home, other := filepath.Join(f.root, "another user"), filepath.Join(f.root, "other reviews")
	for what, g := range map[string]*fixture{
		"another user's folder":          f.beside(home, filepath.Join(home, ".spiffa")),
		"the same user's, another store": f.beside(f.env.Home, other),
	} {
		g.out.Reset()
		g.newCalls()
		g.install(opts)
		if acts := g.acts(); len(acts) > 0 {
			t.Errorf("%s: the first install ran %q", what, acts)
		}
		want := strings.Replace(says, "%s", f.env.Server.Home, 1)
		if !strings.Contains(g.out.String(), want+"\n") || strings.Contains(g.out.String(), "run as systemd user units") {
			t.Errorf("%s: install says\n%s\nwant %q", what, g.out, want)
		}
		if data, _ := os.ReadFile(filepath.Join(g.env.Server.Home, "install.json")); strings.Contains(string(data), kindUnit) {
			t.Errorf("%s: install recorded a unit:\n%s", what, data)
		}

		// as an earlier Spiffa left it, which took any spiffa.service for its own
		in, unlock, err := openLocked(t.Context(), g.env)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"spiffa.service", "spiffa-tunnel.service"} {
			path := filepath.Join(g.env.ConfigHome, "systemd", "user", name)
			if _, err := os.Stat(path); err != nil {
				g.write(path, "[Service]\nEnvironment=SPIFFA_HOME="+g.env.Server.Home+"\n", 0o644)
			}
			if err := in.keep(Item{Kind: kindUnit, Path: path, Content: "[Service]\nEnvironment=SPIFFA_HOME=" + g.env.Server.Home + "\n", Restart: true}); err != nil {
				t.Fatal(err)
			}
		}
		unlock()
		g.newCalls()
		state, err := ServiceState(t.Context(), g.env.Server)
		if err == nil || !strings.Contains(err.Error(), "the Spiffa of "+f.env.Server.Home+" runs as the service spiffa.service here") {
			t.Errorf("%s: the state of its service is %q, %v", what, state, err)
		}
		g.install(opts)
		if acts := g.acts(); len(acts) > 0 {
			t.Errorf("%s: the second install ran %q", what, acts)
		}
		g.uninstall()
		if acts := g.acts(); len(acts) > 0 {
			t.Errorf("%s: uninstall ran %q", what, acts)
		}
		for path, text := range theirs {
			f.wantFile(path, text)
		}
		g.wantGone(filepath.Join(home, ".config", "systemd", "user", "spiffa.service"))
	}

	// and its own Spiffa goes on with it
	g := f.beside(f.env.Home, f.env.Server.Home)
	g.uninstall()
	if want := []string{"systemctl --user disable --now spiffa.service spiffa-tunnel.service", "systemctl --user daemon-reload"}; !slices.Equal(g.acts(), want) {
		t.Errorf("its own uninstall did not run %q", want)
	}
}

// movedTo is the fixture of f's Spiffa once its home was moved to home: what
// the session runs of it is what f left.
func (f *fixture) movedTo(home string) *fixture {
	f.t.Helper()
	if err := os.Rename(f.env.Server.Home, home); err != nil {
		f.t.Fatal(err)
	}
	return f.beside(f.env.Home, home)
}

// A home that was moved takes its service along, and its quick tunnel's: the
// files that its install.json lists still name the folder it was in, where no
// Spiffa is any more, and the service would start a new, empty one there. Its
// install has both run for this home; its uninstall stops them. With a Spiffa
// in the folder it was in, as after a copy, the two are apart.
func TestAMovedHomeTakesItsServiceAlong(t *testing.T) {
	domain := "gui/" + strconv.Itoa(os.Getuid())
	bootout, bootstrap := "launchctl bootout "+domain+"/", "launchctl bootstrap "+domain+" "
	quick := Options{NoWindows: true, Agents: "none", Remote: config.RemoteQuickTunnel}
	for _, c := range []struct {
		os    string
		files func(f *fixture) []string
		// the acts of install and uninstall, a file by its name
		installs, uninstalls []string
	}{
		{"linux", func(f *fixture) []string {
			units := filepath.Join(f.env.ConfigHome, "systemd", "user")
			return []string{filepath.Join(units, serverUnit), filepath.Join(units, tunnelUnit)}
		},
			[]string{"systemctl --user daemon-reload", "systemctl --user enable --now spiffa.service spiffa-tunnel.service", "systemctl --user restart spiffa.service spiffa-tunnel.service"},
			[]string{"systemctl --user disable --now spiffa-tunnel.service spiffa.service", "systemctl --user daemon-reload"}},
		{"darwin", func(f *fixture) []string {
			return []string{filepath.Join(f.env.LaunchAgents, launchdLabel+".plist"), filepath.Join(f.env.LaunchAgents, launchdTunnelLabel+".plist")}
		},
			[]string{bootout + launchdLabel, bootstrap + launchdLabel + ".plist", bootout + launchdTunnelLabel, bootstrap + launchdTunnelLabel + ".plist"},
			[]string{bootout + launchdTunnelLabel, bootout + launchdLabel}},
	} {
		installed := func(t *testing.T) (f *fixture, texts map[string]string) {
			f = newFixture(t)
			if f.env.OS = c.os; c.os != "linux" {
				f.env.WSL, f.env.Distro = false, ""
			}
			f.install(quick)
			f.write(filepath.Join(f.env.Server.Home, "spiffa.db"), "reviews", 0o600)
			texts = map[string]string{}
			for _, file := range c.files(f) {
				texts[file] = f.read(file)
			}
			return f, texts
		}
		ran := func(t *testing.T, f *fixture, want []string) {
			t.Helper()
			acts := f.acts()
			for i, act := range acts {
				acts[i] = strings.ReplaceAll(act, f.env.LaunchAgents+string(filepath.Separator), "")
			}
			slices.Sort(acts)
			want = slices.Sorted(slices.Values(want))
			if strings.Contains(strings.Join(acts, "\n"), "disable --now spiffa.service spiffa-tunnel.service") { // in either order
				want = strings.Split(strings.ReplaceAll(strings.Join(want, "\n"), "spiffa-tunnel.service spiffa.service", "spiffa.service spiffa-tunnel.service"), "\n")
			}
			if !slices.Equal(acts, want) {
				t.Errorf("it ran\n%s\nwant\n%s\nand said\n%s", strings.Join(acts, "\n"), strings.Join(want, "\n"), f.out)
			}
		}
		t.Run(c.os+" install", func(t *testing.T) {
			f, _ := installed(t)
			was := f.env.Server.Home
			g := f.movedTo(filepath.Join(f.root, "moved"))
			if state, err := ServiceState(t.Context(), g.env.Server); err == nil || !strings.Contains(err.Error(), was) || !strings.Contains(err.Error(), "spiffa install") {
				t.Errorf("the state of the service is %q, %v; want that it is of %s, and what to do", state, err, was)
			}
			if hint := TunnelHint(g.env.Server); !strings.Contains(hint, was) || !strings.Contains(hint, "spiffa install") {
				t.Errorf("the hint for the tunnel is %q; want that its service is of %s, and what to do", hint, was)
			}
			g.newCalls()
			g.install(Options{NoWindows: true, Agents: "none"})
			ran(t, g, c.installs)
			for _, file := range c.files(g) {
				if text := g.read(file); strings.Contains(text, was) || !strings.Contains(text, g.env.Server.Home) {
					t.Errorf("%s is not this home's:\n%s", file, text)
				}
			}
			g.said("ran the Spiffa of " + was + ", which is not there: it runs the one of " + g.env.Server.Home + " now.")
			if s, ok := ServerService(g.env.Server); !ok || s.Ours(t.Context()) != nil {
				t.Errorf("ServerService of the moved home = %+v, %v", s, ok)
			}
			// and all is as after any install
			g.newCalls()
			g.install(Options{NoWindows: true, Agents: "none"})
			if acts := strings.Join(g.acts(), "\n"); strings.Contains(acts, "restart") || strings.Contains(acts, "boot") {
				t.Errorf("the next install ran\n%s", acts)
			}
		})
		t.Run(c.os+" off", func(t *testing.T) {
			f, _ := installed(t)
			g := f.movedTo(filepath.Join(f.root, "moved"))
			g.install(Options{NoWindows: true, Agents: "none", Remote: config.RemoteOff})
			g.wantGone(c.files(g)[1])
			if acts := strings.Join(g.acts(), "\n"); !strings.Contains(acts, "disable --now spiffa-tunnel.service") && !strings.Contains(acts, bootout+launchdTunnelLabel) {
				t.Errorf("install --remote off did not stop the tunnel:\n%s", acts)
			}
		})
		t.Run(c.os+" uninstall", func(t *testing.T) {
			f, _ := installed(t)
			g := f.movedTo(filepath.Join(f.root, "moved"))
			g.uninstall()
			ran(t, g, c.uninstalls)
			for _, file := range c.files(g) {
				g.wantGone(file)
			}
		})
		t.Run(c.os+" copy", func(t *testing.T) {
			f, texts := installed(t)
			was := f.env.Server.Home
			g := f.movedTo(filepath.Join(f.root, "moved"))
			f.write(filepath.Join(was, "spiffa.db"), "reviews", 0o600)
			g.install(Options{NoWindows: true, Agents: "none"})
			ran(t, g, nil)
			g.said("The Spiffa of " + was + " runs as the service here")
			g.uninstall()
			ran(t, g, nil)
			for file, text := range texts {
				g.wantFile(file, text)
			}
		})
	}
}

// An install after the move that stopped once it had the server's file, as
// where the server did not start, leaves the tunnel's with the folder the home
// was in. That service is still this one's: the next install has it run for
// this home, and turning remote access off and uninstall end it.
func TestAMovedHomeTakesItsTunnelAlongLater(t *testing.T) {
	for name, act := range map[string]func(g *fixture){
		"install": func(g *fixture) { g.install(Options{NoWindows: true, Agents: "none"}) },
		"off": func(g *fixture) {
			g.do(func() error { return g.quick().Off(g.t.Context()) }, func() error { return g.quick().Stop(g.t.Context()) })
		},
		"uninstall": func(g *fixture) { g.uninstall() },
	} {
		t.Run(name, func(t *testing.T) {
			testenv.SkipOnWindows(t, "systemd's units")
			f := newFixture(t)
			f.install(Options{NoWindows: true, Agents: "none", Remote: config.RemoteQuickTunnel})
			tunnel := f.home(".config", "systemd", "user", tunnelUnit)
			before := f.read(tunnel)
			g := f.movedTo(filepath.Join(f.root, "moved"))
			g.install(Options{NoWindows: true, Agents: "none"})
			g.write(tunnel, before, 0o644)
			rec := g.record()
			for i, it := range rec.Items {
				if isTunnel(it) {
					rec.Items[i].Content = before
				}
			}
			if err := (&installer{env: g.env, path: filepath.Join(g.env.Server.Home, "install.json"), rec: rec}).save(); err != nil {
				t.Fatal(err)
			}
			g.newCalls()

			act(g)
			acts := strings.Join(g.acts(), "\n")
			if name == "install" {
				if text := g.read(tunnel); !strings.Contains(text, tunnelConfig(g.env.Server.Home)) || !strings.Contains(acts, "restart "+tunnelUnit) {
					t.Errorf("install ran\n%s\nand the tunnel's unit is\n%s", acts, text)
				}
				return
			}
			g.wantGone(tunnel)
			if !strings.Contains(acts, "disable --now") || !strings.Contains(acts, tunnelUnit) {
				t.Errorf("%s ran\n%s\nwant the tunnel's unit disabled", name, acts)
			}
		})
	}
}

// The unit of a quick tunnel that names no home, as an older Spiffa wrote it,
// is as good for a home that was moved: it stays as it is, and the tunnel
// keeps its address.
func TestAMovedHomeKeepsAnOlderTunnel(t *testing.T) {
	f := newFixture(t)
	read := f.over("spiffa-before-connect")
	f.write(filepath.Join(f.env.Server.Home, "spiffa.db"), "reviews", 0o600)
	g := f.movedTo(filepath.Join(f.root, "moved"))
	g.install(Options{NoWindows: true, Agents: "none"})
	if acts := g.acts(); !slices.Contains(acts, "systemctl --user restart spiffa.service") {
		t.Errorf("install ran %q, want the server restarted, alone", acts)
	}
	g.wantFile(g.home(".config", "systemd", "user", tunnelUnit), read(tunnelUnit))
}

// Until a home that was moved is installed again, the service is none that
// runs its server: turning remote access on and off there leaves the server's
// file as it is, for install, and puts no tunnel beside it. The server runs
// the tunnel itself, and the tunnel of before, which was this Spiffa's, ends.
// Where a Spiffa is in the folder the home was in, nothing of the service is
// touched at all.
func TestRemoteAccessOfAMovedHome(t *testing.T) {
	for _, copied := range []bool{false, true} {
		t.Run(map[bool]string{false: "moved", true: "copied"}[copied], func(t *testing.T) {
			f := newFixture(t)
			f.shimmed(shims["that becomes it"])
			f.install(Options{NoWindows: true, Agents: "none", Remote: config.RemoteQuickTunnel})
			server, tunnel := f.home(".config", "systemd", "user", serverUnit), f.home(".config", "systemd", "user", tunnelUnit)
			texts := map[string]string{server: f.read(server), tunnel: f.read(tunnel)}
			was := f.env.Server.Home
			g := f.movedTo(filepath.Join(f.root, "moved"))
			if copied {
				f.write(filepath.Join(was, "spiffa.db"), "reviews", 0o600)
			}
			g.newCalls()
			q, ctx := g.quick(), t.Context()
			g.do(func() error { return q.Prepare(ctx, nil) }, func() error { return q.Start(ctx) })
			g.up()
			g.do(func() error { return q.Keep(ctx) })
			in, err := open(ctx, g.env)
			if err != nil {
				t.Fatal(err)
			}
			items := slices.DeleteFunc(slices.Clone(in.rec.Items), func(it Item) bool { return !isTunnel(it) })
			if len(items) != 1 || items[0].Kind != kindProcess {
				t.Errorf("install.json has the tunnel as %+v, want one that the server runs", items)
			}
			g.wantFile(server, texts[server])
			acts := strings.Join(g.tunnelActs(), "\n")
			if copied {
				g.wantFile(tunnel, texts[tunnel])
				if acts != "" {
					t.Errorf("it ran\n%s", acts)
				}
				return
			}
			g.wantGone(tunnel)
			if want := "systemctl --user disable --now spiffa-tunnel.service\nsystemctl --user daemon-reload"; acts != want {
				t.Errorf("it ran\n%s\nwant\n%s", acts, want)
			}

			// install then has the service run both
			g.install(Options{NoWindows: true, Agents: "none"})
			if tunnelRuns(g.env.Server.Home) {
				t.Error("the server's own tunnel runs on beside the service's")
			}
			for _, file := range []string{server, tunnel} {
				if text := g.read(file); strings.Contains(text, was) || !strings.Contains(text, g.env.Server.Home) {
					t.Errorf("%s is not this home's:\n%s", file, text)
				}
			}
		})
	}
}

// Where no service runs the tunnel, the server of a home that was moved and
// installed again starts the cloudflared that is there now: not the copy in
// the folder it was in.
func TestAMovedHomesOwnTunnel(t *testing.T) {
	f := newFixture(t)
	if err := os.Remove(f.cloudflared()); err != nil {
		t.Fatal(err)
	}
	own := cloudflared.Path(f.env.Server.Home)
	f.write(own, "#!/bin/sh\n", 0o755)
	opts := Options{NoService: true, NoWindows: true, Agents: "none", Remote: config.RemoteQuickTunnel}
	f.install(opts)
	if it, _ := (&installer{rec: f.record()}).tunnelItem(); it.Kind != kindProcess || it.Content != own {
		t.Fatalf("install.json has the tunnel as %+v, want the server to run %s", it, own)
	}
	g := f.movedTo(filepath.Join(f.root, "moved"))
	opts.Remote = ""
	g.install(opts)
	items := slices.DeleteFunc(g.record().Items, func(it Item) bool { return !isTunnel(it) })
	if want := cloudflared.Path(g.env.Server.Home); len(items) != 1 || items[0].Content != want || items[0].Path != tunnelConfig(g.env.Server.Home) {
		t.Errorf("install.json has the tunnel as %+v, want the server to run %s", items, want)
	}
}

// A unit that names no home is the one of the user's default home, as the
// server it runs has it: that Spiffa's, where it is the unit in its own
// folder, and no other's.
func TestAUnitThatNamesNoHome(t *testing.T) {
	f := newFixture(t)
	opts := Options{NoWindows: true, Agents: "none"}
	f.install(opts)
	unit := filepath.Join(f.env.ConfigHome, "systemd", "user", "spiffa.service")
	text := strings.Replace(f.read(unit), "Environment=SPIFFA_HOME="+f.env.Server.Home+"\n", "", 1)
	f.write(unit, text, 0o644)
	if s, ok := ServerService(f.env.Server); !ok || s.Ours(t.Context()) != nil {
		t.Errorf("ServerService of the default home = %+v %v, %v", s, ok, s.Ours(t.Context()))
	}
	g := f.beside(f.env.Home, filepath.Join(f.root, "other reviews"))
	g.install(opts)
	if acts := g.acts(); len(acts) > 0 || !strings.Contains(g.out.String(), "The Spiffa of "+f.env.Server.Home+" runs as the service here; ") {
		t.Errorf("install of another home ran %q and says\n%s", acts, g.out)
	}
	f = f.beside(f.env.Home, f.env.Server.Home)
	f.recordAs(kindUnit, text)
	f.uninstall()
	if acts := f.acts(); len(acts) != 2 {
		t.Errorf("uninstall of the default home ran %q, want disable and daemon-reload", acts)
	}
}

// So is it with launchd, whose agent has one label in a log-in session.
func TestAnotherHomesAgentIsLeftAlone(t *testing.T) {
	f := newFixture(t)
	f.env.OS, f.env.WSL, f.env.Distro = "darwin", false, ""
	opts := Options{Agents: "none"}
	f.install(opts)
	plist := filepath.Join(f.env.LaunchAgents, launchdLabel+".plist")
	text := f.read(plist)
	home := filepath.Join(f.root, "another user")
	for what, g := range map[string]*fixture{
		"another user's folder":          f.beside(home, filepath.Join(home, ".spiffa")),
		"the same user's, another store": f.beside(f.env.Home, filepath.Join(f.root, "other reviews")),
	} {
		g.out.Reset()
		g.newCalls()
		g.install(opts)
		if acts := g.acts(); len(acts) > 0 || !strings.Contains(g.out.String(), "The Spiffa of "+f.env.Server.Home+" runs as the service here; start this one with spiffa start.\n") {
			t.Errorf("%s: install ran %q and says\n%s", what, acts, g.out)
		}
		in, unlock, err := openLocked(t.Context(), g.env)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(g.env.LaunchAgents, launchdLabel+".plist")
		if _, err := os.Stat(path); err != nil {
			g.write(path, "<plist/>", 0o644)
		}
		err = in.keep(Item{Kind: kindLaunchd, Path: path, Content: "<plist/>"})
		unlock()
		if err != nil {
			t.Fatal(err)
		}
		g.uninstall()
		if acts := g.acts(); len(acts) > 0 {
			t.Errorf("%s: uninstall ran %q", what, acts)
		}
		f.wantFile(plist, text)
	}
	g := f.beside(f.env.Home, f.env.Server.Home)
	g.uninstall()
	bootout := "launchctl bootout gui/" + strconv.Itoa(os.Getuid()) + "/"
	if want := []string{bootout + launchdTunnelLabel, bootout + launchdLabel}; !slices.Equal(g.acts(), want) {
		t.Errorf("its own uninstall did not run %q", want)
	}
}

// A Windows task of a name of Spiffa's that runs something else than this
// install's is another's: it stays, and is not told as this one's.
func TestAnothersTaskIsLeftAlone(t *testing.T) {
	f := newFixture(t)
	opts := Options{Agents: "none"}
	f.install(opts)
	f.newCalls()
	// the Spiffa of another distribution took the name
	theirs := map[string]fakeTask{taskName: {Command: "conhost.exe --headless wsl.exe -d Debian --exec /bin/true"}}
	f.setTasks(theirs)
	f.uninstall()
	if slices.ContainsFunc(f.acts(), func(act string) bool { return strings.Contains(act, "/Delete") }) || len(f.tasks()) != 1 {
		t.Errorf("uninstall deleted the task that another Spiffa made: %v", f.tasks())
	}
	f.said(`Kept the Windows task "Spiffa WSL": it runs something else than spiffa made it for`)

	f.install(opts)
	if got := f.tasks(); len(got) != 1 || got[taskName].Command != theirs[taskName].Command {
		t.Errorf("install replaced the task of another Spiffa: %v", got)
	}
	f.said(`The Windows task "Spiffa WSL" is another Spiffa's here`)
	f.uninstall()
	if len(f.tasks()) != 1 {
		t.Error("the next uninstall deleted it")
	}
}

// Every act on a service asks the rule itself: none reaches another's.
func TestNoVerbReachesAnothersService(t *testing.T) {
	f := newFixture(t)
	f.install(Options{NoWindows: true, Agents: "none"})
	g := f.beside(filepath.Join(f.root, "another user"), filepath.Join(f.root, "another user", ".spiffa"))
	unit := svc.Service{Kind: svc.Systemd, Name: "spiffa.service", File: filepath.Join(g.env.ConfigHome, "systemd", "user", "spiffa.service"), Home: g.env.Server.Home}
	for what, act := range map[string]func() error{
		"start": func() error { return unit.Start(t.Context()) }, "stop": func() error { return unit.Stop(t.Context()) },
		"restart": func() error { return unit.Restart(t.Context()) }, "state": func() error { _, err := unit.State(t.Context()); return err },
	} {
		if err := act(); err == nil || err.Error() != "the Spiffa of "+f.env.Server.Home+" runs as the service spiffa.service here" {
			t.Errorf("%s: %v", what, err)
		}
	}
	if acts := g.acts(); len(acts) > 0 {
		t.Errorf("they ran %q", acts)
	}
}

// tunnelActs are acts without cloudflared's own starts.
func (f *fixture) tunnelActs() []string {
	f.t.Helper()
	return slices.DeleteFunc(f.acts(), func(act string) bool { return strings.HasPrefix(act, "cloudflared ") })
}

// Where the log-in session runs another home's Spiffa as the service, this
// one's remote access is turned on and off without a service, whatever its
// install.json lists: the server runs the tunnel itself, and nothing is done
// to the other's. Where the two would have one address it is refused, and
// says why.
func TestRemoteAccessBesideAnotherHomesService(t *testing.T) {
	for system, c := range map[string]struct {
		kind  string
		set   func(f *fixture)
		files func(f *fixture) []string
	}{
		"systemd": {kindUnit, func(*fixture) {}, func(f *fixture) []string {
			units := filepath.Join(f.env.ConfigHome, "systemd", "user")
			return []string{filepath.Join(units, serverUnit), filepath.Join(units, tunnelUnit)}
		}},
		"launchd": {kindLaunchd, func(f *fixture) { f.env.OS, f.env.WSL, f.env.Distro = "darwin", false, "" }, func(f *fixture) []string {
			return []string{filepath.Join(f.env.LaunchAgents, launchdLabel+".plist"), filepath.Join(f.env.LaunchAgents, launchdTunnelLabel+".plist")}
		}},
	} {
		for _, what := range []string{"another user's folder", "the same user's, another store"} {
			for _, listed := range []bool{false, true} {
				name := system + ", " + what
				if listed {
					name += ", with services in its install.json"
				}
				t.Run(name, func(t *testing.T) {
					f := newFixture(t)
					c.set(f)
					metrics := f.shimmed(shims["that becomes it"])
					opts := Options{NoWindows: true, Agents: "none", Remote: config.RemoteQuickTunnel}
					f.install(opts)
					theirs := map[string]string{}
					for _, path := range c.files(f) {
						theirs[path] = f.read(path)
					}
					home, store := filepath.Join(f.root, "another user"), filepath.Join(f.root, "another user", ".spiffa")
					if what != "another user's folder" {
						home, store = f.env.Home, filepath.Join(f.root, "other reviews")
					}
					g := f.beside(home, store)
					own := freeMetrics(t)
					settings := "SPIFFA_REMOTE_LISTEN=127.0.0.1:7599\nSPIFFA_CLOUDFLARED=" + filepath.Join(f.root, "shims", "cloudflared") + "\n"
					g.env.Server.Remote = config.Remote{Mode: config.RemoteOff, Metrics: own}
					g.spiffaEnv(settings + "SPIFFA_TUNNEL_METRICS=" + own + "\n")
					if listed {
						// as an earlier Spiffa left it, which took any service of the name for its own
						in, unlock, err := openLocked(t.Context(), g.env)
						if err != nil {
							t.Fatal(err)
						}
						for _, path := range c.files(g) {
							content := "of an earlier install"
							if text, ok := theirs[path]; ok && strings.Contains(path, "tunnel") {
								content = text // the tunnel's names no home in an older Spiffa's, and so was the same for both
							}
							if err := in.keep(Item{Kind: c.kind, Path: path, Content: content}); err != nil {
								t.Fatal(err)
							}
						}
						unlock()
					}
					g.newCalls()
					q, ctx := g.quick(), t.Context()
					for range 2 {
						g.do(func() error { return q.Prepare(ctx, nil) }, func() error { return q.Start(ctx) })
						g.up()
						g.do(func() error { return q.Keep(ctx) })
						if it, ok := (&installer{rec: g.record()}).tunnelItem(); !ok || it.Kind != kindProcess {
							t.Errorf("install.json has the tunnel as %+v, want one the server runs", it)
						}
						if q.Ended(ctx) {
							t.Error("the tunnel counts as ended")
						}
						if got := TunnelHint(g.env.Server); !strings.HasPrefix(got, "Spiffa's server starts it again by itself; ") {
							t.Errorf("the hint is %q", got)
						}
						g.do(func() error { return q.Off(ctx) }, func() error { return q.Stop(ctx) })
						if tunnelRuns(g.env.Server.Home) || metricsAnswer(ctx, g.env.Server) {
							t.Error("after Off the tunnel runs on")
						}
					}
					if acts := g.tunnelActs(); len(acts) > 0 {
						t.Errorf("turning it on and off ran %q", acts)
					}

					// the other's tunnel has the address this one's is to have
					theirTunnel := exec.Command(filepath.Join(f.root, "shims", "cloudflared"), "tunnel", "--metrics", strings.TrimPrefix(metrics, "http://"))
					if err := theirTunnel.Start(); err != nil {
						t.Fatal(err)
					}
					defer func() { _ = theirTunnel.Process.Kill(); _ = theirTunnel.Wait() }()
					g.env.Server.Remote.Metrics = metrics
					g.spiffaEnv(settings + "SPIFFA_TUNNEL_METRICS=" + metrics + "\n")
					if !g.answers() {
						t.Fatal("the other's tunnel does not run")
					}
					err := q.Start(ctx)
					if f, ok := errors.AsType[*tunnel.Failure](err); !ok || !strings.HasPrefix(f.Why, "Another tunnel is on this machine already") {
						t.Errorf("Start where the other's tunnel is: %v", err)
					}
					// nor is that one taken for a tunnel of this home's that does not end
					g.do(func() error { return q.Off(ctx) }, func() error { return q.Stop(ctx) })
					if !g.answers() {
						t.Error("Off ended the other's tunnel")
					}
					if acts := g.tunnelActs(); len(acts) > 0 {
						t.Errorf("beside the other's tunnel it ran %q", acts)
					}
					for path, text := range theirs {
						f.wantFile(path, text)
					}
				})
			}
		}
	}
}

// This home's quick tunnel ends with Off, spiffa stop and uninstall whatever
// the files around its service say: where the server's unit names another home,
// or systemd runs the tunnel's from another file than install.json lists, the
// service is this one's by the settings file in its command; and where another
// home's has the name, a tunnel of this one that runs beside it is ended all
// the same, and the other's left. So is it with a Spiffa in that other home,
// whose install.json's items are (setTheirsApart), and without.
func TestThisHomesTunnelEndsWhateverTheServicesSay(t *testing.T) {
	for _, lives := range []bool{false, true} {
		t.Run(map[bool]string{false: "no Spiffa in the other home", true: "a Spiffa in the other home"}[lives], func(t *testing.T) {
			thisHomesTunnelEnds(t, lives)
		})
	}
}

func thisHomesTunnelEnds(t *testing.T, lives bool) {
	anothers := func(f *fixture, path string) {
		other := filepath.Join(f.root, "other reviews")
		if lives {
			f.write(filepath.Join(other, "spiffa.db"), "reviews", 0o600)
		}
		f.write(path, strings.ReplaceAll(f.read(path), f.env.Server.Home, other), 0o644)
	}
	const disable = "systemctl --user disable --now spiffa-tunnel.service"
	for name, c := range map[string]struct {
		change func(f *fixture, units string)
		ours   bool // the service is this home's
	}{
		"the server's unit names another home": {func(f *fixture, units string) { anothers(f, filepath.Join(units, serverUnit)) }, true},
		"systemd has the unit from another folder": {func(f *fixture, units string) {
			moved := filepath.Join(f.root, "moved")
			for _, name := range []string{serverUnit, tunnelUnit} {
				f.write(filepath.Join(moved, name), f.read(filepath.Join(units, name)), 0o644)
			}
			f.t.Setenv("SPIFFA_FAKE_UNITS", moved)
		}, true},
		"and the one install.json lists is gone": {func(f *fixture, units string) {
			moved := filepath.Join(f.root, "moved")
			for _, name := range []string{serverUnit, tunnelUnit} {
				f.write(filepath.Join(moved, name), f.read(filepath.Join(units, name)), 0o644)
				if err := os.Remove(filepath.Join(units, name)); err != nil {
					f.t.Fatal(err)
				}
			}
			f.t.Setenv("SPIFFA_FAKE_UNITS", moved)
		}, true},
		"both units are another home's": {func(f *fixture, units string) {
			anothers(f, filepath.Join(units, serverUnit))
			anothers(f, filepath.Join(units, tunnelUnit))
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			testenv.SkipOnWindows(t, "systemd's units")
			set := func() *fixture {
				f := newFixture(t)
				f.fakeTunnel()
				f.install(Options{NoWindows: true, Agents: "none"})
				c.change(f, filepath.Join(f.env.ConfigHome, "systemd", "user"))
				// what systemd runs, or a server of this home's did
				if err := startTunnel(f.env.Server, f.cloudflared()); err != nil {
					t.Fatal(err)
				}
				f.up()
				f.acts()
				return f
			}
			disabled := func(f *fixture, what string) {
				t.Helper()
				if acts := f.acts(); slices.ContainsFunc(acts, func(act string) bool {
					return strings.HasPrefix(act, disable) || strings.HasSuffix(act, " "+tunnelUnit) && strings.Contains(act, " disable --now ")
				}) != c.ours {
					t.Errorf("%s ran %q; want the unit disabled: %t", what, acts, c.ours)
				}
				if tunnelRuns(f.env.Server.Home) {
					t.Errorf("after %s this home's tunnel runs on", what)
				}
			}

			f := set()
			q, ctx := f.quick(), t.Context()
			f.do(func() error { return q.Off(ctx) }, func() error { return q.Stop(ctx) })
			disabled(f, "Off")
			if in, err := open(ctx, f.env); err != nil {
				t.Fatal(err)
			} else if it, ok := in.tunnelItem(); ok {
				t.Errorf("after Off install.json has the tunnel %+v", it)
			}

			f = set()
			says, err := StopTunnel(t.Context(), f.env.Server, func() error { return nil })
			if c.ours {
				// a service runs it, which spiffa stop leaves and says
				if err != nil || !strings.Contains(says, "runs on as a service") || !tunnelRuns(f.env.Server.Home) {
					t.Errorf("StopTunnel = %q, %v; the tunnel runs %t", says, err, tunnelRuns(f.env.Server.Home))
				}
				if _, err := stopTunnel(f.env.Server.Home); err != nil {
					t.Fatal(err)
				}
			} else if err != nil || !strings.HasPrefix(says, "stopped the quick tunnel: ") || tunnelRuns(f.env.Server.Home) {
				t.Errorf("StopTunnel = %q, %v; the tunnel runs %t", says, err, tunnelRuns(f.env.Server.Home))
			}

			f = set()
			f.uninstall()
			disabled(f, "uninstall")
		})
	}
}
