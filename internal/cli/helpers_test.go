package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	derivetools "github.com/spiffa/spiffa/derive"
	"github.com/spiffa/spiffa/internal/agents"
	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/filelock"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/install"
	"github.com/spiffa/spiffa/internal/livetest"
	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
	"github.com/spiffa/spiffa/web"
)

// TestMain lets the test binary stand in for spiffa: run with SPIFFA_TEST_BINARY=1
// it is the spiffa command, so the tests run real commands, and the servers
// they start in the background are this binary too. SPIFFA_TEST_BUILD_LINES and
// SPIFFA_TEST_BUILD_WAIT, durations, set how often a build wait says how the
// build stands and how long it waits at most. The tests' run removes the
// test files fixtures.mjs made for them (derivetest.Run). Every command the
// binary runs is refused first when the home or ports it would use are the
// live install's (refuseLive), and none opens the browser or the Spiffa app
// of the machine the tests run on, or asks the internet for a tunnel's address.
func TestMain(m *testing.M) {
	testenv.Dispatch(map[string]func(args []string) int{"cloudflared": fakeCloudflared})
	openURL = noteOpened
	reachAddress = func(context.Context, string) error { return nil }
	if os.Getenv("SPIFFA_TEST_BINARY") == "1" {
		if os.Getenv("SPIFFA_TEST_TERMINAL") == "1" {
			onTerminal = func(io.Reader) bool { return true }
		}
		openInApp = func(context.Context, install.Env, string) (bool, error) { return false, nil }
		if err := refuseLive(); err != nil {
			fmt.Fprintln(os.Stderr, "spiffa test binary:", err)
			os.Exit(refusedLive)
		}
		// a test may shorten a build wait's turns and its longest
		for name, wait := range map[string]*time.Duration{"SPIFFA_TEST_BUILD_LINES": &buildLineEvery, "SPIFFA_TEST_BUILD_WAIT": &buildWaitMax, "SPIFFA_TEST_END_WAIT": &endWait} {
			if d, err := time.ParseDuration(os.Getenv(name)); err == nil {
				*wait = d
			}
		}
		p := Program{Version: os.Getenv("SPIFFA_TEST_VERSION"), Page: web.Page, Tools: derivetools.Files}
		os.Exit(p.Run(os.Args[1:], os.Stdout, os.Stderr))
	}
	gittest.Isolate()
	os.Exit(derivetest.Run(m))
}

// noteOpened stands in for the browser in every test: it adds url to the
// file SPIFFA_TEST_OPENED names, and fails, as a machine with no browser
// does, without one.
func noteOpened(_ context.Context, url string) error {
	path := os.Getenv("SPIFFA_TEST_OPENED")
	if path == "" {
		return errors.New("no browser in this test")
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(url + "\n")
	return errors.Join(err, f.Close())
}

// refusedLive is the test binary's exit status when refuseLive refused it.
const refusedLive = 70

// refuseLive is an error when the home or a port the command would use,
// read as the command reads them (config.Load), is the live install's
// (livetest.Refuse), or when the settings do not tell them, as a command that
// goes on with a mistake in them reads them (config.LoadToEnd). A test of such
// a command says with SPIFFA_TEST_NO_PORT that they name no port: it then goes
// to none but the one that a server noted in the test's own home.
func refuseLive() error {
	cfg, wrong, err := config.LoadToEnd("")
	if err == nil && cfg.Port == 0 && os.Getenv("SPIFFA_TEST_NO_PORT") == "" {
		err = wrong
	}
	if err != nil {
		return fmt.Errorf("refusing to test on settings that do not load, so their home and ports are unknown: %w", err)
	}
	return livetest.Refuse(cfg.Home, cfg.Port, cfg.Remote.ListenPort())
}

// runHere runs spiffa args in this process, on a home of its own and with
// vars (NAME=VALUE) set, for a command on settings that do not load: the
// test binary refuses those (refuseLive), and spiffa stops at them before
// it reads a home or reaches a server. The test binary's guard does not run
// here, so runHere fails the test on settings that load
// (refuseLoadingSettings) before spiffa runs. A test that uses it cannot be
// parallel (t.Setenv).
func runHere(t *testing.T, vars []string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	t.Setenv("SPIFFA_HOME", t.TempDir())
	for _, v := range vars {
		name, value, _ := strings.Cut(v, "=")
		t.Setenv(name, value)
	}
	if err := refuseLoadingSettings(); err != nil {
		t.Fatal(err)
	}
	if endsThings(args[0], args[1:]) {
		t.Fatalf("spiffa %s goes on with settings that do not load, and here would reach a server", strings.Join(args, " "))
	}
	var out, errOut strings.Builder
	code = Program{Version: "1.0.0", Page: web.Page, Tools: derivetools.Files}.Run(args, &out, &errOut)
	return out.String(), errOut.String(), code
}

// refuseLoadingSettings is an error when the settings load (config.Load):
// runHere runs spiffa in this process, without the test binary's guard, so
// it takes only settings that do not load, which spiffa stops at before it
// reads a home or reaches a server. Settings that load are refused whether
// or not they are the live install's (livetest.Refuse says which).
func refuseLoadingSettings() error {
	cfg, err := config.Load("")
	if err != nil {
		return nil
	}
	if err := livetest.Refuse(cfg.Home, cfg.Port, cfg.Remote.ListenPort()); err != nil {
		return fmt.Errorf("%w: %w", errSettingsLoad, err)
	}
	return fmt.Errorf("%w: run the command through an env (newEnv) instead", errSettingsLoad)
}

// errSettingsLoad is refuseLoadingSettings' when the settings load. It is
// made here, not there, for the reason errHandedOut is.
var errSettingsLoad = errors.New("runHere takes only settings that do not load, and these load")

// env is a SPIFFA_HOME, SPIFFA_PORT and SPIFFA_REMOTE_LISTEN of its own, for
// the quick tunnel, a version, a folder bin at the front of the PATH for the
// programs a test fakes, and a browser that notes the URLs it gets in a file
// there (noteOpened). Its commands run as the owner unless vars name an
// agent, and read stdin.
type env struct {
	t    *testing.T
	home string
	// the env's ports, which its copies (with) share
	*ports
	version string
	dir     string
	bin     string
	vars    []string
	stdin   string
}

// ports are an env's SPIFFA_PORT and its remote listener's port, which
// SPIFFA_REMOTE_LISTEN names on 127.0.0.1. The OS gave them
// (freePort, listen), so tests that run at once, in this run or another,
// never share one. Another program may still take port before spiffa's
// server does: the env and its copies then move to a fresh one (tryRun).
type ports struct {
	port, tunnelPort int
	// pinned keeps port where it is, for a test that wrote it where a move
	// does not reach, such as a systemd unit: a server start that loses it
	// fails the test
	pinned bool
}

// newEnv is an env on ports of its own.
func newEnv(t *testing.T) *env {
	t.Helper()
	return newEnvOn(t, freePort(t))
}

// handedOut are the ports takePort has handed out in this test process.
var (
	portsMu   sync.Mutex
	handedOut = map[int]bool{}
)

// takePort holds a port the OS gives a listener on 127.0.0.1:0. The OS
// gives such ports from its ephemeral range (32768-60999 on Linux), which
// the smoke tests' fixed ports are below. A port let go may be given again,
// so takePort never hands out one it handed out before in this test
// process.
func takePort() (net.Listener, error) {
	portsMu.Lock()
	defer portsMu.Unlock()
	for range 1000 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		port := ln.Addr().(*net.TCPAddr).Port
		if !handedOut[port] {
			handedOut[port] = true
			return ln, nil
		}
		if err := ln.Close(); err != nil {
			return nil, err
		}
	}
	return nil, errHandedOut
}

// errHandedOut is takePort's when the OS gives only ports it handed out.
// It is made here, not in takePort: the check that no goroutine ends a test
// matches helpers by name, and counts a call of errors.New as gittest.New.
var errHandedOut = errors.New("the OS gave only ports already handed out")

// freePort is a port takePort held, let go: the spiffa a test runs listens on
// it, as spiffa's server cannot take over a listener. Another process may
// still take it meanwhile: tryRun then tries the server's start once more,
// on a fresh port.
func freePort(t *testing.T) int {
	t.Helper()
	port, err := tryFreePort()
	if err != nil {
		t.Fatal(err)
	}
	return port
}

// tryFreePort is freePort that returns what went wrong, for a goroutine
// other than the test's.
func tryFreePort() (int, error) {
	ln, err := takePort()
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	return port, ln.Close()
}

// listen holds a port as another program would, and makes it the env's
// port: one takePort holds from the moment the OS gives it, so no other
// program can take it first.
func (e *env) listen() net.Listener {
	e.t.Helper()
	return e.hold(&e.port)
}

// listenTunnel is listen for the tunnel's port.
func (e *env) listenTunnel() net.Listener {
	e.t.Helper()
	return e.hold(&e.tunnelPort)
}

// hold holds a port takePort gives, and sets port to it.
func (e *env) hold(port *int) net.Listener {
	e.t.Helper()
	ln, err := takePort()
	if err != nil {
		e.t.Fatal(err)
	}
	*port = ln.Addr().(*net.TCPAddr).Port
	return ln
}

// newEnvOn is an env whose server is on port, such as another env's. The
// commands ask git for the checkout they run in, so a test without git is
// skipped.
func newEnvOn(t *testing.T, port int) *env {
	t.Helper()
	testenv.Tool(t, "git")
	bin := t.TempDir()
	// no test reaches the systemd or the launchd of the machine it runs on,
	// which know no HOME but the user's: one that needs either fakes it
	for _, name := range []string{"systemctl", "launchctl"} {
		script := "#!/bin/sh\necho 'no " + name + " in this test' >&2\nexit 1\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e := &env{t: t, home: filepath.Join(t.TempDir(), "home"), ports: &ports{port: port, tunnelPort: freePort(t)}, version: "1.0.0", dir: testenv.TempDir(t), bin: bin}
	if err := livetest.Refuse(e.home, e.port, e.tunnelPort); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		h := e.startingHealth()
		if _, _, code := e.run("stop"); code == 0 && h != nil {
			// it lets go of its port first, and writes in its home until it ends
			for until := time.Now().Add(20 * time.Second); proc.Alive(h.PID) && time.Now().Before(until); {
				time.Sleep(50 * time.Millisecond)
			}
			// the port is free before the server has stopped its queue, which
			// may still write into the home that goes with the test
			ended, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			if unlock, err := filelock.Lock(ended, filepath.Join(e.home, "lock")); err == nil {
				unlock()
			}
			cancel()
		}
		// the servers the commands started are this binary, built with -race
		// under go test -race, and report a race in their log
		if log, _ := os.ReadFile(filepath.Join(e.home, "server.log")); bytes.Contains(log, []byte("DATA RACE")) {
			t.Errorf("the server found a data race:\n%s", log)
		}
	})
	return e
}

// with is the env with vars added to the environment, such as an agent's;
// it shares the env's home and server.
func (e *env) with(vars ...string) *env {
	w := *e
	w.vars = append(slices.Clone(e.vars), vars...)
	return &w
}

// run runs spiffa and returns its output and exit code.
func (e *env) run(args ...string) (string, string, int) {
	e.t.Helper()
	out, errOut, code, err := e.tryRun(args...)
	if err != nil {
		e.t.Fatal(err)
	}
	return out, errOut, code
}

// tryRun is run that returns a spiffa that could not run as an error instead
// of ending the test, for a goroutine other than the test's (FailNow may end
// only the test's). A spiffa whose server could not start because another
// program took the env's port (portTaken) runs once more on a fresh port
// (movePort), unless the port is pinned; a test starts servers from one
// goroutine at a time. That the command waited for a server to start
// (waitsForStart), as on a machine under load, is left out of its output.
func (e *env) tryRun(args ...string) (string, string, int, error) {
	out, errOut, code, err := e.runOnce(args...)
	if err == nil && !e.pinned && e.portTaken(code, errOut) != nil {
		if err = e.movePort(); err == nil {
			out, errOut, code, err = e.runOnce(args...)
		}
	}
	if err == nil {
		err = e.portTaken(code, errOut)
	}
	if err != nil {
		return "", "", 0, fmt.Errorf("spiffa %s: %w", strings.Join(args, " "), err)
	}
	return out, withoutWait(errOut), code, nil
}

// runOnce runs spiffa, and returns a spiffa that could not run as an error.
func (e *env) runOnce(args ...string) (string, string, int, error) {
	cmd, err := e.tryCommand(args...)
	if err != nil {
		return "", "", 0, err
	}
	cmd.Stdin = strings.NewReader(e.stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	code := 0
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		code = exit.ExitCode()
	} else if err != nil {
		return "", "", 0, err
	}
	return stdout.String(), stderr.String(), code, nil
}

// waitsForStart begins the line a command says when the server takes more
// than a moment to start.
const waitsForStart = "Spiffa is starting; waiting until it is ready ("

// withoutWait is what a command said, errOut, without that line.
func withoutWait(errOut string) string {
	before, line, waited := strings.Cut(errOut, waitsForStart)
	if !waited {
		return errOut
	}
	_, after, _ := strings.Cut(line, "\n")
	return before + after
}

// portTaken is the error of a spiffa that failed because the server it
// started could not take the env's port: another program took it after
// freePort handed it to the test, which is no failure of spiffa's, and is
// said as such rather than as "the server did not start".
func (e *env) portTaken(code int, stderr string) error {
	if code == 0 || !strings.Contains(stderr, "the server did not start") {
		return nil
	}
	log, _ := os.ReadFile(filepath.Join(e.home, "server.log"))
	for line := range strings.Lines(string(log)) {
		if strings.Contains(line, e.bindFailure()) {
			return fmt.Errorf("another program took port %d, which the test was given, before spiffa's server could (address already in use); run the test again: %s",
				e.port, strings.TrimSpace(line))
		}
	}
	return nil
}

// bindFailure is what the server's log says when its start lost the env's
// port. A remote address it could not take is said with that address, and
// stops no start: the server then serves local access alone.
func (e *env) bindFailure() string {
	inUse := syscall.EADDRINUSE
	if runtime.GOOS == "windows" {
		inUse = syscall.Errno(10048) // WSAEADDRINUSE, whose words are Windows' own
	}
	return "listen tcp 127.0.0.1:" + strconv.Itoa(e.port) + ": bind: " + inUse.Error()
}

// movePort moves the env and its copies to a fresh port, once a server
// start lost the env's port, and takes the line that start left out of the
// home's server.log, so the home is as it was before that start.
func (e *env) movePort() error {
	path := filepath.Join(e.home, "server.log")
	log, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var kept strings.Builder
	for line := range strings.Lines(string(log)) {
		if !strings.Contains(line, e.bindFailure()) {
			kept.WriteString(line)
		}
	}
	if err := os.WriteFile(path, []byte(kept.String()), 0o600); err != nil {
		return err
	}
	port, err := tryFreePort()
	if err != nil {
		return err
	}
	e.port = port
	return nil
}

// tryOK is ok that returns what went wrong instead of ending the test, for
// a goroutine other than the test's.
func (e *env) tryOK(args ...string) (string, error) {
	out, errOut, code, err := e.tryRun(args...)
	if err == nil && code != 0 {
		err = fmt.Errorf("spiffa %s: exit %d\n%s%s", strings.Join(args, " "), code, out, errOut)
	}
	return out, err
}

// command is the spiffa command run runs, without its stdin and output.
func (e *env) command(args ...string) *exec.Cmd {
	e.t.Helper()
	cmd, err := e.tryCommand(args...)
	if err != nil {
		e.t.Fatal(err)
	}
	return cmd
}

// tryCommand is command that returns what went wrong.
func (e *env) tryCommand(args ...string) (*exec.Cmd, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = e.dir
	cmd.Env = append(os.Environ(),
		"SPIFFA_TEST_BINARY=1",
		"SPIFFA_TEST_VERSION="+e.version,
		"SPIFFA_HOME="+e.home,
		"SPIFFA_PORT="+strconv.Itoa(e.port),
		// the tests' servers serve the quick tunnel, on a remote port of their
		// own, never Spiffa's, and keep off cloudflared; SPIFFA_TUNNEL_PORT,
		// which Spiffa no longer reads, is cleared of a test wrapper's
		"SPIFFA_REMOTE=quick-tunnel",
		"SPIFFA_REMOTE_LISTEN=127.0.0.1:"+strconv.Itoa(e.tunnelPort),
		"SPIFFA_TUNNEL_PORT=",
		"SPIFFA_TUNNEL_METRICS=http://127.0.0.1:9",
		// no test ever starts, or downloads, the real cloudflared: that would
		// open a tunnel to it from the internet
		"SPIFFA_CLOUDFLARED="+filepath.Join(e.bin, "no-cloudflared"),
		// tool caches go to the tests' cache, never the live home's
		"SPIFFA_CACHE="+derivetest.Cache(),
		"PATH="+e.bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"SPIFFA_TEST_OPENED="+e.openedFile(),
		// a command in WSL would look for Windows' side of it
		"WSL_DISTRO_NAME=",
	)
	// the owner, even when the tests run in an agent's session; and a
	// client's home from that session (CODEX_HOME, COPILOT_HOME …) never
	// points a test at a live client's config
	for _, name := range append(agents.MarkerEnv(), agents.PathEnv()...) {
		cmd.Env = append(cmd.Env, name+"=")
	}
	if runtime.GOOS == "windows" {
		// the user's home folder is one of those names there, and every
		// program needs it: the folder that holds the env's home
		user := filepath.Dir(e.home)
		cmd.Env = append(cmd.Env, "USERPROFILE="+user, "APPDATA="+filepath.Join(user, "AppData", "Roaming"))
	}
	cmd.Env = append(cmd.Env, e.vars...)
	return cmd, nil
}

// ok runs spiffa, which must succeed, and returns its output.
func (e *env) ok(args ...string) string {
	e.t.Helper()
	out, err := e.tryOK(args...)
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

// fails runs spiffa, which must fail, and returns its error output.
func (e *env) fails(args ...string) string {
	e.t.Helper()
	return e.exits(1, args...)
}

// exits runs spiffa, which must end with status, and returns its error
// output.
func (e *env) exits(status int, args ...string) string {
	e.t.Helper()
	out, errOut, code := e.run(args...)
	if code != status {
		e.t.Fatalf("spiffa %s: exit %d, want %d\n%s%s", strings.Join(args, " "), code, status, out, errOut)
	}
	return errOut
}

func (e *env) url() string { return "http://127.0.0.1:" + strconv.Itoa(e.port) }

// in is the address of the project of the env's folder, /p/<handle>, on
// its server, for a folder that is its project's main checkout.
func (e *env) in() string { return e.url() + "/p/" + store.HandleFor("", e.dir) }

// health is the health of the env's server, nil until one is ready.
func (e *env) health() *api.Health {
	if h := e.startingHealth(); h != nil && !h.Starting {
		return h
	}
	return nil
}

// startingHealth is health, of a server that is starting too.
func (e *env) startingHealth() *api.Health {
	// one that is slow to answer, as on a busy machine, is there
	c := http.Client{Timeout: 30 * time.Second}
	res, err := c.Get(e.url() + "/api/health")
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	var h api.Health
	if json.NewDecoder(res.Body).Decode(&h) != nil {
		return nil
	}
	return &h
}

// call sends a request to the server as the page does.
func (e *env) call(method string, path string, body any, out any) {
	e.t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		e.t.Fatal(err)
	}
	req, err := http.NewRequest(method, e.url()+path, bytes.NewReader(data))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("X-Spiffa", "1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		e.t.Fatalf("%s %s = %d", method, path, res.StatusCode)
	}
	if out != nil {
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			e.t.Fatal(err)
		}
	}
}

// openedFile is the file that e's browser notes the URLs it gets in.
func (e *env) openedFile() string { return filepath.Join(e.bin, "opened") }

// opened is the URLs the browser was asked to open.
func (e *env) opened() []string {
	data, _ := os.ReadFile(e.openedFile())
	return strings.Fields(string(data))
}

// stack is a repository with main and the stacked branches part-1 and part-2.
func stack(t *testing.T) *gittest.Repo {
	r := gittest.New(t)
	r.Git("checkout", "-q", "-b", "part-1")
	r.Commit("a.txt", "one\ntwo\n", "part one")
	r.Git("checkout", "-q", "-b", "part-2")
	r.Commit("b.txt", "b\n", "part two")
	return r
}

// threads are the threads of a review, as the page reads them.
func threads(e *env, slug string) []api.Thread {
	e.t.Helper()
	var out []api.Thread
	e.call(http.MethodGet, "/api/assets/"+slug+"/-/threads", nil, &out)
	return out
}

// lineAnchor is where the page puts a comment on a line of a code review.
func lineAnchor(item int, file, side string, line int, code string) map[string]any {
	return map[string]any{"kind": "code", "item": item, "file": file, "side": side, "line": line, "code": code}
}

// putProfile registers p in the env's home beside its server, as an older
// Spiffa registered profiles: unclaimed unless p names its project.
func (e *env) putProfile(p store.Profile) {
	e.t.Helper()
	err := e.homeStore().Write(e.t.Context(), func(tx *store.Tx) error {
		_, err := tx.PutProfile(p)
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

// putFolder registers the unclaimed profile id, the folder dir built by
// command, whose {copy} defaults to main (derivetest.FakeFolder's).
func (e *env) putFolder(id, dir, command string) {
	e.t.Helper()
	p := store.Profile{ID: id, Form: "folder", Path: dir, BuildCommand: strings.Fields(command), Out: derivetest.FakeOut, Entry: derivetest.FakeEntry}
	if strings.Contains(command, "{copy}") {
		p.ArgDefaults = map[string]string{"copy": "main"}
	}
	e.putProfile(p)
}
