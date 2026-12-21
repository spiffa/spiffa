package cli

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/remote"
	"github.com/spiffa/spiffa/internal/testenv"
)

// offWords are why there is no remote access while it is off.
const offWords = "remote access is off (the owner turns it on in Devices, or with spiffa remote quick-tunnel)"

// spiffa status tells how remote access is: its address and mode, whose
// certificate direct mode serves, or why it is off or down and what to do.
func TestStatusSaysTheRemoteMode(t *testing.T) {
	t.Parallel()
	cert, key := filepath.Join(t.TempDir(), "cert.pem"), filepath.Join(t.TempDir(), "key.pem")
	for _, c := range []struct {
		name     string
		settings []string
		setUp    func(t *testing.T, e *env)
		want     string
	}{
		{"off", []string{"SPIFFA_REMOTE=off"}, nil, "remote: off (the owner turns it on in Devices, or with spiffa remote quick-tunnel)\n"},
		{"url", []string{"SPIFFA_REMOTE=url", "SPIFFA_REMOTE_URL=https://spiffa.example.test"}, nil,
			"remote: https://spiffa.example.test (url: your front door forwards to <listen>)\n"},
		{"direct, self-signed", []string{"SPIFFA_REMOTE=direct"}, nil,
			"remote: https://<listen> (direct on <listen>, self-signed: safe on your own network only)\ncertificate: SHA-256 <fingerprint>\n"},
		// another home's self-signed certificate, as the user's files
		{"direct, files", []string{"SPIFFA_REMOTE=direct", "SPIFFA_REMOTE_CERT=" + cert, "SPIFFA_REMOTE_KEY=" + key}, func(t *testing.T, _ *env) {
			own := newEnv(t).with("SPIFFA_REMOTE=direct")
			own.ok("list")
			for name, path := range map[string]string{"self-signed.crt": cert, "self-signed.key": key} {
				data, err := os.ReadFile(filepath.Join(own.home, remote.Dir, name))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}, "remote: https://<listen> (direct on <listen>, your certificate until <until>)\n"},
		{"direct on every address", []string{"SPIFFA_REMOTE=direct", "SPIFFA_REMOTE_URL=https://spiffa.example.test", "SPIFFA_REMOTE_LISTEN=0.0.0.0:<port>"}, nil,
			"remote: https://spiffa.example.test (direct on 0.0.0.0:<port>, self-signed: safe on your own network only)\ncertificate: SHA-256 <fingerprint>\n" +
				"warning: the remote listener answers on 0.0.0.0:<port>, which other networks may reach; only pairing keeps them out (<url>/docs/remote-access)\n"},
		{"quick tunnel down, cloudflared run by hand", nil, nil,
			"remote: down: the quick tunnel is not running or restarting (start cloudflared: cloudflared tunnel --no-autoupdate --metrics 127.0.0.1:9 --url http://<listen>); see <log>\n"},
		{"quick tunnel down, install's unit", nil, func(t *testing.T, e *env) {
			unit := `{"items":[{"kind":"systemd-unit","path":"/h/.config/systemd/user/spiffa-tunnel.service","content":""}]}`
			if err := os.MkdirAll(e.home, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(e.home, "install.json"), []byte(unit), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "remote: down: the quick tunnel is not running or restarting (start it with systemctl --user start spiffa-tunnel); see <log>\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if slices.ContainsFunc(c.settings, func(s string) bool { return strings.Contains(s, "=0.0.0.0:") }) {
				testenv.SkipOnWindows(t, "its firewall asks the user about a program that listens on every address, and keeps a rule for it")
			}
			e := newEnv(t)
			port := strconv.Itoa(e.tunnelPort)
			for _, s := range c.settings {
				e = e.with(strings.ReplaceAll(s, "<port>", port))
			}
			if c.setUp != nil {
				c.setUp(t, e)
			}
			e.ok("list")
			h := e.health()
			if h == nil {
				t.Fatal("no server")
			}
			log := filepath.Join(e.home, "server.log")
			var fingerprint, until string
			if h.Remote.Certificate != nil {
				fingerprint, until = h.Remote.Certificate.Fingerprint, h.Remote.Certificate.NotAfter[:len("2027-03-01")]
			}
			want := "\nlog: " + log + "\n" + strings.NewReplacer("<listen>", "127.0.0.1:"+port, "<port>", port, "<log>", log, "<url>", "http://127.0.0.1:"+strconv.Itoa(e.port),
				"<fingerprint>", fingerprint, "<until>", until).Replace(c.want)
			if out := e.ok("status"); !strings.HasSuffix(out, want) {
				t.Errorf("status %q, want it to end %q", out, want)
			}
			if strings.Contains(c.want, "<fingerprint>") && len(fingerprint) != 95 {
				t.Errorf("the fingerprint %q", fingerprint)
			}
		})
	}
}

// An expired certificate of the user's is served on, and every browser
// refuses or warns about it: status says that it expired, and when, and
// health tells it.
func TestStatusSaysTheCertificateExpired(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"spiffa.example.test"},
		NotBefore: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), NotAfter: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &private.PublicKey, private)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	for path, block := range map[string]*pem.Block{cert: {Type: "CERTIFICATE", Bytes: der}, key: {Type: "PRIVATE KEY", Bytes: keyDER}} {
		if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	e := newEnv(t).with("SPIFFA_REMOTE=direct", "SPIFFA_REMOTE_CERT="+cert, "SPIFFA_REMOTE_KEY="+key)
	e.ok("list")
	listen := "127.0.0.1:" + strconv.Itoa(e.tunnelPort)
	if out, want := e.ok("status"), "\nremote: https://"+listen+" (direct on "+listen+", your certificate expired 2026-03-01)\n"; !strings.HasSuffix(out, want) {
		t.Errorf("status %q, want it to end %q", out, want)
	}
	if h := e.health(); h == nil || h.Remote.Certificate == nil || !h.Remote.Certificate.Expired {
		t.Errorf("health %+v, want the certificate expired", h)
	}
}

// In WSL's NAT networking no other device reaches a listener in it, so
// status says so of direct mode, unless WSL mirrors Windows' networking. A
// quick tunnel goes out from WSL, and needs nothing of it.
func TestStatusNotesWSLNetworking(t *testing.T) {
	t.Parallel()
	testenv.SkipOnWindows(t, "WSL's wslinfo is a Linux program, faked with a POSIX shell script")
	for _, c := range []struct {
		mode, networking string
		note             bool
	}{
		{"direct", "nat", true},
		{"direct", "mirrored", false},
		{"quick-tunnel", "nat", false},
	} {
		e := newEnv(t).with("SPIFFA_REMOTE="+c.mode, "WSL_DISTRO_NAME=Test")
		script := "#!/bin/sh\n[ \"$*\" = --networking-mode ] && echo " + c.networking + "\n"
		if err := os.WriteFile(filepath.Join(e.bin, "wslinfo"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		e.ok("list")
		note := "\nnote: in WSL's NAT networking other devices cannot reach 127.0.0.1:" + strconv.Itoa(e.tunnelPort) + "; see http://127.0.0.1:" + strconv.Itoa(e.port) + "/docs/remote-access#wsl-2\n"
		if out := e.ok("status"); strings.HasSuffix(out, note) != c.note || strings.Contains(out, "note:") != c.note {
			t.Errorf("status in %s mode with %s networking: %q, want the note %t", c.mode, c.networking, out, c.note)
		}
	}
}

// With remote access off, pair and url say so and how to turn it on.
func TestOffSaysWhyThereIsNoRemoteAccess(t *testing.T) {
	t.Parallel()
	e := newEnv(t).with("SPIFFA_REMOTE=off")
	if got, want := e.fails("pair", "--owner"), "spiffa: "+offWords+"\n"; got != want {
		t.Errorf("pair: %q, want %q", got, want)
	}
	if got, want := e.ok("url"), "Local: "+e.url()+"/projects\nRemote: "+offWords+"\n"; got != want {
		t.Errorf("url: %q, want %q", got, want)
	}
	var l api.LinkAnswer
	out := e.ok("url", "--json")
	if err := json.Unmarshal([]byte(out), &l); err != nil || l.State != "off" || l.Why != offWords || l.Remote != "" {
		t.Errorf("url --json: %s (%v), want state off and why", out, err)
	}
}

// spiffa install --remote is the owner's alone; it keeps the mode in
// spiffa.env, and a server that no service runs and that has the mode before
// makes way for one with the new.
func TestInstallRemote(t *testing.T) {
	testenv.SkipOnWindows(t, "Windows' programs are found by no PATH, so none can stand in for them")
	t.Parallel()
	home := t.TempDir()
	e := newEnv(t)
	// a cloudflared that ends at once
	cloudflared := filepath.Join(e.bin, "cloudflared")
	if err := os.WriteFile(cloudflared, []byte("#!/bin/sh\necho no tunnel\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	e = e.with("SPIFFA_REMOTE=", "HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "SPIFFA_CLOUDFLARED="+cloudflared)
	install := func(mode string, more ...string) []string {
		return append([]string{"install", "--no-service", "--agents", "none", "--remote", mode}, more...)
	}
	if got, want := e.fails(install("lan", "--owner")...), "spiffa: --remote is off, quick-tunnel, url or direct, not lan\n"; got != want {
		t.Errorf("--remote lan: %q, want %q", got, want)
	}
	if got := e.fails(install("quick-tunnel")...); !strings.HasPrefix(got, "spiffa: install is the owner's, and spiffa runs without a terminal here") {
		t.Errorf("--remote without a terminal: %q", got)
	}
	if got, want := e.with("SPIFFA_AGENT=codex").fails(install("quick-tunnel")...),
		"spiffa: remote access is the owner's to turn on or off: run spiffa remote in your own terminal, or use Devices\n"; got != want {
		t.Errorf("--remote of an agent's: %q, want %q", got, want)
	}
	settings := filepath.Join(e.home, "spiffa.env")
	if _, err := os.Stat(settings); !os.IsNotExist(err) {
		t.Errorf("a refused --remote wrote spiffa.env: %v", err)
	}

	e.ok("list")
	if h := e.health(); h == nil || h.Remote.Mode != "off" {
		t.Fatalf("health %+v, want remote access off", h)
	}
	if out := e.ok(install("quick-tunnel", "--owner")...); !strings.Contains(out, "Stopped the server, which ran with other settings of remote access.") {
		t.Errorf("--remote quick-tunnel says:\n%s", out)
	}
	if data, err := os.ReadFile(settings); err != nil || !strings.Contains(string(data), "\nSPIFFA_REMOTE=quick-tunnel\n") {
		t.Errorf("spiffa.env holds %q, %v", data, err)
	}
	e.ok("list")
	if h := e.health(); h == nil || h.Remote.Mode != "quick-tunnel" {
		t.Errorf("health %+v, want the quick tunnel", h)
	}
	// the server runs the tunnel, as no service does
	log := filepath.Join(e.home, "tunnel.log")
	for until := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if data, _ := os.ReadFile(log); string(data) == "no tunnel\n" {
			break
		}
		if time.Now().After(until) {
			t.Fatal("the server started no cloudflared")
		}
	}
	if out, want := e.ok("status"), "(Spiffa's server starts it again by itself; "+log+" says why it ended)"; !strings.Contains(out, want) {
		t.Errorf("status says\n%s\nwant %q", out, want)
	}
}

// The settings of remote access in the environment do for install what
// --remote does, and for a server what spiffa.env does: so they are the
// owner's too. An agent's install is refused, the owner's asks as --remote
// does, and a server an agent starts goes by spiffa.env alone. What that
// holds already is the owner's word.
func TestRemoteSettingsInTheEnvironmentAreTheOwners(t *testing.T) {
	testenv.SkipOnWindows(t, "Windows' programs are found by no PATH, so none can stand in for them")
	t.Parallel()
	home := t.TempDir()
	plain := newEnv(t).with("HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "SPIFFA_REMOTE=", "SPIFFA_REMOTE_LISTEN=", "SPIFFA_TUNNEL_METRICS=", "SPIFFA_CLOUDFLARED=")
	settings := filepath.Join(plain.home, "spiffa.env")
	// what the owner's file holds, which no test has the environment repeat
	const holds = "SPIFFA_TUNNEL_METRICS=http://127.0.0.1:9\nSPIFFA_CLOUDFLARED=/no/cloudflared\n"
	write := func(text string) {
		if err := os.MkdirAll(plain.home, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(settings, []byte(holds+"SPIFFA_REMOTE_LISTEN=127.0.0.1:"+strconv.Itoa(plain.tunnelPort)+"\n"+text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("")
	before, _ := os.ReadFile(settings)
	install := []string{"install", "--no-service", "--agents", "none"}
	// and so is which folders agents may publish from
	for _, vars := range [][]string{{"SPIFFA_REMOTE=url", "SPIFFA_REMOTE_URL=https://spiffa.example.com"}, {"SPIFFA_REMOTE_LISTEN=127.0.0.2:" + strconv.Itoa(plain.tunnelPort)},
		{"SPIFFA_CLOUDFLARED=/bin/sh"}, {"SPIFFA_ROOTS=/srv"}} {
		e := plain.with(vars...)
		name, _, _ := strings.Cut(vars[0], "=")
		if got, want := e.with("SPIFFA_AGENT=codex").fails(install...), "spiffa: "+name+" is set in the environment, and "+map[bool]string{true: "which folders every agent may publish from", false: "how other devices reach Spiffa"}[name == "SPIFFA_ROOTS"]+" is the owner's to say"; !strings.HasPrefix(got, want) {
			t.Errorf("an agent's install with %s: %q, want %q", vars[0], got, want)
		}
		if got := e.fails(install...); !strings.HasPrefix(got, "spiffa: install is the owner's, and spiffa runs without a terminal here") {
			t.Errorf("install with %s without a terminal: %q", vars[0], got)
		}
		if now, _ := os.ReadFile(settings); string(now) != string(before) {
			t.Fatalf("a refused install with %s wrote spiffa.env: %s", vars[0], now)
		}
	}

	e := plain.with("SPIFFA_REMOTE=url", "SPIFFA_REMOTE_URL=https://spiffa.example.com", "SPIFFA_REMOTE_LISTEN=127.0.0.1:"+strconv.Itoa(plain.tunnelPort))
	e.with("SPIFFA_AGENT=codex").ok("list")
	if h := e.health(); h == nil || h.Remote.Mode != "off" || h.Remote.Listening {
		t.Errorf("health of a server an agent started: %+v, want remote access off", h)
	}
	e.ok("stop")
	folder := t.TempDir()
	picture := filepath.Join(folder, "a.txt")
	if err := os.WriteFile(picture, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	agent := plain.with("SPIFFA_AGENT=codex", "SPIFFA_ROOTS="+folder)
	if got := agent.fails("publish", "note", "--kind", "text", "--file", "text="+picture); !strings.Contains(got, folder) {
		t.Errorf("an agent whose own SPIFFA_ROOTS has the folder publishes from it: %q", got)
	}
	if log, _ := os.ReadFile(filepath.Join(plain.home, "server.log")); !strings.Contains(string(log), "codex started this server: what its environment says of ") || !strings.Contains(string(log), "SPIFFA_ROOTS") {
		t.Errorf("the server's log does not name what it left out:\n%s", log)
	}
	plain.ok("stop")

	write("SPIFFA_REMOTE=url\nSPIFFA_REMOTE_URL=https://spiffa.example.com\n")
	e.with("SPIFFA_AGENT=codex").ok(install...)
	e.with("SPIFFA_AGENT=codex").ok("list")
	if h := e.health(); h == nil || h.Remote.Mode != "url" || !h.Remote.Listening {
		t.Errorf("health %+v, want the mode spiffa.env has", h)
	}
}

// fakeCloudflared is a quick tunnel that leads nowhere: cloudflared's metrics
// server, on --metrics, until it is told to end. With a file .fails beside it
// Cloudflare refuses it.
func fakeCloudflared(args []string) int {
	if _, err := os.Stat(os.Args[0] + ".fails"); err == nil {
		fmt.Fprintln(os.Stderr, "quick tunnel provisioning failed with status 429")
		return 1
	}
	i := slices.Index(args, "--metrics")
	if i < 0 || i+1 == len(args) {
		return 2
	}
	_ = http.ListenAndServe(args[i+1], http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pid" { // a test's own question
			fmt.Fprint(w, os.Getpid())
			return
		}
		fmt.Fprint(w, `{"hostname":"fake-tunnel.example.com"}`)
	}))
	return 1
}

// spiffa pair, with remote access off, says in the owner's terminal what
// turning it on means and asks; yes turns it on, and the code follows. spiffa
// remote says how it is, and turns it on and off by name, for the owner
// alone.
func TestPairAndRemoteTurnRemoteAccessOn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	metrics := "127.0.0.1:" + strconv.Itoa(freePort(t))
	program := testenv.FakeProgram(t, e.bin, "cloudflared")
	e = e.with("SPIFFA_REMOTE=", "SPIFFA_TUNNEL_METRICS=http://"+metrics, "SPIFFA_CLOUDFLARED="+program)
	// a failure leaves no tunnel running
	t.Cleanup(func() { _, _, _ = e.run("remote", "off", "--owner") })
	running := func() bool {
		c, err := net.DialTimeout("tcp", metrics, time.Second)
		if err == nil {
			c.Close()
		}
		return err == nil
	}
	const off = "remote: off (the owner turns it on in Devices, or with spiffa remote quick-tunnel)\n"
	if got := e.ok("remote"); got != off {
		t.Errorf("remote: %q, want %q", got, off)
	}
	for _, args := range [][]string{{"remote", "quick-tunnel"}, {"remote", "off"}} {
		if got := e.with("SPIFFA_AGENT=codex").fails(args...); got != "spiffa: remote access is the owner's to turn on or off: run spiffa remote in your own terminal, or use Devices\n" {
			t.Errorf("%q of an agent's: %q", args, got)
		}
		if got := e.fails(args...); !strings.HasPrefix(got, "spiffa: remote is the owner's, and spiffa runs without a terminal here") {
			t.Errorf("%q without a terminal: %q", args, got)
		}
	}
	for args, want := range map[string]string{
		"url": "spiffa: url has settings of its own: spiffa install --remote url sets it up\n",
		"lan": "spiffa: usage: spiffa remote [quick-tunnel|off]\n",
	} {
		if got := e.fails("remote", args, "--owner"); got != want {
			t.Errorf("remote %s: %q, want %q", args, got, want)
		}
	}

	// what failed, in plain words, and then the technical line
	fails := program + ".fails"
	if err := os.WriteFile(fails, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, want := e.fails("remote", "quick-tunnel", "--owner"), "spiffa: remote access was not turned on: Cloudflare is giving out no new addresses right now. Try again in a few minutes.\n"+
		"  cloudflared: quick tunnel provisioning failed with status 429\n"; got != want {
		t.Errorf("remote quick-tunnel that is refused: %q, want %q", got, want)
	}
	if err := os.Remove(fails); err != nil {
		t.Fatal(err)
	}

	terminal := func(answer string) *env {
		on := *e.with("SPIFFA_TEST_TERMINAL=1")
		on.stdin = answer
		return &on
	}
	const asks = "Remote access is off. This opens an address on the internet through Cloudflare, and lets in only devices you pair, which can do nearly everything you can. Cloudflare can read the traffic.\nTurn it on? [y/N] "
	if got := terminal("\n").ok("pair"); got != asks || running() {
		t.Errorf("pair, answered with nothing: %q, and a tunnel %v; want %q alone", got, running(), asks)
	}
	got := terminal("y\n").ok("pair")
	if !strings.HasPrefix(got, asks) || !strings.Contains(got, "https://fake-tunnel.example.com/pair#") || !strings.Contains(got, "Open the link on a device of yours by ") {
		t.Errorf("pair, answered y: %q", got)
	}
	if got, want := e.ok("remote"), "remote: https://fake-tunnel.example.com (quick tunnel)\n"; got != want {
		t.Errorf("remote: %q, want %q", got, want)
	}
	if got := e.ok("remote", "quick-tunnel", "--owner"); got != "remote access is on already\n" {
		t.Errorf("remote quick-tunnel again: %q", got)
	}
	// a server that makes way for another leaves the tunnel to it, and one
	// that is stopped for good ends it; the next server starts another
	e.with("SPIFFA_TEST_VERSION=1.0.1").ok("list")
	if h := e.health(); !running() || h == nil || h.Remote.Mode != "quick-tunnel" || !h.Remote.Listening {
		t.Errorf("after a restart a tunnel runs %v, and health is %+v", running(), h)
	}
	e.with("SPIFFA_TEST_VERSION=1.0.1").ok("list")
	if got, want := e.with("SPIFFA_TEST_VERSION=1.0.1").ok("stop"), "stopped\nstopped the quick tunnel: the next one has a new address, where each device pairs again\n"; got != want || running() {
		t.Errorf("stop: %q, want %q; a tunnel runs %v", got, want, running())
	}
	e.ok("list")
	for until := time.Now().Add(10 * time.Second); !running(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("the next server starts no tunnel")
		}
	}

	if got, want := terminal("n\n").ok("remote", "off"), "Paired devices are cut off at once. They pair again once remote access is back on, as its address is a new one then.\nTurn remote access off? [y/N] "; got != want || !running() {
		t.Errorf("remote off, answered n: %q, want %q and the tunnel on", got, want)
	}
	if got := e.ok("remote", "off", "--owner"); got != "remote access is off\n" || running() {
		t.Errorf("remote off: %q, and a tunnel %v", got, running())
	}
	if got := e.ok("remote"); got != off {
		t.Errorf("remote: %q, want %q", got, off)
	}
	if got := e.ok("remote", "quick-tunnel", "--owner"); !strings.HasSuffix(got, "remote: https://fake-tunnel.example.com (quick tunnel)\nspiffa pair pairs a device\n") {
		t.Errorf("remote quick-tunnel: %q", got)
	}
	e.ok("remote", "off", "--owner")
}
