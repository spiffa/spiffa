package install

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/testenv"
)

// On macOS the quick tunnel is a second LaunchAgent, started again however
// it ends; another mode unloads it and removes it. One whose command is the
// same runs on, whatever of the server's changes.
func TestLaunchdTunnelAgent(t *testing.T) {
	f := newFixture(t)
	f.env.OS, f.env.WSL, f.env.Distro = "darwin", false, ""
	f.spiffaEnv("")
	opts := Options{Agents: "none", Remote: config.RemoteQuickTunnel}
	f.install(opts)
	domain := "gui/" + strconv.Itoa(os.Getuid())
	target := domain + "/com.timokorkalainen.spiffa.tunnel"
	file := f.home("Library", "LaunchAgents", "com.timokorkalainen.spiffa.tunnel.plist")
	if calls, want := f.newCalls(), []string{"launchctl", "bootstrap", domain, file}; !slices.ContainsFunc(calls, func(c []string) bool { return slices.Equal(c, want) }) {
		t.Errorf("install ran\n%s\nwant among them %q", callLines(calls), want)
	}
	log := filepath.Join(f.env.Server.Home, "tunnel.log")
	want := map[string]any{
		"Label": "com.timokorkalainen.spiffa.tunnel",
		"ProgramArguments": []any{"/bin/sh", "-c", cleanly, f.cloudflared(), "tunnel", "--config", tunnelConfig(f.env.Server.Home), "--no-autoupdate", "--metrics", "127.0.0.1:20242",
			"--url", "http://127.0.0.1:7532"},
		"RunAtLoad": true, "KeepAlive": true, "ThrottleInterval": 10, "StandardOutPath": log, "StandardErrorPath": log,
	}
	if got := readPlist(t, f.read(file)); !reflect.DeepEqual(got, want) {
		t.Errorf("the tunnel's property list holds\n%v\nwant\n%v", got, want)
	}
	f.lastLines("Remote access: a Cloudflare quick tunnel (com.timokorkalainen.spiffa.tunnel). Its address changes whenever it restarts; spiffa status shows it.")
	if got, want := TunnelHint(f.env.Server), "start it with launchctl kickstart "+target; got != want {
		t.Errorf("TunnelHint = %q, want %q", got, want)
	}

	opts.Remote = ""
	f.from(f.checkout("main"))
	f.install(opts)
	for _, call := range f.newCalls() {
		if strings.Contains(strings.Join(call, " "), "boot") && strings.Contains(strings.Join(call, " "), "tunnel") {
			t.Errorf("an install of another program ran %q", call)
		}
	}

	opts.Remote = config.RemoteOff
	f.install(opts)
	if calls, want := f.newCalls(), []string{"launchctl", "bootout", target}; !slices.ContainsFunc(calls, func(c []string) bool { return slices.Equal(c, want) }) {
		t.Errorf("--remote off ran\n%s\nwant among them %q", callLines(calls), want)
	}
	f.wantGone(file)
	if _, ok := (&installer{rec: f.record()}).tunnelItem(); ok {
		t.Errorf("install.json still records %q", f.recorded())
	}
}

// freeMetrics is an address for cloudflared's metrics that nothing has: the
// default one may be a tunnel's of this machine.
func freeMetrics(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
	return "http://" + ln.Addr().String()
}

// fakeTunnel puts the fake cloudflared in ~/.local/bin and gives the tunnel
// metrics of its own, whose address it returns.
func (f *fixture) fakeTunnel() string {
	f.t.Helper()
	metrics := freeMetrics(f.t)
	f.spiffaEnv("SPIFFA_REMOTE=quick-tunnel\nSPIFFA_TUNNEL_METRICS=" + metrics + "\n")
	if err := os.Remove(f.cloudflared()); err != nil {
		f.t.Fatal(err)
	}
	testenv.FakeProgram(f.t, filepath.Dir(f.cloudflared()), "cloudflared")
	f.write(f.cloudflared()+".calls", f.calls, 0o600)
	f.env.Server.Remote = config.Remote{Mode: config.RemoteQuickTunnel, Metrics: metrics}
	f.t.Cleanup(func() { _, _ = stopTunnel(f.env.Server.Home) })
	return metrics
}

// keep runs KeepTunnel until the function it returns is called.
func (f *fixture) keep() (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); KeepTunnel(ctx, f.env, func() config.Remote { return f.env.Server.Remote }) }()
	stop = func() { cancel(); <-done }
	f.t.Cleanup(stop)
	return stop
}

// tunnelProcess is a cloudflared of the fixture's home.
type tunnelProcess struct {
	home string
	PID  int
}

func (p tunnelProcess) running() bool { return proc.HasArgs(p.PID, tunnelMark(p.home)...) }

// up waits for the tunnel the server runs, and is its process.
func (f *fixture) up() tunnelProcess {
	f.t.Helper()
	home := f.env.Server.Home
	for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		if pids, err := proc.WithArgs(tunnelMark(home)...); err == nil && len(pids) == 1 && metricsAnswer(context.Background(), f.env.Server) {
			return tunnelProcess{home, pids[0]}
		}
	}
	f.t.Fatalf("no tunnel runs; its log: %s", f.read(TunnelLog(f.env.Server.Home)))
	return tunnelProcess{}
}

// Where no service runs the tunnel the server does, once install set it up:
// it starts one, leaves it as it stops, takes over the one that runs, and
// starts another when it ended. Remote access off ends it, and uninstall.
func TestTheServerKeepsTheTunnel(t *testing.T) {
	f := newFixture(t)
	f.fakeTunnel()
	opts := Options{Agents: "none", NoService: true}

	stop := f.keep()
	time.Sleep(200 * time.Millisecond)
	stop()
	if tunnelRuns(f.env.Server.Home) {
		t.Fatal("SPIFFA_REMOTE alone started cloudflared")
	}

	f.install(opts)
	stop = f.keep()
	first := f.up()
	stop()
	if !first.running() {
		t.Error("the tunnel ended with the server")
	}
	stop = f.keep()
	time.Sleep(200 * time.Millisecond)
	if p := f.up(); p != first {
		t.Errorf("the next server runs %+v, want still %+v", p, first)
	}
	stop()

	process, err := os.FindProcess(first.PID)
	if err == nil {
		err = process.Kill()
	}
	if err != nil {
		t.Fatal(err)
	}
	for first.running() {
		time.Sleep(10 * time.Millisecond)
	}
	f.keep()
	second := f.up()
	if second == first {
		t.Error("the tunnel that ended is taken for running")
	}
	if got, want := TunnelHint(f.env.Server), "Spiffa's server starts it again by itself; "+filepath.Join(f.env.Server.Home, "tunnel.log")+" says why it ended"; got != want {
		t.Errorf("TunnelHint = %q, want %q", got, want)
	}

	opts.Remote = config.RemoteOff
	f.install(opts)
	f.said("Stopped the quick tunnel.")
	if second.running() {
		t.Error("the tunnel runs on with remote access off")
	}
	f.wantGone(tunnelConfig(f.env.Server.Home))

	opts.Remote = config.RemoteQuickTunnel
	f.install(opts)
	f.keep()
	third := f.up()
	f.uninstall()
	if third.running() {
		t.Error("the tunnel runs on after uninstall")
	}
	f.wantGone(tunnelConfig(f.env.Server.Home))
}

// A cloudflared that runs already, as by hand, is left alone, and one that
// cannot start is tried again after a while, not at once.
func TestTheServerStartsNoSecondTunnel(t *testing.T) {
	f := newFixture(t)
	metrics := f.fakeTunnel()
	f.install(Options{Agents: "none", NoService: true})
	byHand := exec.Command(f.cloudflared(), "tunnel", "--metrics", strings.TrimPrefix(metrics, "http://"))
	if err := byHand.Start(); err != nil {
		t.Fatal(err)
	}
	for !metricsAnswer(t.Context(), f.env.Server) {
		time.Sleep(10 * time.Millisecond)
	}
	f.newCalls()
	stop := f.keep()
	time.Sleep(300 * time.Millisecond)
	stop()
	f.wantCalls("the server beside a tunnel by hand")
	_ = byHand.Process.Kill()
	_ = byHand.Wait()

	f.write(f.cloudflared()+".fails", "", 0o600)
	stop = f.keep()
	time.Sleep(time.Second)
	stop()
	if calls := f.newCalls(); len(calls) != 1 {
		t.Errorf("a cloudflared that fails was started %d times in a second:\n%s", len(calls), callLines(calls))
	}
	if log := f.read(TunnelLog(f.env.Server.Home)); !strings.Contains(log, "no network") {
		t.Errorf("tunnel.log holds %q", log)
	}
}

// Without an install the hint is cloudflared's command, and with a unit the
// unit's.
func TestTunnelHint(t *testing.T) {
	f := newFixture(t)
	f.env.Server.Remote = config.Remote{Mode: config.RemoteQuickTunnel, Listen: "127.0.0.1:7600", Metrics: "http://127.0.0.1:20300"}
	if got, want := TunnelHint(f.env.Server), "start cloudflared: cloudflared tunnel --no-autoupdate --metrics 127.0.0.1:20300 --url http://127.0.0.1:7600"; got != want {
		t.Errorf("TunnelHint = %q, want %q", got, want)
	}
	f.install(Options{Agents: "none", NoWindows: true})
	if got, want := TunnelHint(f.env.Server), "start it with systemctl --user start spiffa-tunnel"; got != want {
		t.Errorf("TunnelHint = %q, want %q", got, want)
	}
}

// The doctor's check of the quick tunnel: its program, and that it runs.
func TestCheckTunnel(t *testing.T) {
	f := newFixture(t)
	f.fakeTunnel()
	f.install(Options{Agents: "none", NoService: true})
	const off = "remote access by quick tunnel"
	want := RemoteCheck{"remote", "fail", "quick-tunnel, " + f.cloudflared() + ": not running", off, TunnelHint(f.env.Server)}
	if got := checkTunnel(t.Context(), f.env); got != want {
		t.Errorf("with no tunnel running: %+v, want %+v", got, want)
	}
	f.keep()
	f.up()
	want = RemoteCheck{Name: "remote", State: "ok", Detail: "quick-tunnel, " + f.cloudflared()}
	if got := checkTunnel(t.Context(), f.env); got != want {
		t.Errorf("with the tunnel running: %+v, want %+v", got, want)
	}
	elsewhere := f.env
	elsewhere.Server.Remote.Listen = "127.0.0.1:7599"
	want = RemoteCheck{"remote", "fail", "quick-tunnel, " + f.cloudflared() + ": another tunnel answers at " + f.env.Server.Remote.Metrics + ", and leads to http://127.0.0.1:7532", off,
		"stop that one, or give this Spiffa another SPIFFA_TUNNEL_METRICS in " + filepath.Join(f.env.Server.Home, "spiffa.env")}
	if got := checkTunnel(t.Context(), elsewhere); got != want {
		t.Errorf("with another's tunnel there: %+v, want %+v", got, want)
	}
	if err := os.Remove(f.cloudflared()); err != nil {
		t.Fatal(err)
	}
	if got := checkTunnel(t.Context(), f.env); got.State != "missing" || got.Detail != "no cloudflared" || got.Off != off || got.Fix == "" {
		t.Errorf("with no cloudflared: %+v", got)
	}
	// one whose program went meanwhile is ended all the same
	if stopped, err := stopTunnel(f.env.Server.Home); !stopped || err != nil || tunnelRuns(f.env.Server.Home) {
		t.Errorf("ending the tunnel whose program is gone: %v, %v", stopped, err)
	}
}

// The doctor's check of remote access goes by the settings and by the server
// that runs, if one does: one that has another mode than they say has not
// read them since, and lets devices in, or none, whatever they say.
func TestCheckRemote(t *testing.T) {
	off := config.Remote{Mode: config.RemoteOff}
	byURL := config.Remote{Mode: config.RemoteURL, Host: "spiffa.example.test", Listen: "127.0.0.1:7730"}
	direct := config.Remote{Mode: config.RemoteDirect, Host: "192.0.2.20:7533", Listen: "192.0.2.20:7533", Cert: "/etc/spiffa.crt"}
	runs := func(r api.RemoteStatus) *api.Health { return &api.Health{OK: true, Remote: r} }
	ends := func(in time.Duration) *api.Certificate {
		return &api.Certificate{NotAfter: time.Now().Add(in).UTC().Format(time.RFC3339)}
	}
	for _, c := range []struct {
		how    string
		remote config.Remote
		health *api.Health
		state  string
		detail string
	}{
		{"off, with no server", off, nil, "ok", "off"},
		{"off, as a server starts", off, &api.Health{Starting: true}, "ok", "off"},
		{"off, and in the server", off, runs(api.RemoteStatus{Mode: "off", Why: "remote access is off"}), "ok", "off"},
		{"off, and not in the server", off, runs(api.RemoteStatus{Mode: "quick-tunnel", Listening: true}), "fail", "off by the settings, and quick-tunnel in the server that runs, which read them before"},
		{"url, and not in the server", byURL, runs(api.RemoteStatus{Mode: "off"}), "fail", "url by the settings, and off in the server that runs, which read them before"},
		{"url, with no server", byURL, nil, "ok", "url, https://spiffa.example.test; the server is not running"},
		{"url, as a server starts", byURL, &api.Health{Starting: true}, "ok", "url, https://spiffa.example.test; the server is starting"},
		{"url, in an older server", byURL, runs(api.RemoteStatus{Listening: true}), "ok", "url, https://spiffa.example.test"},
		{"url", byURL, runs(api.RemoteStatus{Mode: "url", Listening: true}), "ok", "url, https://spiffa.example.test"},
		{"url, on an address another has", byURL, runs(api.RemoteStatus{Mode: "url", Why: "127.0.0.1:7730 is in use"}), "fail", "url, https://spiffa.example.test: 127.0.0.1:7730 is in use"},
		{"direct", direct, runs(api.RemoteStatus{Mode: "direct", Listening: true, Certificate: ends(40*24*time.Hour + time.Minute)}), "ok", "direct, https://192.0.2.20:7533, its certificate for 40 more days"},
		{"direct, with a certificate that ends", direct, runs(api.RemoteStatus{Mode: "direct", Listening: true, Certificate: ends(49 * time.Hour)}), "fail", "direct, https://192.0.2.20:7533, its certificate for 2 more days"},
	} {
		got := CheckRemote(t.Context(), config.Config{Home: t.TempDir(), Remote: c.remote}, c.health)
		if got.Name != "remote" || got.State != c.state || got.Detail != c.detail || (got.State == "ok") != (got.Off == "" && got.Fix == "") {
			t.Errorf("%s: %+v, want %s, %q, and what to do when that is not ok", c.how, got, c.state, c.detail)
		}
	}
}

// A tunnel the server ran, as from a window without systemd's session, makes
// way for the unit an install with one writes.
func TestAServiceTakesTheServersTunnelOver(t *testing.T) {
	f := newFixture(t)
	f.fakeTunnel()
	f.install(Options{Agents: "none", NoService: true})
	stop := f.keep()
	first := f.up()
	stop()
	f.install(Options{Agents: "none", NoWindows: true})
	if first.running() {
		t.Error("the server's tunnel runs on beside the unit")
	}
	var tunnels []string
	for _, it := range f.record().Items {
		if isTunnel(it) {
			tunnels = append(tunnels, it.Kind)
		}
	}
	if !slices.Equal(tunnels, []string{kindUnit}) {
		t.Errorf("install.json records the tunnels %q, want the unit", tunnels)
	}
}

// One that may not be ended, as another user's with the same arguments, keeps
// none of this user's from being ended: what is left is said, at once, and
// ending it again is tried again.
func TestATunnelOfAnotherUsersKeepsNoneRunning(t *testing.T) {
	f := newFixture(t)
	f.fakeTunnel()
	if err := os.MkdirAll(f.env.Server.Home, 0o700); err != nil {
		t.Fatal(err)
	}
	var pids []int
	for range 3 {
		cfg := f.env.Server
		cfg.Remote.Metrics = freeMetrics(t)
		if err := startTunnel(cfg, f.cloudflared()); err != nil {
			t.Fatal(err)
		}
	}
	for until := time.Now().Add(10 * time.Second); len(pids) < 3; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatalf("%d tunnels run, want 3", len(pids))
		}
		pids, _ = proc.WithArgs(tunnelMark(f.env.Server.Home)...)
	}
	others := pids[0] // the one that is met first
	signal := endProcess
	t.Cleanup(func() { endProcess = signal })
	endProcess = func(p *os.Process, how os.Signal) error {
		if p.Pid == others {
			return os.ErrPermission
		}
		return signal(p, how)
	}
	began := time.Now()
	stopped, err := stopTunnel(f.env.Server.Home)
	if want := fmt.Sprintf("cloudflared (pid %d) runs on: ", others); !stopped || err == nil || !strings.HasPrefix(err.Error(), want) || time.Since(began) > 4*time.Second {
		t.Errorf("stopTunnel = %t, %v after %s; want %q", stopped, err, time.Since(began), want)
	}
	if left, _ := proc.WithArgs(tunnelMark(f.env.Server.Home)...); !slices.Equal(left, []int{others}) {
		t.Errorf("%v run on, want %d alone", left, others)
	}
	if stopped, err := stopTunnel(f.env.Server.Home); stopped || err == nil {
		t.Errorf("with the other's alone stopTunnel = %t, %v; want none stopped, and what is left", stopped, err)
	}
	endProcess = signal
	if stopped, err := stopTunnel(f.env.Server.Home); !stopped || err != nil || tunnelRuns(f.env.Server.Home) {
		t.Errorf("once it may be ended: %t, %v", stopped, err)
	}
}

// A home that is reached by two names, as through a link, has one tunnel: it is
// known, and ended, by each, whichever it was started by.
func TestTheTunnelOfAHomeWithTwoNames(t *testing.T) {
	f := newFixture(t)
	f.fakeTunnel()
	home := f.env.Server.Home
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.root, "by another name")
	if err := links.Dir(home, link); err != nil {
		t.Fatal(err)
	}
	under := filepath.Join(f.root, "linked", "not yet there") // a home that is made later, in a folder reached by a link
	if err := errors.Join(os.Mkdir(filepath.Join(f.root, "real"), 0o755), links.Dir(filepath.Join(f.root, "real"), filepath.Join(f.root, "linked"))); err != nil {
		t.Fatal(err)
	}
	if got, want := tunnelConfig(under), tunnelConfig(filepath.Join(f.root, "real", "not yet there")); got != want {
		t.Errorf("the settings file of a home that is not there yet is %s, want %s", got, want)
	}
	for by, other := range map[string]string{home: link, link: home} {
		cfg := f.env.Server
		cfg.Home = by
		if err := startTunnel(cfg, f.cloudflared()); err != nil {
			t.Fatal(err)
		}
		f.up()
		if !tunnelRuns(other) {
			t.Errorf("the tunnel started as %s's is not known as %s's", by, other)
		}
		if stopped, err := stopTunnel(other); !stopped || err != nil || tunnelRuns(by) {
			t.Errorf("ending it as %s's: %t, %v; it runs %t", other, stopped, err, tunnelRuns(by))
		}
		_, _ = stopTunnel(by)
	}
}

// A tunnel that was stopped is gone, its address too, so that the next one
// finds that free.
func TestAStoppedTunnelIsGone(t *testing.T) {
	f := newFixture(t)
	metrics := f.fakeTunnel()
	if err := os.MkdirAll(f.env.Server.Home, 0o700); err != nil {
		t.Fatal(err)
	}
	for range 25 {
		if err := startTunnel(f.env.Server, f.cloudflared()); err != nil {
			t.Fatal(err)
		}
		f.up()
		if stopped, err := stopTunnel(f.env.Server.Home); !stopped || err != nil {
			t.Fatalf("stopTunnel = %v, %v", stopped, err)
		}
		if c, err := net.Dial("tcp", strings.TrimPrefix(metrics, "http://")); err == nil {
			c.Close()
			t.Fatal("the stopped cloudflared still has its address")
		}
	}
}

// cloudflared reads TUNNEL_ variables as flags, TUNNEL_BASTION even when it
// is false, and would lead visitors to any address on this machine with it.
// So it gets an environment of its own, however it is run: the few variables
// it needs, where they are set, and nothing else of the server's.
func TestCloudflaredsEnvironment(t *testing.T) {
	f := newFixture(t)
	f.fakeTunnel()
	t.Setenv("TUNNEL_BASTION", "false")
	t.Setenv("TUNNEL_NAME", "mine")
	t.Setenv("tunnel_url", "http://127.0.0.1:7531")
	t.Setenv("SPIFFA_SECRET", "s")
	t.Setenv("HTTPS_PROXY", "http://proxy.example.com:3128/a b$c")
	f.do(func() error { return startTunnel(f.env.Server, f.cloudflared()) })
	f.up()
	got := strings.Split(f.read(f.cloudflared()+".env"), "\n")
	for _, v := range got {
		name, _, _ := strings.Cut(v, "=")
		if runtime.GOOS == "windows" && slices.Contains(windowsTunnelVars, strings.ToUpper(name)) {
			continue
		}
		if !slices.Contains([]string{"PATH", "HOME", "HTTPS_PROXY", "TMPDIR", "GORACE"}, name) {
			t.Errorf("cloudflared got %s", name) // never its value
		}
	}
	for _, want := range []string{"HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH"), "HTTPS_PROXY=http://proxy.example.com:3128/a b$c"} {
		if !slices.Contains(got, want) {
			t.Errorf("cloudflared did not get %s", want)
		}
	}
}

// A service runs cloudflared by a shell script that lets the same variables
// through, with values of any kind, and its arguments as they are.
func TestCleanly(t *testing.T) {
	testenv.SkipOnWindows(t, "no service runs cloudflared there")
	dir := t.TempDir()
	tells := filepath.Join(dir, "it's=a \"program\"")
	if err := os.WriteFile(tells, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" >&2\nexec /usr/bin/env\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	program, args := job{program: tells, args: []string{"tunnel", "--config", "/a b/$HOME.yml"}, clean: true}.command()
	cmd := exec.Command(program, args...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=/h o\"me", "HTTPS_PROXY=http://p:1/$(touch " + filepath.Join(dir, "ran") + ")`x`", "no_proxy=",
		"TUNNEL_BASTION=false", "TUNNEL_NAME=mine", "tunnel_url=x", "SPIFFA_SECRET=s"}
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		t.Fatalf("%v: %s", err, errOut.String())
	}
	if got := errOut.String(); got != "tunnel\n--config\n/a b/$HOME.yml\n" {
		t.Errorf("the arguments came as %q", got)
	}
	got := strings.Split(strings.TrimSpace(out.String()), "\n")
	// a shell adds these itself
	got = slices.DeleteFunc(got, func(v string) bool {
		return strings.HasPrefix(v, "PWD=") || strings.HasPrefix(v, "SHLVL=") || strings.HasPrefix(v, "_=")
	})
	slices.Sort(got)
	want := slices.Clone(cmd.Env[:4])
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("it got %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
		t.Error("a value was run as a command")
	}
}

// What a program gets on each system: on Windows names have no case.
func TestTunnelEnviron(t *testing.T) {
	environ := []string{"Path=p", "SystemRoot=r", "PATH=q", "TUNNEL_NAME=x", "https_proxy=y", "Tunnel_Bastion=1", "TEMP=t"}
	for goos, want := range map[string][]string{"windows": {"Path=p", "SystemRoot=r", "PATH=q", "https_proxy=y", "TEMP=t"}, "linux": {"PATH=q", "https_proxy=y"}} {
		if got := tunnelEnviron(environ, goos); !slices.Equal(got, want) {
			t.Errorf("on %s: %q, want %q", goos, got, want)
		}
	}
}

// A cloudflared of this home that install.json does not know of is ended by
// the next turn, on or off, whatever its program; another's, with the same
// program or with no --config, never is.
func TestAnOrphanedTunnel(t *testing.T) {
	f := newFixture(t)
	metrics := f.fakeTunnel()
	f.spiffaEnv("SPIFFA_TUNNEL_METRICS=" + metrics + "\n")
	start := func(args ...string) *exec.Cmd {
		cmd := exec.Command(f.cloudflared(), append([]string{"tunnel", "--metrics", strings.TrimPrefix(freeMetrics(t), "http://")}, args...)...)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { _ = cmd.Wait() }()
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		return cmd
	}
	byHand, others := start(), start("--config", filepath.Join(f.root, "another", "cloudflared.yml"))

	if err := os.MkdirAll(f.env.Server.Home, 0o700); err != nil {
		t.Fatal(err)
	}
	q, ctx := f.quick(), t.Context()
	for name, turn := range map[string]func() error{
		"on":  func() error { return errors.Join(q.Prepare(ctx, nil), q.Start(ctx)) },
		"off": func() error { return errors.Join(q.Off(ctx), q.Stop(ctx)) },
	} {
		if err := startTunnel(f.env.Server, f.cloudflared()); err != nil {
			t.Fatal(err)
		}
		orphan := f.up()
		if err := turn(); err != nil {
			t.Fatalf("turning it %s beside an orphan: %v", name, err)
		}
		if orphan.running() {
			t.Errorf("turning it %s leaves the orphan", name)
		}
		f.do(func() error { return q.Off(ctx) }, func() error { return q.Stop(ctx) })
	}
	for name, cmd := range map[string]*exec.Cmd{"one by hand": byHand, "another home's": others} {
		if _, err := proc.Program(cmd.Process.Pid); err != nil {
			t.Errorf("%s was ended", name)
		}
	}
}

// Stopping the server for good ends the tunnel it ran, once it has ended
// itself, and the next server starts another; one that a service runs goes
// on, and how to end it is said.
func TestStopTunnel(t *testing.T) {
	f := newFixture(t)
	f.fakeTunnel()
	f.install(Options{Agents: "none", NoService: true})
	stop := f.keep()
	first := f.up()
	waited := false
	says, err := StopTunnel(t.Context(), f.env.Server, func() error { waited = true; stop(); return nil })
	if err != nil || !waited || first.running() || says != "stopped the quick tunnel: the next one has a new address, where each device pairs again" {
		t.Errorf("StopTunnel = %q, %v; it waited for the server %v, and the tunnel runs %v", says, err, waited, first.running())
	}
	f.keep()
	if next := f.up(); next.PID == first.PID {
		t.Error("the next server starts no tunnel")
	}

	f = newFixture(t)
	metrics := freeMetrics(t)
	f.spiffaEnv("SPIFFA_REMOTE=quick-tunnel\nSPIFFA_TUNNEL_METRICS=" + metrics + "\n")
	f.env.Server.Remote = config.Remote{Mode: config.RemoteQuickTunnel, Metrics: metrics}
	f.install(Options{Agents: "none", NoWindows: true})
	never := func() error { t.Error("it waited for the server"); return nil }
	if says, err := StopTunnel(t.Context(), f.env.Server, never); says != "" || err != nil {
		t.Errorf("with the service's tunnel down: %q, %v", says, err)
	}
	ln, err := net.Listen("tcp", strings.TrimPrefix(metrics, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = http.Serve(ln, http.NotFoundHandler()) }()
	defer ln.Close()
	want := "the quick tunnel runs on as a service, and keeps its address, where nothing answers now; systemctl --user stop spiffa-tunnel ends it"
	if says, err := StopTunnel(t.Context(), f.env.Server, never); says != want || err != nil {
		t.Errorf("with the service's tunnel up: %q, %v; want %q", says, err, want)
	}
}

// Off has the settings say off before anything else, and what it could not
// end stays noted, for the next server to end.
func TestOffIsSavedFirst(t *testing.T) {
	f := newFixture(t)
	f.spiffaEnv("SPIFFA_TUNNEL_METRICS=" + freeMetrics(t) + "\n")
	f.install(Options{Agents: "none", NoWindows: true})
	q, ctx := f.quick(), t.Context()
	f.do(func() error { return q.Prepare(ctx, nil) }, func() error { return q.Start(ctx) }, func() error { return q.Keep(ctx) })
	if q.CutShort() != "" {
		t.Errorf("after a turn that ended: %q", q.CutShort())
	}
	t.Setenv("SPIFFA_FAKE_SYSTEMCTL_FAILS", "disable")
	if err := errors.Join(q.Off(ctx), q.Stop(ctx)); err == nil {
		t.Error("Stop with a systemctl that fails: no error")
	}
	if f.kept() != "off" || q.CutShort() != config.RemoteOff {
		t.Errorf("the settings say %q, and the note %q; want off in both", f.kept(), q.CutShort())
	}
	t.Setenv("SPIFFA_FAKE_SYSTEMCTL_FAILS", "")
	if cut, err := q.Finish(ctx); cut != config.RemoteOff || err != nil {
		t.Errorf("the next server's Finish = %q, %v", cut, err)
	}
	if q.CutShort() != "" {
		t.Error("the note stays")
	}
	f.wantGone(f.tunnelPath())
}

// A tunnel's unit from before cloudflared had an environment of its own stays
// as it is: another command would restart the tunnel, at a new address.
func TestAnOlderTunnelUnitStays(t *testing.T) {
	f := newFixture(t)
	f.spiffaEnv("SPIFFA_REMOTE=quick-tunnel\nSPIFFA_TUNNEL_METRICS=http://127.0.0.1:20242\n")
	f.env.Server.Remote = config.Remote{Mode: config.RemoteQuickTunnel, Metrics: "http://127.0.0.1:20242"}
	f.install(Options{Agents: "none", NoWindows: true})
	f.wantFile(f.tunnelPath(), f.tunnelUnitText(f.cloudflared()))
	older := strings.Replace(f.tunnelUnitText(f.cloudflared()), wantCleanly+" ", "", 1)
	f.write(f.tunnelPath(), older, 0o644)
	record := filepath.Join(f.env.Server.Home, "install.json")
	data, err := json.Marshal(wantCleanly + " ")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(f.read(record), strings.Trim(string(data), `"`), "", 1)
	if text == f.read(record) {
		t.Fatalf("install.json holds no such command:\n%s", text)
	}
	f.write(record, text, 0o600)
	f.newCalls()
	f.install(Options{Agents: "none", NoWindows: true})
	f.wantFile(f.tunnelPath(), older)
	f.wantCalls("the install over an older unit", unitCalls()...)
}

// shims are the ways a cloudflared that a version manager or a script of the
// owner's stands before is run, each a shell script with the path of the real
// one for %s.
var shims = map[string]string{
	"that becomes it":         "exec '%s' \"$@\"\n",
	"that waits for it":       "'%s' \"$@\"\nexit $?\n",
	"that leaves it and ends": "'%s' \"$@\" &\n",
}

// shimmed gives the quick tunnel a cloudflared behind the script shim, and
// returns the address of its metrics.
func (f *fixture) shimmed(shim string) (metrics string) {
	f.t.Helper()
	testenv.SkipOnWindows(f.t, "the shims are shell scripts")
	metrics = freeMetrics(f.t)
	real := filepath.Join(f.root, "installs", "cloudflared", "2026", "cloudflared")
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.root, "bin", "systemctl"), real); err != nil {
		f.t.Fatal(err)
	}
	f.write(real+".calls", f.calls, 0o600)
	path := filepath.Join(f.root, "shims", "cloudflared")
	f.write(path, "#!/bin/sh\n"+strings.ReplaceAll(shim, "%s", real), 0o755)
	f.spiffaEnv("SPIFFA_TUNNEL_METRICS=" + metrics + "\nSPIFFA_CLOUDFLARED=" + path + "\n")
	f.env.Server.Remote = config.Remote{Mode: config.RemoteQuickTunnel, Metrics: metrics}
	f.t.Cleanup(func() {
		// whatever the code under test leaves, by the address it alone has
		for range 3 {
			pids, _ := proc.WithArgs("--metrics", strings.TrimPrefix(metrics, "http://"))
			for _, pid := range pids {
				if p, err := os.FindProcess(pid); err == nil {
					_ = p.Kill()
				}
			}
		}
	})
	return metrics
}

func (f *fixture) answers() bool {
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		if metricsAnswer(f.t.Context(), f.env.Server) {
			return true
		}
	}
	return false
}

// A cloudflared behind a shim runs under another program's name than the one
// Spiffa started, and maybe in another process: it is up all the same, and Off
// ends it, as does stopping the server for good. One that is not this home's
// goes on.
func TestATunnelBehindAShim(t *testing.T) {
	for name, shim := range shims {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.shimmed(shim)
			others := exec.Command(filepath.Join(f.root, "installs", "cloudflared", "2026", "cloudflared"), "tunnel", "--config",
				filepath.Join(f.root, "another", "cloudflared.yml"), "--metrics", strings.TrimPrefix(freeMetrics(t), "http://"))
			if err := others.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = others.Process.Kill(); _ = others.Wait() }()
			q, ctx := f.quick(), t.Context()
			on := func() {
				t.Helper()
				f.do(func() error { return q.Prepare(ctx, nil) }, func() error { return q.Start(ctx) })
				if !f.answers() {
					t.Fatalf("no tunnel runs; its log: %s", f.read(TunnelLog(f.env.Server.Home)))
				}
			}
			on()
			time.Sleep(100 * time.Millisecond) // the shim has done what it does
			if q.Ended(ctx) {
				t.Error("the tunnel counts as ended while it runs")
			}
			f.do(func() error { return q.Off(ctx) }, func() error { return q.Stop(ctx) })
			if metricsAnswer(ctx, f.env.Server) {
				t.Error("after Off the tunnel runs on")
			}
			on()
			if _, err := StopTunnel(ctx, f.env.Server, func() error { return nil }); err != nil || metricsAnswer(ctx, f.env.Server) {
				t.Errorf("after the server was stopped for good the tunnel runs %v, %v", metricsAnswer(ctx, f.env.Server), err)
			}
			if _, err := proc.Program(others.Process.Pid); err != nil {
				t.Error("another home's cloudflared was ended")
			}
		})
	}
}

// A tunnel that cannot be known for this home's, as its shim gives it no
// settings file, is not ended, and Off says that it still answers; so does
// stopping the server for good: whether it leads to this one's listener, or
// does not say where it leads.
func TestATunnelThatOffCannotEnd(t *testing.T) {
	for name, shim := range map[string]string{"it leads here": "'%s' tunnel --metrics \"${6}\" --url \"${8}\" &\n", "it does not say": "'%s' tunnel --metrics \"${6}\" &\n"} {
		t.Run(name, func(t *testing.T) { offCannotEnd(t, shim) })
	}
}

func offCannotEnd(t *testing.T, shim string) {
	f := newFixture(t)
	metrics := f.shimmed(shim)
	q, ctx := f.quick(), t.Context()
	f.do(func() error { return q.Prepare(ctx, nil) }, func() error { return q.Start(ctx) })
	if !f.answers() {
		t.Fatal("no tunnel runs")
	}
	want := "a tunnel still answers at " + metrics
	if err := errors.Join(q.Off(ctx), q.Stop(ctx)); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Off and Stop with a tunnel that goes on: %v, want %q", err, want)
	}
	if f.kept() != "off" || q.CutShort() != config.RemoteOff {
		t.Errorf("the settings say %q, the note %q; want off in both", f.kept(), q.CutShort())
	}
	if _, err := StopTunnel(ctx, f.env.Server, func() error { return nil }); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("stopping the server for good: %v, want %q", err, want)
	}
}

// Another Spiffa's tunnel that answers at the address of this one's metrics,
// as it came up first after a restart of the machine, is not taken for this
// one's that does not end: Off and stop leave it, and are done.
func TestOffBesideAnothersTunnelAtItsMetrics(t *testing.T) {
	f := newFixture(t)
	metrics := f.fakeTunnel()
	f.spiffaEnv("SPIFFA_REMOTE_LISTEN=127.0.0.1:7599\nSPIFFA_TUNNEL_METRICS=" + metrics + "\n")
	q, ctx := f.quick(), t.Context()
	on := func() {
		t.Helper()
		f.do(func() error { return q.Prepare(ctx, nil) }, func() error { return q.Start(ctx) }, func() error { return q.Keep(ctx) })
		f.up()
		if stopped, err := stopTunnel(f.env.Server.Home); !stopped || err != nil {
			t.Fatalf("ending this one's: %t, %v", stopped, err)
		}
	}
	on()
	others := exec.Command(f.cloudflared(), "tunnel", "--metrics", strings.TrimPrefix(metrics, "http://"), "--url", "http://127.0.0.1:7532")
	if err := others.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = others.Process.Kill(); _ = others.Wait() }()
	if !f.answers() {
		t.Fatal("the other's tunnel does not run")
	}
	if says, err := StopTunnel(ctx, f.env.Server, func() error { return nil }); says != "" || err != nil {
		t.Errorf("StopTunnel = %q, %v; want nothing", says, err)
	}
	f.do(func() error { return q.Off(ctx) }, func() error { return q.Stop(ctx) })
	if q.Left() || !f.answers() {
		t.Errorf("after Off this one's is left: %t, and the other's answers: %t", q.Left(), f.answers())
	}
}

// Off notes what it is at before the settings say off, so that whatever
// moment the server is killed at, the next one ends what is left.
func TestOffIsNotedFirst(t *testing.T) {
	f := newFixture(t)
	q, path := f.quick(), filepath.Join(f.env.Server.Home, config.SettingsFile)
	missed := 0
	for range 40 {
		f.spiffaEnv("SPIFFA_REMOTE=quick-tunnel\n")
		if err := q.done(); err != nil {
			t.Fatal(err)
		}
		stop, seen := make(chan struct{}), make(chan bool, 1)
		go func() {
			unnoted := false
			for {
				select {
				case <-stop:
					seen <- unnoted
					return
				default:
				}
				if data, _ := os.ReadFile(path); strings.Contains(string(data), "SPIFFA_REMOTE=off") && q.CutShort() == "" {
					unnoted = true
				}
				// a pause between the looks: on Windows a file that is open cannot be
				// replaced, and Off's write would wait for ever on one that always is
				time.Sleep(200 * time.Microsecond)
			}
		}()
		if err := q.Off(t.Context()); err != nil {
			t.Fatal(err)
		}
		close(stop)
		if <-seen {
			missed++
		}
	}
	if missed > 0 {
		t.Errorf("in %d of 40 rounds the settings said off before anything noted it", missed)
	}
}

// A line of spiffa.env that Spiffa does not read keeps nobody from turning
// remote access off: the mode changes, and every other line stays, that one
// too.
func TestOffWithALineThatDoesNotRead(t *testing.T) {
	f := newFixture(t)
	metrics := f.fakeTunnel()
	f.spiffaEnv("SPIFFA_TUNNEL_METRICS=" + metrics + "\n")
	q, ctx := f.quick(), t.Context()
	f.do(func() error { return q.Prepare(ctx, nil) }, func() error { return q.Start(ctx) }, func() error { return q.Keep(ctx) })
	f.up()
	lines := "# mine\r\nROOTS=/srv\nSPIFFA_TUNNEL_METRICS=" + metrics + "\n  SPIFFA_REMOTE = quick-tunnel\nnonsense\nSPIFFA_ROOTS=/srv/art"
	f.spiffaEnv(lines)
	if why := q.Fixed(); why != "" {
		t.Errorf("with a line that does not read the mode counts as the owner's own: %q", why)
	}
	f.do(func() error { return q.Off(ctx) }, func() error { return q.Stop(ctx) })
	if metricsAnswer(ctx, f.env.Server) {
		t.Error("the tunnel runs on")
	}
	f.wantFile(filepath.Join(f.env.Server.Home, "spiffa.env"), strings.Replace(lines, "  SPIFFA_REMOTE = quick-tunnel", "SPIFFA_REMOTE=off", 1))
	if err := q.Prepare(ctx, nil); err == nil || !strings.Contains(err.Error(), "spiffa.env line 2: ") {
		t.Errorf("turning it on with such a file: %v, want the line named", err)
	}

	// a mode of the owner's own is still his
	f.spiffaEnv("ROOTS=/srv\nSPIFFA_REMOTE=url\n")
	if got, want := q.Fixed(), "you set it up as url in "+filepath.Join(f.env.Server.Home, "spiffa.env"); got != want {
		t.Errorf("Fixed = %q, want %q", got, want)
	}
}

// On every system, with nothing faked but cloudflared itself: the server's
// tunnel is started, known while it runs, ended, and gone with its address; one
// of another home goes on.
func TestTheTunnelOfThisSystem(t *testing.T) {
	dir := t.TempDir()
	program := testenv.FakeProgram(t, dir, "cloudflared")
	if err := os.WriteFile(program+".calls", []byte(filepath.Join(dir, "calls")), 0o600); err != nil {
		t.Fatal(err)
	}
	// with a space, and what a command line has to quote
	mine := config.Config{Home: filepath.Join(dir, "my home", "a'b"), Remote: config.Remote{Mode: config.RemoteQuickTunnel, Metrics: freeMetrics(t)}}
	other := mine
	other.Home, other.Remote.Metrics = filepath.Join(dir, "my home", "a"), freeMetrics(t)
	for _, cfg := range []config.Config{mine, other} {
		if err := os.MkdirAll(cfg.Home, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := startTunnel(cfg, program); err != nil {
			t.Fatal(err)
		}
		defer func() { _, _ = stopTunnel(cfg.Home) }()
		for until := time.Now().Add(20 * time.Second); !tunnelRuns(cfg.Home) || !metricsAnswer(t.Context(), cfg); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(until) {
				data, _ := os.ReadFile(TunnelLog(cfg.Home))
				t.Fatalf("the tunnel of %s: runs %v; its log: %s", cfg.Home, tunnelRuns(cfg.Home), data)
			}
		}
	}
	if stopped, err := stopTunnel(mine.Home); !stopped || err != nil || tunnelRuns(mine.Home) || metricsAnswer(t.Context(), mine) {
		t.Errorf("stopTunnel = %v, %v; it runs %v, and its address answers %v", stopped, err, tunnelRuns(mine.Home), metricsAnswer(t.Context(), mine))
	}
	if !tunnelRuns(other.Home) || !metricsAnswer(t.Context(), other) {
		t.Error("another home's tunnel was ended")
	}
	if stopped, err := stopTunnel(mine.Home); stopped || err != nil {
		t.Errorf("once more: %v, %v", stopped, err)
	}
}

// A key that everybody on the machine can read is told of, by install and by
// doctor: who has it can stand in for Spiffa before the owner's devices.
func TestAKeyThatEverybodyCanRead(t *testing.T) {
	testenv.SkipOnWindows(t, "the bits that say who may read a file")
	f := newFixture(t)
	open := t.TempDir()
	for dir := open; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if info, err := os.Stat(dir); err != nil || info.Mode().Perm()&0o001 == 0 && os.Chmod(dir, info.Mode().Perm()|0o011) != nil {
			t.Skip("the tests' folder is not one that everybody can be let into:", dir)
		}
	}
	cert, key := filepath.Join(open, "spiffa.crt"), filepath.Join(open, "spiffa.key")
	f.write(cert, "a certificate", 0o644)
	f.write(key, "its key", 0o644)
	f.spiffaEnv("SPIFFA_REMOTE_LISTEN=192.0.2.20:7533\nSPIFFA_REMOTE_CERT=" + cert + "\nSPIFFA_REMOTE_KEY=" + key + "\n")
	says := "everybody on this machine can read the key " + key
	opts := Options{NoService: true, Agents: "none", Remote: config.RemoteDirect}
	f.install(opts)
	if !strings.Contains(f.out.String(), "warning: "+says+": chmod 600 "+key+"\n") {
		t.Errorf("install says\n%s\nwant the key's warning", f.out)
	}
	cfg := f.env.Server
	cfg.Remote = config.Remote{Mode: config.RemoteDirect, Host: "192.0.2.20:7533", Listen: "192.0.2.20:7533", Cert: cert, Key: key}
	up := &api.Health{OK: true, Remote: api.RemoteStatus{Mode: "direct", Listening: true, Certificate: &api.Certificate{NotAfter: time.Now().Add(90 * 24 * time.Hour).UTC().Format(time.RFC3339)}}}
	for _, h := range []*api.Health{nil, up} {
		if c := CheckRemote(t.Context(), cfg, h); c.State != "fail" || !strings.HasSuffix(c.Detail, ": "+says) || c.Off == "" || c.Fix != "chmod 600 "+key {
			t.Errorf("doctor's check with health %v is %+v, want the key's", h, c)
		}
	}
	quiet := func(what string) {
		t.Helper()
		f.out.Reset()
		if f.install(opts); strings.Contains(f.out.String(), "everybody") {
			t.Errorf("%s: install says\n%s", what, f.out)
		}
		if c := CheckRemote(t.Context(), cfg, up); c.State != "ok" {
			t.Errorf("%s: doctor's check is %+v", what, c)
		}
	}
	if err := os.Chmod(key, 0o640); err != nil {
		t.Fatal(err)
	}
	quiet("a key for its user and a group")
	if err := errors.Join(os.Chmod(key, 0o644), os.Chmod(open, 0o700)); err != nil {
		t.Fatal(err)
	}
	quiet("a key in a folder that nobody else gets into")
}
