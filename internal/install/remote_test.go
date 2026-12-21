package install

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/cloudflared"
	"github.com/spiffa/spiffa/internal/config"
)

const remoteLine = "# remote access: off, quick-tunnel, url or direct (docs/remote-access.md)\n"

// tunnelPath is the quick tunnel's unit.
func (f *fixture) tunnelPath() string {
	return f.home(".config", "systemd", "user", "spiffa-tunnel.service")
}

// wantSettings checks what spiffa.env holds.
func (f *fixture) wantSettings(text string) {
	f.t.Helper()
	f.wantFile(filepath.Join(f.env.Server.Home, config.SettingsFile), text)
}

// refuses installs, which is to fail with want before it writes anything.
func (f *fixture) refuses(opts Options, want string) {
	f.t.Helper()
	f.confined()
	before := f.snapshot()
	err := Install(context.Background(), f.env, opts)
	if err == nil || err.Error() != want {
		f.t.Errorf("install says %v\nwant %s", err, want)
	}
	after := f.snapshot()
	// the lock that has installs take turns is no item
	lock := filepath.Join(f.env.Server.Home, "install.lock")
	delete(before, lock)
	delete(after, lock)
	if !reflect.DeepEqual(after, before) {
		f.t.Error("install wrote before it refused")
	}
	f.newCalls()
}

// lastLines fails the test unless install's output ends with lines.
func (f *fixture) lastLines(lines ...string) {
	f.t.Helper()
	if want := strings.Join(lines, "\n") + "\n"; !strings.HasSuffix(f.out.String(), "\n"+want) {
		f.t.Errorf("install ends with\n%s\nwant\n%s", f.out, want)
	}
}

// offWords are install's last line with remote access off: the way on for
// someone who installs Spiffa for the first time.
func (f *fixture) offWords() string {
	page := f.env.Server.URL()
	return "Remote access is off. To review from your other devices, open " + page + "/devices and press Turn on remote access. Other ways: " + page + "/docs/remote-access"
}

// serverCalls are the programs install runs for the server's unit alone.
func serverCalls() [][]string {
	calls := unitCalls()
	calls[2] = calls[2][:len(calls[2])-1]
	return calls
}

// A first install leaves remote access off, needs no cloudflared, and
// writes no tunnel.
func TestInstallLeavesRemoteAccessOffByDefault(t *testing.T) {
	f := newFixture(t)
	f.spiffaEnv("")
	if err := os.Remove(f.cloudflared()); err != nil {
		t.Fatal(err)
	}
	f.install(Options{Agents: "none", NoWindows: true})
	f.wantSettings(remoteLine + "SPIFFA_REMOTE=off\n")
	f.wantGone(f.tunnelPath())
	f.wantCalls("install", serverCalls()...)
	f.lastLines(f.offWords())
	f.said("The server runs as the systemd user unit spiffa.service.")

	f.install(Options{Agents: "none", NoWindows: true})
	f.wantCalls("the second install", serverCalls()...)
	f.uninstall()
	f.wantSettings(remoteLine + "SPIFFA_REMOTE=off\n")
}

// --remote quick-tunnel sets up cloudflared's unit, found on the PATH; off
// takes it away again; the server, whose settings changed, is restarted each
// time, and the settings beside them stay.
func TestInstallRemoteQuickTunnelAndOff(t *testing.T) {
	f := newFixture(t)
	f.spiffaEnv("SPIFFA_ROOTS=/srv/a\n")
	opts := Options{Agents: "none", NoWindows: true}
	f.install(opts)
	f.newCalls()

	onPath := filepath.Join(f.root, "bin", "cloudflared")
	f.write(onPath, "#!/bin/sh\n", 0o755)
	restart := []string{"systemctl", "--user", "restart", "spiffa.service"}
	opts.Remote = config.RemoteQuickTunnel
	f.install(opts)
	f.wantSettings("SPIFFA_ROOTS=/srv/a\n" + remoteLine + "SPIFFA_REMOTE=quick-tunnel\n")
	f.wantFile(f.tunnelPath(), f.tunnelUnitText(onPath))
	f.wantCalls("--remote quick-tunnel", append(unitCalls(), restart)...)
	f.lastLines("Remote access: a Cloudflare quick tunnel (spiffa-tunnel.service). Its address changes whenever it restarts; spiffa status shows it.")

	opts.Remote = ""
	f.install(opts)
	f.wantCalls("the install after", unitCalls()...)

	opts.Remote = config.RemoteOff
	f.install(opts)
	f.wantSettings("SPIFFA_ROOTS=/srv/a\n" + remoteLine + "SPIFFA_REMOTE=off\n")
	f.wantGone(f.tunnelPath())
	if got := f.recorded(); slices.ContainsFunc(got, func(it string) bool { return strings.Contains(it, "tunnel") }) {
		t.Errorf("install.json still records %q", got)
	}
	f.wantCalls("--remote off", serverCalls()[0], []string{"systemctl", "--user", "disable", "--now", "spiffa-tunnel.service"},
		serverCalls()[1], serverCalls()[1], serverCalls()[2], restart)
	f.lastLines(f.offWords())
}

// A quick tunnel that has no cloudflared, and gets none, is refused with
// nothing written.
func TestInstallRemoteQuickTunnelNeedsCloudflared(t *testing.T) {
	f := newFixture(t)
	f.spiffaEnv("SPIFFA_REMOTE=off\n")
	opts := Options{Agents: "none", NoWindows: true, Remote: config.RemoteQuickTunnel}
	if err := os.Remove(f.cloudflared()); err != nil {
		t.Fatal(err)
	}
	const none = "remote access by quick tunnel needs cloudflared: spiffa install --remote quick-tunnel downloads it, or name yours with SPIFFA_CLOUDFLARED"
	f.refuses(opts, none)
	f.env.Download = func(context.Context, string, func(int64, int64)) (string, error) { return "", errors.New("no network") }
	f.refuses(opts, "no network")
	// and install alone, with the mode kept, downloads nothing
	f.spiffaEnv("SPIFFA_REMOTE=quick-tunnel\n")
	f.refuses(Options{Agents: "none", NoWindows: true}, none)
	missing := filepath.Join(f.root, "no", "cloudflared")
	f.vars["SPIFFA_CLOUDFLARED"] = missing
	f.refuses(opts, "SPIFFA_CLOUDFLARED names no program: "+missing)
}

// --remote quick-tunnel downloads Spiffa's own copy of cloudflared where
// there is no other, and not again under the tunnel that runs it.
func TestInstallRemoteDownloadsCloudflared(t *testing.T) {
	f := newFixture(t)
	f.spiffaEnv("")
	if err := os.Remove(f.cloudflared()); err != nil {
		t.Fatal(err)
	}
	own := cloudflared.Path(f.env.Server.Home)
	downloads := 0
	f.env.Download = func(_ context.Context, home string, progress func(int64, int64)) (string, error) {
		downloads++
		progress(1, 41e6)
		progress(41e6, 41e6)
		f.write(own, "#!/bin/sh\n", 0o700)
		return own, nil
	}
	opts := Options{Agents: "none", NoWindows: true, Remote: config.RemoteQuickTunnel}
	f.install(opts)
	f.said("Downloading Cloudflare's cloudflared, 41 MB, for the quick tunnel.")
	f.wantFile(f.tunnelPath(), f.tunnelUnitText(own))
	f.install(opts)
	if downloads != 1 || strings.Count(f.out.String(), "Downloading") != 1 {
		t.Errorf("%d downloads, told\n%s", downloads, f.out)
	}

	// another, once there is one, is taken from the next time it is turned on
	f.write(f.cloudflared(), "#!/bin/sh\n", 0o755)
	opts.Remote = config.RemoteOff
	f.install(opts)
	opts.Remote = config.RemoteQuickTunnel
	f.install(opts)
	f.wantFile(f.tunnelPath(), f.tunnelUnitText(f.cloudflared()))
	if downloads != 1 {
		t.Errorf("%d downloads with a cloudflared in ~/.local/bin", downloads)
	}
}

// The quick tunnel takes the cloudflared SPIFFA_CLOUDFLARED names, which
// spiffa.env keeps for the installs after, then the one on the PATH, then the
// one in ~/.local/bin. One that the tunnel runs already stays while it would
// do, as another would restart it.
func TestWhichCloudflared(t *testing.T) {
	f := newFixture(t)
	opts := Options{Agents: "none", NoWindows: true}
	f.install(opts)
	f.wantFile(f.tunnelPath(), f.tunnelUnitText(f.cloudflared()))

	onPath, named := filepath.Join(f.root, "bin", "cloudflared"), filepath.Join(f.root, "opt", "cloudflared")
	f.write(onPath, "#!/bin/sh\n", 0o755)
	f.write(named, "#!/bin/sh\n", 0o755)
	f.newCalls()
	f.install(opts)
	f.wantFile(f.tunnelPath(), f.tunnelUnitText(f.cloudflared()))
	// the server's PATH has that folder now, so it alone restarts
	f.wantCalls("another cloudflared on the PATH", append(unitCalls(), []string{"systemctl", "--user", "restart", "spiffa.service"})...)

	f.vars["SPIFFA_CLOUDFLARED"] = named
	f.install(opts)
	delete(f.vars, "SPIFFA_CLOUDFLARED")
	f.install(opts)
	f.wantFile(f.tunnelPath(), f.tunnelUnitText(named))
	f.wantSettings("SPIFFA_REMOTE=quick-tunnel\nSPIFFA_CLOUDFLARED=" + named + "\n")

	f.spiffaEnv("SPIFFA_REMOTE=quick-tunnel\n")
	f.install(opts)
	f.wantFile(f.tunnelPath(), f.tunnelUnitText(onPath))
}

// The install of this machine's present Spiffa, whose spiffa.env names the
// quick tunnel: the server's unit alone changes, and only it is restarted.
func TestInstallKeepsTheQuickTunnelSpiffaEnvNames(t *testing.T) {
	f := newFixture(t)
	read := f.over("spiffa-before-connect")
	const settings = "# mine\nSPIFFA_ROOTS=/srv/a\nSPIFFA_REMOTE=quick-tunnel\n"
	f.spiffaEnv(settings)
	before := f.snapshot()
	f.install(Options{Agents: "none", NoWindows: true})
	f.wantCalls("the update", append(unitCalls(), []string{"systemctl", "--user", "restart", "spiffa.service"})...)
	f.wantFile(f.tunnelPath(), read("spiffa-tunnel.service"))
	f.wantSettings(settings)
	var changed []string
	for path, content := range f.snapshot() {
		if before[path] != content && filepath.Base(path) != "install.lock" {
			changed = append(changed, filepath.Base(path))
		}
	}
	slices.Sort(changed)
	if want := []string{"install.json", "spiffa.service"}; !slices.Equal(changed, want) {
		t.Errorf("the update changed %q, want %q", changed, want)
	}
	if strings.Contains(f.out.String(), "Kept the quick tunnel") {
		t.Errorf("the update speaks of a migration:\n%s", f.out)
	}
}

// An earlier install's quick tunnel stays when no setting names a mode, on
// the ports it was set up with.
func TestInstallKeepsTheQuickTunnelItSetUpBefore(t *testing.T) {
	f := newFixture(t)
	read := f.over("spiffa-0.2.4")
	f.spiffaEnv("SPIFFA_ROOTS=/srv/a\n")
	opts := Options{Agents: "none", NoWindows: true}
	f.install(opts)
	f.wantSettings("SPIFFA_ROOTS=/srv/a\n" + remoteLine + "SPIFFA_REMOTE=quick-tunnel\n")
	f.wantFile(f.tunnelPath(), read("spiffa-tunnel.service"))
	f.wantCalls("the update", append(unitCalls(), []string{"systemctl", "--user", "restart", "spiffa.service"})...)
	f.said("Kept the quick tunnel an earlier install set up: SPIFFA_REMOTE=quick-tunnel is now in " + filepath.Join(f.env.Server.Home, "spiffa.env") + ".")

	other := newFixture(t)
	read = other.over("spiffa-0.2.4")
	other.spiffaEnv("")
	moved := strings.NewReplacer("127.0.0.1:20242", "127.0.0.1:20300", "127.0.0.1:7532", "127.0.0.1:7600").Replace(read("spiffa-tunnel.service"))
	other.recordFileAs(other.tunnelPath(), moved)
	other.install(opts)
	other.wantSettings(remoteLine + "SPIFFA_REMOTE=quick-tunnel\nSPIFFA_REMOTE_LISTEN=127.0.0.1:7600\nSPIFFA_TUNNEL_METRICS=http://127.0.0.1:20300\n")
	other.wantFile(other.tunnelPath(), moved)
}

// In url mode install needs the front door's address, and keeps what the
// environment gives; without --remote the mode stays.
func TestInstallRemoteURL(t *testing.T) {
	f := newFixture(t)
	f.spiffaEnv("")
	opts := Options{Agents: "none", NoWindows: true, Remote: config.RemoteURL}
	f.refuses(opts, "SPIFFA_REMOTE=url needs SPIFFA_REMOTE_URL, the https:// address of your front door, such as https://spiffa.example.com")

	f.vars["SPIFFA_REMOTE_URL"] = "https://spiffa.example.com"
	f.install(opts)
	want := remoteLine + "SPIFFA_REMOTE=url\nSPIFFA_REMOTE_URL=https://spiffa.example.com\n"
	f.wantSettings(want)
	f.wantCalls("install", serverCalls()...)
	f.lastLines("Remote access: through your front door at https://spiffa.example.com, which is to forward to 127.0.0.1:7532.")

	delete(f.vars, "SPIFFA_REMOTE_URL")
	opts.Remote = ""
	f.install(opts)
	f.wantSettings(want)
	f.wantGone(f.tunnelPath())
	f.wantCalls("the install after", serverCalls()...)
}

// The environment wins over spiffa.env as Spiffa runs, so a --remote that it
// would win over is refused.
func TestInstallRemoteAgainstTheEnvironment(t *testing.T) {
	f := newFixture(t)
	f.vars["SPIFFA_REMOTE"] = "off"
	f.refuses(Options{Agents: "none", NoWindows: true, Remote: config.RemoteQuickTunnel},
		"SPIFFA_REMOTE=off is set in the environment, which Spiffa reads before spiffa.env: take it away, or give --remote off")
}

// Direct mode needs an address, and install names this machine's.
func TestInstallRemoteDirect(t *testing.T) {
	f := newFixture(t)
	f.spiffaEnv("")
	f.env.Addresses = func() []string { return []string{"192.0.2.20", "198.51.100.5"} }
	opts := Options{Agents: "none", NoWindows: true, Remote: config.RemoteDirect}
	f.refuses(opts, "spiffa install --remote direct needs SPIFFA_REMOTE_LISTEN, the address and port other devices reach: give it in "+
		filepath.Join(f.env.Server.Home, "spiffa.env")+" or the environment, such as SPIFFA_REMOTE_LISTEN=<LAN address>:7533 (this machine's addresses: 192.0.2.20, 198.51.100.5)")

	f.vars["SPIFFA_REMOTE_LISTEN"] = "192.0.2.20:7533"
	f.env.WSLNAT = func(context.Context) bool { return true }
	f.install(opts)
	f.wantSettings(remoteLine + "SPIFFA_REMOTE=direct\nSPIFFA_REMOTE_LISTEN=192.0.2.20:7533\n")
	f.lastLines("Remote access: directly at https://192.0.2.20:7533 on 192.0.2.20:7533; spiffa status shows its certificate.",
		"With no SPIFFA_REMOTE_CERT and SPIFFA_REMOTE_KEY it uses a self-signed certificate: safe on your own network only.",
		"In WSL's NAT networking other devices cannot reach 192.0.2.20:7533: see "+f.env.Server.URL()+"/docs/remote-access#wsl-2")
}

// The private addresses come first, and those that reach no other machine
// are left out.
func TestReachableAddresses(t *testing.T) {
	var ips []net.IP
	for _, ip := range []string{"127.0.0.1", "203.0.113.7", "10.0.0.5", "fe80::1", "::1"} { // leak-scan: allow private-ip
		ips = append(ips, net.ParseIP(ip))
	}
	if got, want := reachable(ips), []string{"10.0.0.5", "203.0.113.7"}; !slices.Equal(got, want) { // leak-scan: allow private-ip
		t.Errorf("reachable = %q, want %q", got, want)
	}
}

// A turn of remote access that systemd refused half-way is finished by the
// next install: the server still restarts, and the tunnel's unit still goes.
func TestAFailedTurnOfRemoteAccessIsMended(t *testing.T) {
	restart := []string{"systemctl", "--user", "restart", "spiffa.service"}
	for _, verb := range []string{"disable", "daemon-reload", "enable", "restart"} {
		t.Run("off and a failed "+verb, func(t *testing.T) {
			f := newFixture(t)
			opts := Options{Agents: "none", NoWindows: true}
			f.install(opts)
			opts.Remote = config.RemoteOff
			t.Setenv("SPIFFA_FAKE_SYSTEMCTL_FAILS", verb)
			f.failing(opts)
			opts.Remote = ""
			f.failing(opts)
			t.Setenv("SPIFFA_FAKE_SYSTEMCTL_FAILS", "")
			f.install(opts)
			f.wantGone(f.tunnelPath())
			if calls := f.newCalls(); !slices.ContainsFunc(calls, func(c []string) bool { return slices.Equal(c, restart) }) {
				t.Errorf("the next install ran\n%s\nwant the server restarted", callLines(calls))
			}
			f.install(opts)
			f.wantCalls("the install after", serverCalls()...)
		})
	}
}

// Where no service runs the server, one that runs with other settings of
// remote access is stopped, so that the next command starts it with these.
func TestInstallStopsAnOutdatedServer(t *testing.T) {
	f := newFixture(t)
	var asked []string
	running := config.RemoteOff
	f.env.StopOutdated = func(_ context.Context, r config.Remote, changed bool) (bool, error) {
		asked = append(asked, fmt.Sprint(r.Mode, changed))
		stopped := changed || running != r.Mode
		running = r.Mode
		return stopped, nil
	}
	f.spiffaEnv("")
	opts := Options{Agents: "none", NoService: true, Remote: config.RemoteQuickTunnel}
	f.install(opts)
	f.said("Stopped the server, which ran with other settings of remote access.")
	f.lastLines("Remote access: a Cloudflare quick tunnel (which Spiffa's server runs). Its address changes whenever it restarts; spiffa status shows it.")
	f.out.Reset()
	f.install(opts)
	if strings.Contains(f.out.String(), "Stopped") {
		t.Errorf("the second install says\n%s", f.out)
	}
	if want := []string{"quick-tunneltrue", "quick-tunnelfalse"}; !slices.Equal(asked, want) {
		t.Errorf("asked to stop an outdated server %q, want %q", asked, want)
	}
}
