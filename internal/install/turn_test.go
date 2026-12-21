package install

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/cloudflared"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/tunnel"
)

// quick is the quick tunnel beside a server of the fixture's that runs.
func (f *fixture) quick() *QuickTunnel {
	return &QuickTunnel{cfg: f.env.Server, env: func() (Env, error) {
		env := f.env
		env.Out = io.Discard
		return env, nil
	}, online: func(context.Context, string) bool { return true }}
}

// do takes the steps, each of which must succeed.
func (f *fixture) do(steps ...func() error) {
	f.t.Helper()
	for i, step := range steps {
		if err := step(); err != nil {
			f.t.Fatalf("step %d: %v", i+1, err)
		}
	}
}

func (f *fixture) kept() string {
	f.t.Helper()
	get, err := config.Settings(f.env.Server.Home, func(string) string { return "" })
	if err != nil {
		f.t.Fatal(err)
	}
	return get("SPIFFA_REMOTE")
}

// Without a service the server itself runs the tunnel that is turned on; the
// settings say so only once the last step is done, and say off before
// anything ends on the way off.
func TestQuickTunnelWithoutAService(t *testing.T) {
	f := newFixture(t)
	f.fakeTunnel()
	path := filepath.Join(f.env.Server.Home, config.SettingsFile)
	metrics, _ := strings.CutPrefix(f.read(path), "SPIFFA_REMOTE=quick-tunnel\n")
	f.spiffaEnv(metrics)
	q, ctx := f.quick(), t.Context()
	if why := q.Fixed(); why != "" || q.Download() != 0 {
		t.Errorf("Fixed %q, Download %d; want it free to turn, with a cloudflared here", why, q.Download())
	}
	r, err := q.Settings(config.RemoteQuickTunnel)
	if err != nil || r.Listen != config.DefaultRemoteListen || r.Metrics != f.env.Server.Remote.Metrics {
		t.Errorf("Settings = %+v, %v", r, err)
	}
	f.do(func() error { return q.Prepare(ctx, nil) }, func() error { return q.Start(ctx) })
	first := f.up()
	if got := f.kept(); got != "" {
		t.Errorf("the settings say %q before Keep", got)
	}
	f.do(func() error { return q.Keep(ctx) })
	if got := f.kept(); got != "quick-tunnel" {
		t.Errorf("the settings say %q after Keep", got)
	}
	f.wantGone(q.turning())
	f.do(func() error { return q.Start(ctx) })
	if now := f.up(); now != first {
		t.Errorf("another Start runs %+v beside %+v", now, first)
	}
	f.wantCalls("turning it on", []string{"cloudflared", "tunnel", "--config", tunnelConfig(f.env.Server.Home), "--no-autoupdate",
		"--metrics", strings.TrimPrefix(r.Metrics, "http://"), "--url", "http://127.0.0.1:7532"})
	f.wantFile(tunnelConfig(f.env.Server.Home), "{}\n")

	f.do(func() error { return q.Off(ctx) }, func() error { return q.Stop(ctx) })
	if first.running() || f.kept() != "off" {
		t.Errorf("after Stop the tunnel runs %v, and the settings say %q", first.running(), f.kept())
	}
	f.wantGone(q.turning())
	f.wantGone(filepath.Join(f.env.Server.Home, "install.json"))
}

// Where a service runs the server, one runs the tunnel too, and the server's
// is never restarted for it.
func TestQuickTunnelAsAService(t *testing.T) {
	f := newFixture(t)
	f.spiffaEnv("SPIFFA_TUNNEL_METRICS=" + freeMetrics(t) + "\n")
	f.install(Options{Agents: "none", NoWindows: true})
	f.newCalls()
	q, ctx := f.quick(), t.Context()
	f.do(func() error { return q.Prepare(ctx, nil) }, func() error { return q.Start(ctx) }, func() error { return q.Keep(ctx) })
	f.wantCalls("turning it on", []string{"systemctl", "--user", "daemon-reload"}, []string{"systemctl", "--user", "enable", "--now", "spiffa-tunnel.service"})
	if unit := f.read(f.tunnelPath()); !strings.Contains(unit, "ExecStart="+wantCleanly+" "+f.cloudflared()+" tunnel --config ") {
		t.Errorf("the tunnel's unit:\n%s", unit)
	}

	// installing again finds all as it is to be
	f.install(Options{Agents: "none", NoWindows: true})
	f.wantCalls("the install after", unitCalls()...)

	f.do(func() error { return q.Off(ctx) }, func() error { return q.Stop(ctx) })
	f.wantCalls("turning it off", []string{"systemctl", "--user", "disable", "--now", "spiffa-tunnel.service"}, []string{"systemctl", "--user", "daemon-reload"})
	f.wantGone(f.tunnelPath())
	f.install(Options{Agents: "none", NoWindows: true})
	f.wantCalls("the install after it is off", serverCalls()...)
}

// What the owner set up, or the environment says, is not turned here; and
// turning it on tells the size of the download it takes.
func TestQuickTunnelFixedAndDownload(t *testing.T) {
	f := newFixture(t)
	q := f.quick()
	path := filepath.Join(f.env.Server.Home, "spiffa.env")
	f.spiffaEnv("SPIFFA_REMOTE=url\nSPIFFA_REMOTE_URL=https://a.example.com\n")
	if got, want := q.Fixed(), "you set it up as url in "+path; got != want {
		t.Errorf("Fixed = %q, want %q", got, want)
	}
	f.spiffaEnv("SPIFFA_REMOTE=off\n")
	f.vars["SPIFFA_REMOTE"] = "off"
	if got, want := q.Fixed(), "SPIFFA_REMOTE=off is set in the environment Spiffa's server started with, which goes before "+path; got != want {
		t.Errorf("Fixed = %q, want %q", got, want)
	}
	delete(f.vars, "SPIFFA_REMOTE")
	if err := os.Remove(f.cloudflared()); err != nil {
		t.Fatal(err)
	}
	if got, want := q.Download(), cloudflared.Size(f.env.Server.Home); got != want || got < 10e6 {
		t.Errorf("Download = %d, want the pinned file's %d", got, want)
	}
	f.vars["SPIFFA_CLOUDFLARED"] = filepath.Join(f.root, "no")
	if got := q.Download(); got != 0 {
		t.Errorf("Download = %d with a cloudflared of the owner's named", got)
	}
}

// A download that fails leaves nothing but the mark of a turn under way,
// which Stop, or Finish in the next server, takes away.
func TestAQuickTunnelCutShort(t *testing.T) {
	f := newFixture(t)
	f.spiffaEnv("SPIFFA_TUNNEL_METRICS=" + freeMetrics(t) + "\n")
	if err := os.Remove(f.cloudflared()); err != nil {
		t.Fatal(err)
	}
	f.env.Download = func(context.Context, string, func(int64, int64)) (string, error) { return "", errors.New("no network") }
	q, ctx := f.quick(), t.Context()
	if err := q.Prepare(ctx, nil); err == nil || err.Error() != "no network" {
		t.Errorf("Prepare = %v", err)
	}
	if cut, err := q.Finish(ctx); cut != config.RemoteQuickTunnel || err != nil || f.kept() != "off" {
		t.Errorf("Finish = %q, %v, and the settings say %q", cut, err, f.kept())
	}
	if cut, err := q.Finish(ctx); cut != "" || err != nil {
		t.Errorf("a second Finish = %q, %v", cut, err)
	}

	// after the tunnel was started
	f.write(f.cloudflared(), "#!/bin/sh\n", 0o755)
	f.install(Options{Agents: "none", NoWindows: true})
	f.do(func() error { return q.Prepare(ctx, nil) }, func() error { return q.Start(ctx) })
	if cut, err := q.Finish(ctx); cut != config.RemoteQuickTunnel || err != nil {
		t.Errorf("Finish = %q, %v", cut, err)
	}
	f.wantGone(f.tunnelPath())

	// after the settings said on: that turn had ended
	f.do(func() error { return q.Prepare(ctx, nil) }, func() error { return q.Start(ctx) }, func() error { return q.Keep(ctx) },
		func() error { return q.begin(config.RemoteQuickTunnel) })
	if cut, err := q.Finish(ctx); cut != "" || err != nil || f.kept() != "quick-tunnel" {
		t.Errorf("Finish = %q, %v, and the settings say %q", cut, err, f.kept())
	}
	if _, err := os.Stat(f.tunnelPath()); err != nil {
		t.Error(err)
	}

	// on its way off, before the settings said so
	f.do(func() error { return q.begin(config.RemoteOff) })
	if cut, err := q.Finish(ctx); cut != config.RemoteOff || err != nil || f.kept() != "off" {
		t.Errorf("Finish = %q, %v, and the settings say %q", cut, err, f.kept())
	}
	if _, err := os.Stat(f.tunnelPath()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the tunnel's unit after it was turned off: %v", err)
	}
	if got := f.recorded(); slices.ContainsFunc(got, func(it string) bool { return strings.Contains(it, "tunnel") }) {
		t.Errorf("install.json still records %q", got)
	}
}

// cloudflared's own last words of a failure, without its time.
func TestLastFailure(t *testing.T) {
	for log, want := range map[string]string{
		"": "",
		"2026-01-01T00:00:00Z INF Requesting new quick Tunnel on trycloudflare.com...\nfailed to request quick Tunnel: dial tcp: no route\n": "failed to request quick Tunnel: dial tcp: no route",
		"2026-01-01T00:00:00Z ERR Error unmarshaling QuickTunnel response: 429\n2026-01-01T00:00:01Z INF bye\n":                              "Error unmarshaling QuickTunnel response: 429",
		"2026-01-01T00:00:00Z ERR edge discovery: the DNS query failed event=0\n2026-01-01T00:00:00Z ERR Please try the following things to diagnose this issue: event=0\n" +
			"2026-01-01T00:00:00Z ERR   1. ensure that argotunnel.com is there. event=0\n": "edge discovery: the DNS query failed",
		strings.Repeat("x", 300) + " failed": strings.Repeat("x", 200) + "…",
		// nothing of it moves a terminal's cursor, or names its window
		"failed \x1b]0;mine\x07\x1b[2J\x1b[1;31mred\x9b31m \xc2\x9b31m\u202e\tend\r": "failed ]0;mine[2J[1;31mred31m 31m end",
	} {
		if got := lastFailure([]byte(log)); got != want {
			t.Errorf("lastFailure(%.60q) = %q, want %q", log, got, want)
		}
	}
}

// Why there is no cloudflared, for someone who has never heard of it: what
// happened and what to do, without the names of settings, which the technical
// line leaves out too. A machine that reaches nothing is told apart from a
// network that blocks the download.
func TestDownloadFailuresInPlainWords(t *testing.T) {
	for name, c := range map[string]struct {
		err     error
		offline bool
		want    tunnel.Failure
	}{
		"offline": {&cloudflared.Error{Fault: cloudflared.Unreached, Err: errors.New("no such host")}, true,
			tunnel.Failure{Why: "This machine seems to be offline. Connect it to the internet and try again.", Detail: "no such host"}},
		"blocked": {&cloudflared.Error{Fault: cloudflared.Unreached, Err: errors.New("no such host")}, false,
			tunnel.Failure{Why: "This network does not let Spiffa download Cloudflare's program.", Detail: "no such host", Help: tunnel.HelpDownload}},
		"broken off": {&cloudflared.Error{Fault: cloudflared.Broken, Err: errors.New("nothing came")}, false,
			tunnel.Failure{Why: "The download of Cloudflare's program broke off. Try again.", Detail: "nothing came", Help: tunnel.HelpDownload}},
		"another file": {&cloudflared.Error{Fault: cloudflared.Wrong, Err: errors.New("its SHA-256")}, false,
			tunnel.Failure{Why: "What was downloaded is not Cloudflare's program as Spiffa knows it, so Spiffa deleted it.", Detail: "its SHA-256", Help: tunnel.HelpDownload}},
		"a full disk": {&cloudflared.Error{Fault: cloudflared.NoRoom, Err: errors.New("no room")}, false,
			tunnel.Failure{Why: "There is no room on the disk for Cloudflare's program. Make some and try again.", Detail: "no room"}},
		"an unknown machine": {&cloudflared.Error{Fault: cloudflared.Unknown, Err: errors.New("plan9/arm")}, false,
			tunnel.Failure{Why: "Spiffa knows no download of Cloudflare's program for this kind of machine.", Detail: "plan9/arm", Help: tunnel.HelpDownload}},
		"a refusal": {&cloudflared.Error{Err: errors.New("answered 503")}, false,
			tunnel.Failure{Why: "Cloudflare's program could not be downloaded. Try again in a few minutes.", Detail: "answered 503", Help: tunnel.HelpDownload}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			if err := os.Remove(f.cloudflared()); err != nil {
				t.Fatal(err)
			}
			f.env.Download = func(context.Context, string, func(int64, int64)) (string, error) { return "", c.err }
			q := f.quick()
			q.online = func(_ context.Context, host string) bool {
				if host != "api.trycloudflare.com" {
					t.Errorf("whether the machine is online was asked of %s", host)
				}
				return !c.offline
			}
			got, ok := errors.AsType[*tunnel.Failure](q.Prepare(t.Context(), nil))
			if !ok || *got != c.want {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}

	f := newFixture(t)
	f.vars["SPIFFA_CLOUDFLARED"] = filepath.Join(f.root, "no")
	want := tunnel.Failure{Why: "Your settings name a cloudflared that is not there.", Detail: "no program at " + filepath.Join(f.root, "no"), Help: tunnel.HelpDownload}
	if got, ok := errors.AsType[*tunnel.Failure](f.quick().Prepare(t.Context(), nil)); !ok || *got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// Why cloudflared ended, from the lines the real one writes.
func TestTroubleInPlainWords(t *testing.T) {
	const asks = "2026-01-01T00:00:00Z INF Requesting new quick Tunnel on trycloudflare.com...\n"
	lookup := "failed to request quick Tunnel: Post \"https://api.trycloudflare.com/tunnel\": dial tcp: lookup api.trycloudflare.com: no such host"
	discovery := "Initiating shutdown error=\"Could not lookup srv records on _v2-origintunneld._tcp.argotunnel.com: network is unreachable\""
	for name, c := range map[string]struct {
		log    string
		online bool
		want   *tunnel.Failure
	}{
		"nothing": {asks, true, nil},
		"too many": {asks + "quick tunnel provisioning failed with status 429\n", false,
			&tunnel.Failure{Why: "Cloudflare is giving out no new addresses right now. Try again in a few minutes.", Detail: "cloudflared: quick tunnel provisioning failed with status 429"}},
		"offline": {asks + lookup + "\n", false,
			&tunnel.Failure{Why: "This machine seems to be offline. Connect it to the internet and try again.", Detail: "cloudflared: " + lookup}},
		"blocked": {asks + lookup + "\n", true,
			&tunnel.Failure{Why: "This network does not let Spiffa connect to Cloudflare.", Detail: "cloudflared: " + lookup, Help: tunnel.HelpNetwork}},
		"blocked later": {asks + "2026-01-01T00:00:00Z ERR " + discovery + "\n2026-01-01T00:00:00Z INF Starting metrics server on 127.0.0.1:20242/metrics\n", true,
			&tunnel.Failure{Why: "This network does not let Spiffa connect to Cloudflare.", Detail: "cloudflared: " + discovery, Help: tunnel.HelpNetwork}},
		"anything else": {asks + "quick tunnel provisioning failed with status 500\n", true,
			&tunnel.Failure{Why: "The connection to Cloudflare failed. Try again in a few minutes.", Detail: "cloudflared: quick tunnel provisioning failed with status 500"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.write(TunnelLog(f.env.Server.Home), c.log, 0o600)
			q := f.quick()
			q.online = func(context.Context, string) bool { return c.online }
			got := q.Trouble(t.Context())
			if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

// Where a service runs the tunnel, cloudflared's own lines are asked for:
// those about the service would have systemd's last word in place of its.
func TestTroubleOfAService(t *testing.T) {
	f := newFixture(t)
	f.spiffaEnv("SPIFFA_TUNNEL_METRICS=" + freeMetrics(t) + "\n")
	f.install(Options{Agents: "none", NoWindows: true})
	q, ctx := f.quick(), t.Context()
	f.do(func() error { return q.Prepare(ctx, nil) }, func() error { return q.Start(ctx) })
	f.newCalls()
	if got := q.Trouble(ctx); got == nil || got.Detail != "cloudflared: quick tunnel provisioning failed with status 429" {
		t.Errorf("Trouble = %+v, want cloudflared's own words", got)
	}
	f.wantCalls("the journal", []string{"journalctl", "--user", "_SYSTEMD_USER_UNIT=spiffa-tunnel.service", "-n", "50", "-o", "cat", "--since", "-2min"})
}

// Where a tunnel that is not this server's answers, as another Spiffa's on
// the machine does, none is started: its address would be taken for this
// one's.
func TestQuickTunnelBesideAnother(t *testing.T) {
	f := newFixture(t)
	metrics := f.fakeTunnel()
	f.spiffaEnv("SPIFFA_TUNNEL_METRICS=" + metrics + "\n")
	other := exec.Command(f.cloudflared(), "tunnel", "--metrics", strings.TrimPrefix(metrics, "http://"))
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Process.Kill(); _ = other.Wait() }()
	for !metricsAnswer(t.Context(), f.env.Server) {
		time.Sleep(10 * time.Millisecond)
	}
	f.newCalls()
	q := f.quick()
	want := tunnel.Failure{Why: "Another tunnel is on this machine already, where Spiffa's is to be. Close it and try again.",
		Detail: "another program answers at " + metrics, Help: tunnel.HelpInTheWay}
	if f, ok := errors.AsType[*tunnel.Failure](q.Start(t.Context())); !ok || *f != want {
		t.Errorf("Start beside another tunnel: %+v, want %+v", f, want)
	}
	f.wantCalls("Start beside another tunnel")
	f.wantGone(filepath.Join(f.env.Server.Home, "install.json"))
}

// A quick tunnel that is set up, or runs, is Off's to end also once the
// settings say another mode. Where the environment of the server says which,
// Off ends it as well, and says that the next start has it on again.
func TestOffWithAnotherModeWrittenMeanwhile(t *testing.T) {
	f := newFixture(t)
	metrics := f.fakeTunnel()
	f.spiffaEnv("SPIFFA_TUNNEL_METRICS=" + metrics + "\n")
	q, ctx := f.quick(), t.Context()
	if q.Left() {
		t.Error("a tunnel is left before any was turned on")
	}
	on := func() {
		t.Helper()
		f.do(func() error { return q.Prepare(ctx, nil) }, func() error { return q.Start(ctx) }, func() error { return q.Keep(ctx) })
		f.up()
	}
	on()
	f.spiffaEnv("SPIFFA_REMOTE=url\nSPIFFA_REMOTE_URL=https://a.example.com\nSPIFFA_TUNNEL_METRICS=" + metrics + "\n")
	if !q.Left() || q.Fixed() == "" {
		t.Errorf("with url written over it Left is %t and Fixed %q", q.Left(), q.Fixed())
	}
	f.do(func() error { return q.Off(ctx) }, func() error { return q.Stop(ctx) })
	if q.Left() || tunnelRuns(f.env.Server.Home) {
		t.Error("after Off the tunnel is left")
	}
	f.wantFile(filepath.Join(f.env.Server.Home, "spiffa.env"), "SPIFFA_REMOTE=off\nSPIFFA_REMOTE_URL=https://a.example.com\nSPIFFA_TUNNEL_METRICS="+metrics+"\n")

	on()
	f.vars["SPIFFA_REMOTE"] = "quick-tunnel"
	err := errors.Join(q.Off(ctx), q.Stop(ctx))
	if want := "SPIFFA_REMOTE=quick-tunnel is set in the environment"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Off with the mode in the environment: %v, want %q", err, want)
	}
	if q.Left() || tunnelRuns(f.env.Server.Home) {
		t.Error("after that Off the tunnel is left")
	}
}
