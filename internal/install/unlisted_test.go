package install

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/svc"
	"github.com/spiffa/spiffa/internal/testenv"
)

// restartSec is how long the stand-in of serviced waits before it starts again
// what ended, as a unit's RestartSec= has it.
const restartSec = 200 * time.Millisecond

// serviced has the service whose file is at path run as its manager runs it,
// systemd or launchd, with Restart=always and KeepAlive: what the file says at
// the start, and again each time that ends, until the manager is told to stop
// it, whatever became of the file. The fake systemctl and launchctl tell the
// stand-in so.
func (f *fixture) serviced(path string) {
	f.t.Helper()
	testenv.SkipOnWindows(f.t, "systemd's units and launchd's agents")
	kind, name := svc.Systemd, filepath.Base(path)
	told := filepath.Join(f.root, "started-"+name)
	if strings.HasSuffix(name, ".plist") {
		kind, told = svc.Launchd, filepath.Join(f.root, "loaded-"+strings.TrimSuffix(name, ".plist"))
	}
	f.t.Setenv("SPIFFA_FAKE_MANAGER", "1")
	args, err := kind.Arguments(path)
	if err != nil || len(args) == 0 {
		f.t.Fatalf("what %s runs: %q, %v", path, args, err)
	}
	running := filepath.Join(f.root, "running-"+name)
	f.write(told, path, 0o600)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	on := func() bool {
		_, err := os.Stat(told)
		return err == nil && ctx.Err() == nil
	}
	go func() {
		defer close(done)
		for ; on(); time.Sleep(restartSec) {
			cmd := exec.Command(args[0], args[1:]...)
			_ = os.WriteFile(running, nil, 0o600)
			if cmd.Start() != nil {
				return
			}
			ended := make(chan struct{})
			go func() { defer close(ended); _ = cmd.Wait() }()
			for going := true; going; {
				select {
				case <-ended:
					going = false
				case <-time.After(5 * time.Millisecond):
					if !on() {
						_ = cmd.Process.Signal(syscall.SIGTERM)
						<-ended
						going = false
					}
				}
			}
			_ = os.Remove(running)
		}
	}()
	f.t.Cleanup(func() { cancel(); <-done })
}

// serviceFiles are the server's and the quick tunnel's, as install writes
// them on f's system.
func (f *fixture) serviceFiles() (server, tunnel string) {
	if f.env.OS == "darwin" {
		return filepath.Join(f.env.LaunchAgents, launchdLabel+".plist"), filepath.Join(f.env.LaunchAgents, launchdTunnelLabel+".plist")
	}
	units := filepath.Join(f.env.ConfigHome, "systemd", "user")
	return filepath.Join(units, serverUnit), filepath.Join(units, tunnelUnit)
}

// endsForGood fails the test unless no tunnel of f's home runs, also after the
// time in which a manager would have started it again.
func (f *fixture) endsForGood(what string) {
	f.t.Helper()
	time.Sleep(3 * restartSec)
	if tunnelRuns(f.env.Server.Home) || metricsAnswer(f.t.Context(), f.env.Server) {
		f.t.Errorf("after %s the tunnel runs on", what)
	}
}

// goesOn fails the test unless the tunnel at f's metrics answers still.
func (f *fixture) goesOn(what string) {
	f.t.Helper()
	time.Sleep(3 * restartSec)
	if !f.answers() {
		f.t.Errorf("%s ended the tunnel", what)
	}
}

// A service of the quick tunnel that runs with this home's settings file is
// this one's, also where install.json does not list it, as where it was lost
// or is an older one, from a backup. Its manager starts cloudflared again
// whenever it ends, so Off, uninstall and install --remote off stop the service
// and take it away, and spiffa stop says that it runs the tunnel.
func TestAServiceThatInstallJSONDoesNotList(t *testing.T) {
	for _, system := range []string{"linux", "darwin"} {
		for _, record := range []string{"lost", "older"} {
			set := func(t *testing.T) *fixture {
				f := newFixture(t)
				if f.env.OS = system; system == "darwin" {
					f.env.WSL, f.env.Distro = false, ""
				}
				f.fakeTunnel()
				f.install(Options{NoWindows: true, Agents: "none"})
				server, tunnel := f.serviceFiles()
				f.serviced(tunnel)
				f.up()
				path := filepath.Join(f.env.Server.Home, "install.json")
				if record == "lost" {
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
				} else {
					// of when the server ran the tunnel itself
					rec := f.record()
					rec.Items = slices.DeleteFunc(rec.Items, func(it Item) bool { return it.Path == server || it.Path == tunnel })
					rec.Items = append(rec.Items, Item{Kind: kindProcess, Path: tunnelConfig(f.env.Server.Home), Content: f.cloudflared()})
					if err := (&installer{env: f.env, path: path, rec: rec}).save(); err != nil {
						t.Fatal(err)
					}
				}
				f.out.Reset()
				return f
			}
			for name, act := range map[string]func(f *fixture){
				"Off": func(f *fixture) {
					q, ctx := f.quick(), f.t.Context()
					f.do(func() error { return q.Off(ctx) }, func() error { return q.Stop(ctx) })
					if q.Left() {
						f.t.Error("after Off a tunnel is left")
					}
				},
				"uninstall": func(f *fixture) {
					f.uninstall()
				},
				"install --remote off": func(f *fixture) {
					f.install(Options{NoWindows: true, Agents: "none", Remote: config.RemoteOff})
					if strings.Contains(f.out.String(), "warning: ") {
						f.t.Errorf("it warns:\n%s", f.out)
					}
				},
			} {
				t.Run(system+", "+record+": "+name, func(t *testing.T) {
					f := set(t)
					act(f)
					f.endsForGood(name)
					_, tunnel := f.serviceFiles()
					f.wantGone(tunnel)
				})
			}
			t.Run(system+", "+record+": stop", func(t *testing.T) {
				f := set(t)
				says, err := StopTunnel(t.Context(), f.env.Server, func() error { return nil })
				if err != nil || !strings.HasPrefix(says, "the quick tunnel runs on as a service, ") {
					t.Errorf("StopTunnel = %q, %v; want that a service runs it", says, err)
				}
				f.goesOn("stop")
			})
		}
	}
}

// Where the manager has such a service from a file in another folder, as one
// that was installed with another XDG_CONFIG_HOME, it is found all the same.
func TestAServiceFromAnotherFolderThatIsNotListed(t *testing.T) {
	f := newFixture(t)
	f.fakeTunnel()
	f.install(Options{NoWindows: true, Agents: "none"})
	server, tunnel := f.serviceFiles()
	elsewhere := filepath.Join(f.root, "elsewhere")
	for _, path := range []string{server, tunnel} {
		f.write(filepath.Join(elsewhere, filepath.Base(path)), f.read(path), 0o644)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SPIFFA_FAKE_UNITS", elsewhere)
	f.serviced(filepath.Join(elsewhere, tunnelUnit))
	f.up()
	if err := os.Remove(filepath.Join(f.env.Server.Home, "install.json")); err != nil {
		t.Fatal(err)
	}
	q, ctx := f.quick(), t.Context()
	f.do(func() error { return q.Off(ctx) }, func() error { return q.Stop(ctx) })
	f.endsForGood("Off")
	f.wantGone(filepath.Join(elsewhere, tunnelUnit))
}

// A service of the name that does not run with this home's settings file is
// nobody's that Spiffa knows, such as the one that the user's own tunnel runs
// as: nothing is done to it, and turning remote access off otherwise is done.
func TestAServiceOfTheUsersOwnIsLeft(t *testing.T) {
	for _, what := range []string{"the user's own", "another home's"} {
		t.Run(what, func(t *testing.T) {
			f := newFixture(t)
			f.fakeTunnel()
			_, tunnel := f.serviceFiles()
			text := "[Service]\nExecStart=/usr/bin/cloudflared tunnel run spiffa\nRestart=always\n"
			if what != "the user's own" {
				text = strings.ReplaceAll(f.tunnelUnitText("/usr/bin/cloudflared"), f.env.Server.Home, filepath.Join(f.root, "other reviews"))
			}
			f.write(tunnel, text, 0o644)
			q, ctx := f.quick(), t.Context()
			f.do(func() error { return q.Off(ctx) }, func() error { return q.Stop(ctx) })
			f.env.Server.Remote = config.Remote{}
			f.install(Options{NoWindows: true, Agents: "none", Remote: config.RemoteOff})
			f.uninstall()
			f.wantFile(tunnel, text)
			if acts := strings.Join(f.acts(), "\n"); strings.Contains(acts, tunnelUnit) {
				t.Errorf("it ran\n%s", acts)
			}
		})
	}
}

// A home that begins anew, where the one before went with no uninstall, does
// not have remote access on for a service that was left: it ends that.
func TestAServiceThatWasLeftIsNotKept(t *testing.T) {
	f := newFixture(t)
	metrics := f.fakeTunnel()
	f.install(Options{NoWindows: true, Agents: "none"})
	_, tunnel := f.serviceFiles()
	f.serviced(tunnel)
	f.up()
	if err := os.RemoveAll(f.env.Server.Home); err != nil {
		t.Fatal(err)
	}
	f.spiffaEnv("SPIFFA_TUNNEL_METRICS=" + metrics + "\n")
	f.env.Server.Remote = config.Remote{}
	f.install(Options{NoWindows: true, Agents: "none"})
	f.env.Server.Remote.Metrics = metrics
	f.endsForGood("install")
	f.wantGone(tunnel)
	if got := f.kept(); got != "off" {
		t.Errorf("the settings say %q, want off", got)
	}
}

// older is the text of a tunnel's unit as a Spiffa before 0.3.0 wrote it, which
// names no settings file.
func (f *fixture) older(path string) string {
	f.t.Helper()
	with := f.read(path)
	without := strings.Replace(with, " --config "+tunnelConfig(f.env.Server.Home), "", 1)
	if with == without {
		f.t.Fatalf("the unit names no settings file:\n%s", with)
	}
	return without
}

// saysStill is what Off and Stop, and install --remote off, say where a tunnel
// answers still, which none of them ends, nor says is ended.
func (f *fixture) saysStill(want ...string) {
	f.t.Helper()
	q, ctx := f.quick(), f.t.Context()
	err := errors.Join(q.Off(ctx), q.Stop(ctx))
	if err == nil {
		f.t.Fatal("Off and Stop say that it is done")
	}
	f.goesOn("Off")
	f.out.Reset()
	f.install(Options{NoWindows: true, NoService: true, Agents: "none", Remote: config.RemoteOff})
	f.goesOn("install --remote off")
	for what, said := range map[string]string{"Off": err.Error(), "install --remote off": f.out.String()} {
		for _, text := range append(want, "a tunnel still answers at "+f.env.Server.Remote.Metrics) {
			if not, ok := strings.CutPrefix(text, "not: "); ok == strings.Contains(said, not) {
				f.t.Errorf("%s says\n%s\nwant %q", what, said, text)
			}
		}
	}
	if q.CutShort() != config.RemoteOff {
		f.t.Errorf("the note is %q; want off, so that it is tried again", q.CutShort())
	}
}

// A tunnel that answers where this home's would, and leads to it, may be this
// home's, though none is listed as its own: Off says that one still runs, and
// not that all is done. Where another Spiffa may run it, it says whose it may
// be, and not to end it.
func TestOffSaysThatATunnelStillAnswers(t *testing.T) {
	const end = "end its cloudflared yourself"
	t.Run("an older unit, and the server's names another home", func(t *testing.T) {
		f := newFixture(t)
		f.fakeTunnel()
		f.install(Options{NoWindows: true, Agents: "none"})
		server, tunnel := f.serviceFiles()
		other := filepath.Join(f.root, "other reviews")
		f.write(filepath.Join(other, "spiffa.db"), "reviews", 0o600)
		f.write(filepath.Join(other, config.SettingsFile), "SPIFFA_TUNNEL_METRICS="+f.env.Server.Remote.Metrics+"\n", 0o600)
		f.write(server, strings.ReplaceAll(f.read(server), f.env.Server.Home, other), 0o644)
		f.write(tunnel, f.older(tunnel), 0o644)
		f.serviced(tunnel)
		f.env.Server.Remote.Mode = config.RemoteQuickTunnel
		if !f.answers() {
			t.Fatal("no tunnel runs")
		}
		f.saysStill("it may be the one of the Spiffa of "+other, "not: "+end)
	})
	t.Run("an empty Spiffa where the home was", func(t *testing.T) {
		f := newFixture(t)
		f.fakeTunnel()
		f.install(Options{NoWindows: true, Agents: "none"})
		_, tunnel := f.serviceFiles()
		f.serviced(tunnel)
		f.up()
		was := f.env.Server.Home
		g := f.movedTo(filepath.Join(f.root, "moved"))
		g.env.Server.Remote = f.env.Server.Remote
		f.started()
		g.saysStill("it may be the one of the Spiffa of "+was, "spiffa install --take-service", "not: "+end)
	})
	t.Run("a copy, beside the first one's", func(t *testing.T) {
		f := newFixture(t)
		f.fakeTunnel()
		f.used()
		f.install(Options{NoService: true, Agents: "none"})
		stop := f.keep()
		first := f.up()
		g := f.copiedTo(filepath.Join(f.root, "copied"))
		g.env.Server.Remote = f.env.Server.Remote
		g.saysStill("it may be the one of the Spiffa of "+f.env.Server.Home, "not: "+end)
		if !first.running() {
			t.Error("the first one's tunnel was ended")
		}
		// once that one is gone, all is done
		stop()
		if _, err := stopTunnel(f.env.Server.Home); err != nil {
			t.Fatal(err)
		}
		q, ctx := g.quick(), t.Context()
		g.do(func() error { return q.Off(ctx) }, func() error { return q.Stop(ctx) })
		if q.CutShort() != "" {
			t.Errorf("the note is still %q", q.CutShort())
		}
	})
	t.Run("one that the user started", func(t *testing.T) {
		f := newFixture(t)
		metrics := f.fakeTunnel()
		own := exec.Command(f.cloudflared(), "tunnel", "--metrics", strings.TrimPrefix(metrics, "http://"), "--url", "http://"+config.DefaultRemoteListen)
		if err := own.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = own.Process.Kill(); _ = own.Wait() }()
		if !f.answers() {
			t.Fatal("no tunnel runs")
		}
		f.saysStill(end, "not: may be")
	})
}

// A turn on that started nothing has nothing that could still run: what
// answers where its tunnel would be was there before, and is told of as that.
func TestATurnOnThatStartedNothing(t *testing.T) {
	f := newFixture(t)
	metrics := f.fakeTunnel()
	f.spiffaEnv("SPIFFA_TUNNEL_METRICS=" + metrics + "\n")
	own := exec.Command(f.cloudflared(), "tunnel", "--metrics", strings.TrimPrefix(metrics, "http://"), "--url", "http://"+config.DefaultRemoteListen)
	if err := own.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = own.Process.Kill(); _ = own.Wait() }()
	if !f.answers() {
		t.Fatal("no tunnel runs")
	}
	q, ctx := f.quick(), t.Context()
	f.do(func() error { return q.Prepare(ctx, nil) })
	f.do(func() error { return q.Off(ctx) }, func() error { return q.Stop(ctx) })
	f.do(func() error { return q.Prepare(ctx, nil) })
	if err := q.Start(ctx); err == nil || !strings.Contains(err.Error(), "Another tunnel is on this machine already") {
		t.Errorf("Start beside another tunnel: %v", err)
	}
	f.do(func() error { return q.Off(ctx) }, func() error { return q.Stop(ctx) })
	// once it is on, what answers may be its own
	f.spiffaEnv("SPIFFA_REMOTE=quick-tunnel\nSPIFFA_TUNNEL_METRICS=" + metrics + "\n")
	if err := errors.Join(q.Off(ctx), q.Stop(ctx)); err == nil {
		t.Error("the Off after that does not look")
	}
}
