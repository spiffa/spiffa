package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/filelock"
	"github.com/spiffa/spiffa/internal/hostos"
	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/testenv"
)

// crash ends the server as a crash does.
func (e *env) crash() {
	e.t.Helper()
	h := e.health()
	if h == nil {
		e.t.Fatal("no server to crash")
	}
	p, err := os.FindProcess(h.PID)
	if err == nil {
		err = p.Kill()
	}
	if err != nil {
		e.t.Fatal(err)
	}
	derivetest.Eventually(e.t, "the server to be gone", func() bool { return e.startingHealth() == nil && !proc.Alive(h.PID) })
}

// app is what spiffa start --app with flags tells the desktop app: the one
// line it prints.
func (e *env) app(flags ...string) (a appAnswer) {
	e.t.Helper()
	out := e.ok(append([]string{"start", "--app"}, flags...)...)
	if err := json.Unmarshal([]byte(out), &a); err != nil || strings.Count(out, "\n") != 1 {
		e.t.Fatalf("start --app says %q, want one line of JSON (%v)", out, err)
	}
	return a
}

// wantApp checks what start --app says of e's Spiffa. One that is to run may
// still be starting on a busy machine, and is waited for.
func (e *env) wantApp(what string, want appState, flags ...string) {
	e.t.Helper()
	a := e.app(flags...)
	if want == appRunning && a.State == appStarting {
		derivetest.Eventually(e.t, "the server to be ready", func() bool { return e.health() != nil })
		a.State = appRunning
	}
	if a != (appAnswer{State: want, URL: e.url() + "/", Home: e.home}) {
		e.t.Errorf("%s: start --app %v says %+v, want %s", what, flags, a, want)
	}
}

const unlessStopped = "--unless-stopped"

// A Spiffa that spiffa stop stopped stays stopped for the app's own start,
// until a person or a command starts it; one that crashed it starts.
func TestAStoppedSpiffaStaysStopped(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.ok("start")
	e.wantApp("beside a server", appRunning, unlessStopped)
	e.ok("stop")
	e.wantApp("after stop", appStopped, unlessStopped)
	if h := e.startingHealth(); h != nil {
		t.Errorf("after start --app --unless-stopped the server is %+v, want none", h)
	}
	e.wantApp("for the owner after stop", appRunning)

	e.crash()
	e.wantApp("after a crash", appRunning, unlessStopped)
	e.ok("stop")
	e.ok("list") // as an agent's command, which starts it
	e.crash()
	e.wantApp("after a command started it and it crashed", appRunning, unlessStopped)

	// stopped once it had crashed
	e.crash()
	if out := e.ok("stop"); out != "not running\n" {
		t.Errorf("stop with no server: %q", out)
	}
	e.wantApp("after a stop with no server", appStopped, unlessStopped)
	if got := e.fails("start", unlessStopped); got != "spiffa: --unless-stopped is for spiffa start --app\n" {
		t.Errorf("start --unless-stopped: %q", got)
	}
}

// With spiffa install's unit the stop is kept the same way, and a server that
// systemd starts by itself, as at the next log in, ends it. The app starts the
// unit whatever program it runs, and leaves a server of another version.
func TestAStoppedServiceStaysStopped(t *testing.T) {
	u := newEnv(t).withUnit()
	u.wantApp("nothing running", appRunning, unlessStopped)
	u.wantCalls("start --app with nothing running", "--user start spiffa.service")
	u.ok("stop")
	u.wantCalls("stop", "--user stop spiffa.service")
	u.wantApp("after stop", appStopped, unlessStopped)
	u.wantCalls("start --app after stop")

	cmd := u.command("serve", "--service", "systemd")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { defer close(ended); _ = cmd.Wait() }()
	derivetest.Eventually(t, "systemd's server to answer", func() bool { return u.health() != nil })
	u.crash()
	<-ended
	u.wantApp("after a crash", appRunning, unlessStopped)
	u.wantCalls("start --app after a crash", "--user start spiffa.service")

	pid := u.health().PID
	newer := u.with()
	newer.version = "2.0.0"
	newer.wantApp("with a server of another version", appRunning)
	if h := u.health(); h == nil || h.PID != pid {
		t.Errorf("the app's start of another version left %+v, want pid %d", h, pid)
	}
}

// A stop that stops nothing leaves no word of it: one of the Spiffa server of
// another home, and one in a home that is not there.
func TestAStopThatFailsIsNotKept(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if out := e.ok("stop"); out != "not running\n" {
		t.Errorf("stop in no home: %q", out)
	}
	if _, err := os.Stat(e.home); !os.IsNotExist(err) {
		t.Errorf("stop made the home: %v", err)
	}
	other := newEnvOn(t, e.port)
	other.ok("start")
	if err := os.MkdirAll(e.home, 0o700); err != nil {
		t.Fatal(err)
	}
	e.fails("stop") // the port is the other's
	if _, err := os.Stat(filepath.Join(e.home, "stopped")); !os.IsNotExist(err) {
		t.Errorf("a stop that was refused is kept: %v", err)
	}
}

// The app makes no Spiffa: where there is none it is told so, and the folder
// stays as it is, missing or empty.
func TestTheAppMakesNoSpiffa(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	want := appAnswer{State: appNotSetUp, Home: e.home}
	if a := e.app(); a != want {
		t.Errorf("start --app with no home says %+v, want %+v", a, want)
	}
	if _, err := os.Stat(e.home); !os.IsNotExist(err) {
		t.Errorf("start --app made the home: %v", err)
	}
	if err := os.MkdirAll(e.home, 0o700); err != nil {
		t.Fatal(err)
	}
	if a := e.app(); a != want {
		t.Errorf("start --app with an empty home says %+v, want %+v", a, want)
	}
	if left, err := os.ReadDir(e.home); err != nil || len(left) > 0 {
		t.Errorf("start --app left %v in the home (%v)", left, err)
	}
}

// Opened from a desktop, the app has no SPIFFA_HOME: its Spiffa is the one
// of this log-in session's service then, not one in the standard home.
func TestTheAppGoesToTheServicesSpiffa(t *testing.T) {
	u := newEnv(t).withUnit()
	u.ok("start")
	desktop := u.with("SPIFFA_HOME=")
	desktop.wantApp("with no SPIFFA_HOME", appRunning)
}

// A server that runs since before its settings named another port is the
// app's all the same, where it is.
func TestTheAppGoesWhereTheServerIs(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.ok("start")
	moved := e.with("SPIFFA_PORT=" + strconv.Itoa(freePort(t)))
	if a, want := moved.app(), (appAnswer{State: appRunning, URL: e.url() + "/", Home: e.home}); a != want {
		t.Errorf("start --app with another port in its settings says %+v, want %+v", a, want)
	}
	e.ok("stop")
	if a := moved.app(unlessStopped); a.State != appStopped || a.URL == e.url()+"/" {
		t.Errorf("start --app once that has stopped says %+v, want the settings' port", a)
	}
}

// The app sets its own Spiffa up, as it does again once it is updated: the one
// of the session's service, where the standard home has none.
func TestTheAppInstallsItsOwnSpiffa(t *testing.T) {
	testenv.SkipOnWindows(t, "it has no service of Spiffa's, and install would write this user's own PATH")
	t.Parallel()
	e := newEnv(t)
	home := t.TempDir()
	unit := filepath.Join(home, ".config", "systemd", "user", "spiffa.service")
	text := "[Service]\nEnvironment=SPIFFA_HOME=" + e.home + "\nEnvironment=SPIFFA_PORT=" + strconv.Itoa(e.port) + "\n"
	if err := errors.Join(os.MkdirAll(filepath.Dir(unit), 0o755), os.WriteFile(unit, []byte(text), 0o644)); err != nil {
		t.Fatal(err)
	}
	desktop := e.with("HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "SPIFFA_HOME=", "SPIFFA_REMOTE=", "SPIFFA_NODE="+filepath.Join(home, "no-node"))
	out := desktop.ok("install", "--app", "--no-service", "--no-windows", "--agents", "none", "--owner")
	if _, err := os.Stat(filepath.Join(e.home, "install.json")); err != nil {
		t.Errorf("the service's Spiffa is not installed: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(home, ".spiffa")); !os.IsNotExist(err) {
		t.Errorf("a second Spiffa is in the standard home: %v\n%s", err, out)
	}
}

// Why it does not start is told at once, and so is a server that takes long.
func TestTheAppIsToldWhy(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if err := os.MkdirAll(e.home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.home, "spiffa.db"), []byte(strings.Repeat("no database ", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	says := func(what string, e *env, why, do, said string) {
		t.Helper()
		a := e.app()
		if a.State != appFailed || a.Why != why || a.Do != do || !strings.HasPrefix(a.Said, said) {
			t.Errorf("start --app %s says %+v, want %q, %q and %q …", what, a, why, do, said)
		}
	}
	terminal := "a terminal"
	if hostos.WSL() {
		terminal = "a WSL terminal"
	}
	doctor := "In " + terminal + ", run `spiffa doctor`: it says what to do."
	log := filepath.Join(e.home, "server.log")
	says("on a broken database", e, "Spiffa's server ended as it started.", doctor, "the server did not start; see "+log+", which ends with: spiffa: ")
	if err := os.WriteFile(filepath.Join(e.home, "spiffa.env"), []byte("SPIFFA_UPLOAD_MAX=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(e.home, "spiffa.env")
	says("with a setting that does not read", e, "One of Spiffa's settings cannot be read.", "Correct it in `"+settings+"`, then try again.", "SPIFFA_UPLOAD_MAX is not a positive number of bytes: x")

	other := newEnvOn(t, e.port)
	other.ok("start")
	if err := os.Remove(filepath.Join(e.home, "spiffa.env")); err != nil {
		t.Fatal(err)
	}
	set := func() string {
		return fmt.Sprintf("write `SPIFFA_PORT=%d` into the file `%s`, then try again.", e.port+10, settings)
	}
	says("beside another home's server", e, fmt.Sprintf("Another Spiffa, the one of %s, uses port %d.", other.home, e.port),
		"To run both, give this one another port: "+set(), fmt.Sprintf("port %d has the Spiffa server of %s", e.port, other.home))
	other.ok("stop")
	if err := os.Remove(filepath.Join(e.home, "spiffa.db")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.home, "install.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	held := e.listen() // answers nothing
	says("beside another program", e, fmt.Sprintf("Another program uses port %d, which Spiffa answers on.", e.port),
		"End that program, or give Spiffa another port: "+set(), e.url()+" is held by a program that does not answer")
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}

	slow := newEnv(t)
	slow.ok("start")
	slow.ok("stop")
	letGo, err := filelock.Lock(t.Context(), filepath.Join(slow.home, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer letGo()
	began := time.Now()
	slow.wantApp("of a server that takes long", appStarting)
	if took := time.Since(began); took > 8*time.Second {
		t.Errorf("start --app waited %s for a server that takes long", took)
	}
	slow.wantApp("again", appStarting)
	letGo() // stop waits for the home
	slow.ok("stop")
}

// The app has its own copy of the words start --app says.
func TestTheAppKnowsTheStates(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("..", "..", "app", "core", "src", "launch.rs"))
	if err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{string(appRunning), string(appStarting), string(appStopped), string(appNotSetUp), string(appFailed), "--app", unlessStopped} {
		if !strings.Contains(string(source), `"`+word+`"`) {
			t.Errorf("app/core/src/launch.rs has no %q", word)
		}
	}
}
