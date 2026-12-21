package cli

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/cloudflared"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/filelock"
	"github.com/spiffa/spiffa/internal/testenv"
	"github.com/spiffa/spiffa/internal/tunnel"
)

// A download that failed names the way round: one's own cloudflared, and the
// page of the documentation that the server has.
func TestNotTurnedOn(t *testing.T) {
	c := &command{cfg: config.Config{Host: "127.0.0.1", Port: 7531}}
	got := c.notTurnedOn(api.RemoteAccess{Why: "This network does not let Spiffa download Cloudflare's program.", Detail: "github.com cannot be reached", Help: tunnel.HelpDownload}).Error()
	want := "remote access was not turned on: This network does not let Spiffa download Cloudflare's program.\n" +
		"  github.com cannot be reached\n" +
		"  you can also " + cloudflared.YourOwn + "\n" +
		"  more: http://127.0.0.1:7531/docs/remote-access#when-the-download-is-blocked"
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// What a program on the other side said cannot act on the terminal it is
// printed on.
func TestToldHasNoControlCharacters(t *testing.T) {
	c := &command{}
	got := c.told("remote access was not turned on: \x1b[2Jno", api.RemoteAccess{Detail: "cloudflared: \x1b]0;mine\x07line\none\x9b"}).Error()
	if want := "remote access was not turned on: [2Jno\n  cloudflared: ]0;mineline one"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// What the CLI says after an Off is what the server has, never what was
// asked for.
func TestNotOff(t *testing.T) {
	c := &command{}
	for want, a := range map[string]api.RemoteAccess{
		"": {Mode: "off", Why: "Spiffa stopped before it was done."},
		"remote access is still on: quick-tunnel":                                      {Mode: "quick-tunnel"},
		"It may still run. spiffa remote off tries again.\n  stopping cloudflared: no": {Mode: "off", Unfinished: true, Why: "It may still run.", Detail: "stopping cloudflared: no"},
	} {
		got := ""
		if err := c.notOff(a); err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("%+v: %q, want %q", a, got, want)
		}
	}
}

// A line of spiffa.env that Spiffa does not read keeps spiffa remote off and
// spiffa stop from nothing: they say what is wrong and where, and leave the
// other lines as they are. Every other command still refuses the file.
func TestOffAndStopWithALineThatDoesNotRead(t *testing.T) {
	t.Parallel()
	base := newEnv(t)
	metrics := "127.0.0.1:" + strconv.Itoa(freePort(t))
	e := base.with("SPIFFA_REMOTE=", "SPIFFA_TUNNEL_METRICS=http://"+metrics, "SPIFFA_CLOUDFLARED="+testenv.FakeProgram(t, base.bin, "cloudflared"))
	path := filepath.Join(e.home, "spiffa.env")
	running := func() bool {
		c, err := net.DialTimeout("tcp", metrics, time.Second)
		if err == nil {
			c.Close()
		}
		return err == nil
	}
	line := 0 // of the one that does not read
	on := func() {
		t.Helper()
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		e.ok("remote", "quick-tunnel", "--owner")
		data, err := os.ReadFile(path)
		line = strings.Count(string(data), "\n") + 1
		if err == nil {
			err = os.WriteFile(path, append(data, "ROOTS=/srv\n"...), 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	off := func(out, errOut string, code int, want string) {
		t.Helper()
		if code != 0 || out != want || !strings.Contains(errOut, path+" line "+strconv.Itoa(line)+": ") || strings.Count(errOut, "\n") > 2 {
			t.Errorf("exit %d, %q, %q; want 0, %q and the line named", code, out, errOut, want)
		}
		if running() {
			t.Error("the tunnel runs on")
		}
	}
	t.Cleanup(func() { _ = os.Remove(path); _, _, _ = e.run("remote", "off", "--owner") })

	on()
	out, errOut, code := e.run("remote", "off", "--owner")
	off(out, errOut, code, "remote access is off\n")
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "\nSPIFFA_REMOTE=off\n") || !strings.HasSuffix(string(data), "\nROOTS=/srv\n") {
		t.Errorf("spiffa.env holds %q", data)
	}
	if h := e.health(); h == nil || h.Remote.Mode != "off" || h.Remote.Listening {
		t.Errorf("health %+v, want remote access off", h)
	}
	if got := e.fails("list"); !strings.Contains(got, path+" line "+strconv.Itoa(line)+": ") {
		t.Errorf("list: %q, want it to refuse the file", got)
	}
	out, errOut, code = e.run("stop")
	off(out, errOut, code, "stopped\n")

	on()
	out, errOut, code = e.run("stop")
	off(out, errOut, code, "stopped\nstopped the quick tunnel: the next one has a new address, where each device pairs again\n")
	// no server runs, and none can start with the file as it is
	out, errOut, code = e.run("remote", "off", "--owner")
	off(out, errOut, code, "remote access is off\n")
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "\nSPIFFA_REMOTE=off\n") || !strings.HasSuffix(string(data), "\nROOTS=/srv\n") {
		t.Errorf("with no server spiffa.env holds %q", data)
	}
}

// startsHeld has a command start a server that waits for the home, which the
// test holds as a server that still ends does: it starts until letGo.
func (e *env) startsHeld() (letGo func()) {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(e.t.Context(), 15*time.Second)
	defer cancel()
	letGo, err := filelock.Lock(ctx, filepath.Join(e.home, "lock"))
	if err != nil {
		e.t.Fatal(err)
	}
	cmd := e.command("list")
	if err := cmd.Start(); err != nil {
		letGo()
		e.t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { _ = cmd.Wait(); close(ended) }()
	e.t.Cleanup(func() { letGo(); <-ended })
	derivetest.Eventually(e.t, "a server that starts", func() bool {
		h := e.startingHealth()
		return h != nil && h.Starting
	})
	return letGo
}

// Remote access that the server before this one turned off, or began to,
// after this one read its settings is off: the remote listener opens by what
// they say once the home is this server's.
func TestAServerThatStartsGoesByTheSettingsAsTheyAreThen(t *testing.T) {
	t.Parallel()
	for name, off := range map[string]struct{ file, text string }{
		"turned off": {"spiffa.env", "SPIFFA_REMOTE=off\n"},
		"cut short":  {"remote-turning", "off"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t).with("SPIFFA_REMOTE=")
			if err := os.MkdirAll(e.home, 0o700); err != nil {
				t.Fatal(err)
			}
			write := func(file, text string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(e.home, file), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			write("spiffa.env", "SPIFFA_REMOTE=quick-tunnel\n")
			letGo := e.startsHeld()
			write(off.file, off.text)
			letGo()
			e.ok("list")
			log, err := os.ReadFile(filepath.Join(e.home, "server.log"))
			if err != nil || !strings.Contains(string(log), "Spiffa listening on "+e.url()+"; remote access is off\n") {
				t.Errorf("the server's first words are not that remote access is off: %v\n%s", err, log)
			}
			if h := e.health(); h == nil || h.Remote.Mode != "off" || h.Remote.Listening {
				t.Errorf("health %+v, want remote access off", h)
			}
		})
	}
}

// spiffa remote off with a line that does not read, while a server starts:
// that one may be ready yet, or end for the line, and off is off either way.
func TestOffWithALineThatDoesNotReadWhileAServerStarts(t *testing.T) {
	t.Parallel()
	e := newEnv(t).with("SPIFFA_REMOTE=")
	if err := os.MkdirAll(e.home, 0o700); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(e.home, "spiffa.env")
	if err := os.WriteFile(settings, []byte("SPIFFA_REMOTE=quick-tunnel\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	letGo := e.startsHeld()
	if err := os.WriteFile(settings, []byte("SPIFFA_REMOTE=quick-tunnel\nROOTS=/srv\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(time.Second, letGo)
	if out, errOut, code := e.run("remote", "off", "--owner"); code != 0 || out != "remote access is off\n" || !strings.Contains(errOut, settings+" line 2: ") {
		t.Errorf("remote off: exit %d, %q, %q", code, out, errOut)
	}
	if data, _ := os.ReadFile(settings); string(data) != "SPIFFA_REMOTE=off\nROOTS=/srv\n" {
		t.Errorf("spiffa.env holds %q", data)
	}
}

// spiffa stop ends the quick tunnel beside a server that is starting as well:
// the one a server left that was killed. It waits for the home first, as the
// server whose home it was may still start a tunnel.
func TestStopOfAServerThatStartsEndsTheTunnel(t *testing.T) {
	t.Parallel()
	base := newEnv(t)
	metrics := "127.0.0.1:" + strconv.Itoa(freePort(t))
	e := base.with("SPIFFA_REMOTE=", "SPIFFA_TUNNEL_METRICS=http://"+metrics, "SPIFFA_CLOUDFLARED="+testenv.FakeProgram(t, base.bin, "cloudflared"))
	running := func() bool {
		c, err := net.DialTimeout("tcp", metrics, time.Second)
		if err == nil {
			c.Close()
		}
		return err == nil
	}
	t.Cleanup(func() { _, _, _ = e.run("remote", "off", "--owner") })
	e.ok("remote", "quick-tunnel", "--owner")
	h := e.health()
	if h == nil || !running() {
		t.Fatalf("remote access is not on: %+v, the tunnel runs %t", h, running())
	}
	server, err := os.FindProcess(h.PID)
	if err == nil {
		err = server.Kill()
	}
	if err != nil {
		t.Fatal(err)
	}
	derivetest.Eventually(t, "the server to end", func() bool { return e.startingHealth() == nil })
	letGo := e.startsHeld()
	if !running() {
		t.Fatal("the tunnel ended with its server")
	}
	type said struct {
		out, errOut string
		code        int
		err         error
	}
	stopped := make(chan said, 1)
	go func() {
		var s said
		s.out, s.errOut, s.code, s.err = e.runOnce("stop")
		stopped <- s
	}()
	derivetest.Eventually(t, "the starting server to end", func() bool { return e.startingHealth() == nil })
	select {
	case s := <-stopped:
		t.Fatalf("stop did not wait for the home: %+v", s)
	case <-time.After(500 * time.Millisecond):
	}
	letGo()
	s := <-stopped
	if want := "stopped\nstopped the quick tunnel: the next one has a new address, where each device pairs again\n"; s.err != nil || s.code != 0 || s.out != want {
		t.Errorf("stop: %+v, want %q", s, want)
	}
	if running() {
		t.Error("the tunnel runs on")
	}
}

// An update stops the server alone: the quick tunnel runs on, and with it the
// address that the owner's devices are paired at, and the new version's server
// goes on with it.
func TestAnUpdateKeepsTheTunnel(t *testing.T) {
	t.Parallel()
	base := newEnv(t)
	home := t.TempDir()
	metrics := "127.0.0.1:" + strconv.Itoa(freePort(t))
	e := base.with("HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "SPIFFA_NODE="+filepath.Join(home, "no-node"),
		"SPIFFA_REMOTE=", "SPIFFA_TUNNEL_METRICS=http://"+metrics, "SPIFFA_CLOUDFLARED="+testenv.FakeProgram(t, base.bin, "cloudflared"))
	tunnel := func() string {
		res, err := http.Get("http://" + metrics + "/pid")
		if err != nil {
			return ""
		}
		defer res.Body.Close()
		pid, _ := io.ReadAll(res.Body)
		return string(pid)
	}
	t.Cleanup(func() { _, _, _ = e.run("remote", "off", "--owner") })
	e.ok("start")
	if out := e.ok("stop", "--keep-tunnel"); out != "stopped\n" {
		t.Errorf("stop --keep-tunnel with no tunnel: %q", out)
	}
	e.ok("remote", "quick-tunnel", "--owner")
	before := tunnel()
	if before == "" {
		t.Fatal("the tunnel does not run")
	}
	if out, want := e.ok("stop", "--keep-tunnel"), "stopped\nthe quick tunnel runs on, at the same address, for the next server\n"; out != want {
		t.Errorf("stop --keep-tunnel: %q, want %q", out, want)
	}
	if h := e.startingHealth(); h != nil {
		t.Errorf("the server runs on: %+v", h)
	}
	newer := e.with()
	newer.version = "2.0.0"
	if runtime.GOOS != "windows" { // where it would write the user's own PATH
		newer.ok("install", "--no-service", "--no-windows", "--agents", "none", "--owner")
	}
	newer.ok("start")
	if h := newer.health(); h == nil || h.Version != "2.0.0" {
		t.Fatalf("after the update the server is %+v", h)
	}
	if out := newer.ok("remote"); !strings.Contains(out, "fake-tunnel.example.com") {
		t.Errorf("after the update remote access is %q", out)
	}
	if after := tunnel(); after != before {
		t.Errorf("after the update the tunnel is process %q, want still %q", after, before)
	}
	newer.ok("stop")
	if after := tunnel(); after != "" {
		t.Errorf("after stop the tunnel runs, as process %s", after)
	}
}

// Off and stop end what runs of this home whatever spiffa.env says by then: a
// port that is none, another port that is free, or another way in. They find
// the server where it noted that it runs, and take no longer for it.
func TestOffAndStopWhateverTheSettingsSayNow(t *testing.T) {
	t.Parallel()
	base := newEnv(t)
	metrics := "127.0.0.1:" + strconv.Itoa(freePort(t))
	// the port is in spiffa.env, as an owner would change it there
	port := base.port
	e := base.with("SPIFFA_TEST_NO_PORT=1", "SPIFFA_REMOTE=", "SPIFFA_PORT=", "SPIFFA_REMOTE_LISTEN=", "SPIFFA_TUNNEL_METRICS=http://"+metrics, "SPIFFA_CLOUDFLARED="+testenv.FakeProgram(t, base.bin, "cloudflared"))
	settings := filepath.Join(e.home, "spiffa.env")
	says := func(port, mode string) string {
		return "SPIFFA_PORT=" + port + "\nSPIFFA_REMOTE_LISTEN=127.0.0.1:" + strconv.Itoa(e.tunnelPort) + "\n" + mode
	}
	write := func(text string) {
		t.Helper()
		if err := os.MkdirAll(e.home, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(settings, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	running := func() bool {
		c, err := net.DialTimeout("tcp", metrics, time.Second)
		if err == nil {
			c.Close()
		}
		return err == nil
	}
	mine := strconv.Itoa(port)
	t.Cleanup(func() { write(says(mine, "")); _, _, _ = e.run("remote", "off", "--owner"); _, _, _ = e.run("stop") })
	const on = "SPIFFA_REMOTE=quick-tunnel\n"
	other := strconv.Itoa(freePort(t))
	moved := "spiffa: the server of " + e.home + " runs on http://127.0.0.1:" + mine + ", not on the port its settings name now\n"
	for what, c := range map[string]struct{ settings, errOut string }{
		"a port that is none": {says("abc", on), "spiffa: SPIFFA_PORT is not a port number: abc\nspiffa: this works without it, but no server starts until it is mended\n"},
		"another port":        {says(other, on), moved},
		"another way in":      {says(mine, "SPIFFA_REMOTE=url\nSPIFFA_REMOTE_URL=https://spiffa.example.com\n"), ""},
	} {
		for _, args := range [][]string{{"remote", "off", "--owner"}, {"stop"}} {
			write(says(mine, ""))
			e.ok("remote", "quick-tunnel", "--owner")
			h := e.health()
			if h == nil || !running() {
				t.Fatalf("remote access is not on: %+v, the tunnel runs %t", h, running())
			}
			write(c.settings)
			began := time.Now()
			out, errOut, code := e.run(args...)
			if code != 0 || errOut != c.errOut || time.Since(began) > 15*time.Second {
				t.Errorf("%s, %s: exit %d after %s, %q, %q; want %q", what, args[0], code, time.Since(began), out, errOut, c.errOut)
			}
			if running() {
				t.Errorf("after %s with %s the tunnel runs on", args[0], what)
			}
			if args[0] == "stop" {
				if now := e.health(); now != nil || !strings.HasPrefix(out, "stopped\nstopped the quick tunnel: ") {
					t.Errorf("stop with %s: %q, and the server is %+v", what, out, now)
				}
				if _, err := os.Stat(filepath.Join(e.home, "server.json")); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("the note of where the server runs outlives it: %v", err)
				}
				continue
			}
			if now := e.health(); now == nil || now.PID != h.PID || now.Remote.Mode != "off" || out != "remote access is off\n" {
				t.Errorf("remote off with %s: %q, and the server is %+v, want pid %d with remote access off", what, out, now, h.PID)
			}
			if data, _ := os.ReadFile(settings); !strings.Contains(string(data), "\nSPIFFA_REMOTE=off\n") {
				t.Errorf("after Off with %s spiffa.env holds %q", what, data)
			}
		}
	}

	// nothing tells where a server is that did not note it, as one of an older
	// Spiffa: stop says so at once, and what runs on
	write(says(mine, ""))
	e.ok("remote", "quick-tunnel", "--owner")
	if err := os.Remove(filepath.Join(e.home, "server.json")); err != nil {
		t.Fatal(err)
	}
	write(says("abc", on))
	out, errOut, code := e.run("stop")
	if code != 1 || out != "not running\n" || !strings.HasSuffix(errOut, "spiffa: a server of "+e.home+" runs on another port than its settings name now, and did not say which: it and its quick tunnel run on; have SPIFFA_PORT name its port, and stop it again\n") {
		t.Errorf("stop of a server that nothing tells of: exit %d, %q, %q", code, out, errOut)
	}
}

// A server that starts after one that was stopped on its way to turn remote
// access off lets nobody in, not even for the moment it takes to end what is
// left: its remote listener is never taken, though spiffa.env still says on.
func TestAStartAfterATurnOffCutShort(t *testing.T) {
	t.Parallel()
	e := newEnv(t).with("SPIFFA_REMOTE=")
	if err := os.MkdirAll(e.home, 0o700); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(e.home, "spiffa.env")
	for path, text := range map[string]string{settings: "SPIFFA_REMOTE=quick-tunnel\n", filepath.Join(e.home, "remote-turning"): "off"} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	e.ok("list")
	log, err := os.ReadFile(filepath.Join(e.home, "server.log"))
	if err != nil || !strings.Contains(string(log), "Spiffa listening on "+e.url()+"; remote access is off\n") {
		t.Errorf("the server's first words are not that remote access is off: %v\n%s", err, log)
	}
	for until := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if data, _ := os.ReadFile(settings); string(data) == "SPIFFA_REMOTE=off\n" {
			break
		}
		if time.Now().After(until) {
			t.Fatal("the settings never say off")
		}
	}
	if h := e.health(); h == nil || h.Remote.Mode != "off" || h.Remote.Listening {
		t.Errorf("health %+v, want remote access off", h)
	}
}
