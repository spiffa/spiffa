package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/client"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/filelock"
	"github.com/spiffa/spiffa/internal/install"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/remote"
	"github.com/spiffa/spiffa/internal/testenv"
)

// The test binary refuses a command whose home and ports, unset, fall back
// to the live install's defaults: the real user's home folder and 7531; a
// command on spare ports whose home falls back to the default one; and a
// command whose settings do not load, so their home and ports are unknown.
// help reads them and touches nothing, so a binary that does not refuse
// only prints the help.
func TestTheTestBinaryRefusesTheLiveInstall(t *testing.T) {
	u, err := user.Current()
	if err != nil {
		t.Skip("no user to tell the real home by:", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	spare := []string{"SPIFFA_PORT=" + strconv.Itoa(freePort(t)), "SPIFFA_REMOTE=quick-tunnel",
		"SPIFFA_REMOTE_LISTEN=127.0.0.1:" + strconv.Itoa(freePort(t))}
	for what, c := range map[string]struct {
		vars []string
		want string
	}{
		"the live defaults":                {nil, "refusing to test on port 7531"},
		"spare ports and the default home": {spare, "refusing to test on " + filepath.Join(u.HomeDir, ".spiffa")},
		"settings that do not load":        {[]string{"SPIFFA_HOME=" + t.TempDir(), "SPIFFA_PORT=abc"}, "SPIFFA_PORT is not a port number: abc"},
	} {
		cmd := exec.Command(exe, "help")
		for _, v := range os.Environ() {
			if name, _, _ := strings.Cut(v, "="); !strings.HasSuffix(name, "_HOME") && !strings.HasSuffix(name, "_PORT") && name != "HOME" && name != "USERPROFILE" {
				cmd.Env = append(cmd.Env, v)
			}
		}
		cmd.Env = append(cmd.Env, "SPIFFA_TEST_BINARY=1", "HOME="+u.HomeDir, "USERPROFILE="+u.HomeDir)
		cmd.Env = append(cmd.Env, c.vars...)
		out, err := cmd.CombinedOutput()
		if exit, ok := errors.AsType[*exec.ExitError](err); !ok || exit.ExitCode() != refusedLive ||
			!strings.Contains(string(out), "refusing to test") || !strings.Contains(string(out), c.want) {
			t.Errorf("spiffa help on %s: %v, want exit %d refusing with %q\n%s", what, err, refusedLive, c.want, out)
		}
	}
}

func TestANewVersionReplacesTheRunningServer(t *testing.T) {
	e := newEnv(t)
	e.version = "0.0.9"
	e.ok("list")
	if h := e.health(); h == nil || h.Version != "0.0.9" {
		t.Fatalf("the old server is not running: %+v", h)
	}
	for _, c := range []struct{ command, server string }{{"1.0.0-dev", "1.0.0-dev"}, {"1.0.0", "1.0.0"}, {"1.0.1", "1.0.1"}, {"1.0.0", "1.0.1"}} {
		e.version = c.command
		e.ok("list")
		if h := e.health(); h == nil || h.Version != c.server {
			t.Errorf("after spiffa %s list the server is %+v, want %s", c.command, h, c.server)
		}
	}
	e.version = "1.0.1"
	// a command right after stop finds nothing running
	for range 5 {
		e.ok("list")
		e.ok("stop")
		if out := e.ok("status"); out != "not running\n" {
			t.Errorf("status right after stop: %q", out)
		}
	}
}

// An older Spiffa beside a newer one, as an agent's client still runs, or a
// program left somewhere, goes on with the newer one's server, whichever
// command it is, and never takes its place.
func TestAnOlderSpiffaKeepsTheNewerServer(t *testing.T) {
	e := newEnv(t)
	newer := e.with()
	newer.version = "2.0.0"
	newer.ok("start")
	pid := newer.health().PID
	stays := func(after string) {
		t.Helper()
		if h := e.health(); h == nil || h.PID != pid {
			t.Fatalf("after %s the server is %+v, want the newer one's pid %d", after, h, pid)
		}
	}
	e.ok("list")
	stays("list")
	e.ok("token", "--headers-json", "--agent", "codex")
	stays("a new token")
	cs := e.bridge(t.Context(), "claude-code", "")
	if _, err := cs.ListTools(t.Context(), nil); err != nil {
		t.Errorf("an older bridge with a new token: %v", err)
	}
	stays("an older bridge with a new token")
	if out, want := e.ok("start"), "running on "+e.url()+" (version 2.0.0)\n"; out != want {
		t.Errorf("start: %q, want %q", out, want)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	words := "a newer Spiffa runs, 2.0.0, and this one is 1.0.0: use " + exe
	for _, args := range [][]string{{"serve"}, {"serve", "--service", "systemd"}} {
		if got := e.exits(install.ExitPortHeld, args...); got != "spiffa: "+words+"\n" {
			t.Errorf("%q: %q, want %q", args, got, words)
		}
	}
	stays("serve")
	// what it cannot do with that server says why
	if got := e.fails("versions", "no-such-asset"); !strings.HasSuffix(got, " ("+words+")\n") {
		t.Errorf("a command that the newer server refuses: %q", got)
	}
}

// A server leaves a database alone that a newer Spiffa changed, as one would
// after a step back, and the command says so.
func TestAnOlderSpiffaLeavesANewerDatabase(t *testing.T) {
	e := newEnv(t)
	newer := e.with()
	newer.version = "2.0.0"
	newer.ok("start")
	newer.ok("stop")
	path := filepath.Join(e.home, "spiffa.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("INSERT INTO goose_db_version (version_id, is_applied) VALUES (99999, 1)")
	if err := errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}
	want := "Spiffa 2.0.0 used the reviews in " + e.home + ", and this older one, 1.0.0, cannot open them. Install Spiffa 2.0.0 or a later one again. Only to go back to 1.0.0: Spiffa keeps a copy of the database from before each migration in " + filepath.Join(e.home, "snapshots") + "; stop Spiffa and copy the one from before 2.0.0 first ran over spiffa.db, and what was done since is lost"
	if got := e.fails("list"); !strings.Contains(got, want) {
		t.Errorf("list: %q, want %q", got, want)
	}
	if a := e.app(); a.State != appFailed || a.Why != "A newer Spiffa, 2.0.0, has used these reviews, and this one is 1.0.0." ||
		a.Do != "Install Spiffa 2.0.0 or a later one again, then try again." || a.Said != want {
		t.Errorf("start --app says %+v", a)
	}
	if log, _ := os.ReadFile(filepath.Join(e.home, "server.log")); !strings.Contains(string(log), want) {
		t.Errorf("the log has\n%s\nwant %q", log, want)
	}
	// the server that did not start took nobody's wish for it
	if !client.WasStopped(e.home) {
		t.Error("the server of the older Spiffa took away the note that the newer one was stopped")
	}
}

func TestServeLeavesARunningServerOfThisVersion(t *testing.T) {
	e := newEnv(t)
	e.ok("list")
	if out := e.ok("serve"); out != "Spiffa is already running on "+e.url()+"\n" {
		t.Errorf("serve: %q", out)
	}
}

func TestRefusesAnotherProgramOnThePort(t *testing.T) {
	e := newEnv(t)
	var mu sync.Mutex
	var seen []string
	ln := e.listen()
	other := &httptest.Server{Listener: ln, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})}}
	other.Start()
	defer other.Close()
	want := "spiffa: " + e.url() + " is another program; set SPIFFA_PORT to a free port\n"
	for _, cmd := range []string{"comments", "stop", "status", "list"} {
		if got := e.fails(cmd); got != want {
			t.Errorf("spiffa %s: %q", cmd, got)
		}
	}
	// serve ends with the status spiffa.service is not restarted on
	if got := e.exits(install.ExitPortHeld, "serve"); got != want {
		t.Errorf("spiffa serve: %q", got)
	}
	// serve opens its database only once it has the port
	if _, err := os.Stat(e.home); !os.IsNotExist(err) {
		t.Errorf("the home was written to: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, req := range seen {
		if req != "GET /api/health" {
			t.Errorf("the other program got %s", req)
		}
	}
}

func TestRefusesAProgramThatDoesNotAnswer(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ln := e.listen()
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close() // held open, never answered
		}
	}()
	start := time.Now()
	if got := e.fails("status"); got != "spiffa: "+e.url()+" is held by a program that does not answer; set SPIFFA_PORT to a free port\n" {
		t.Errorf("status: %q", got)
	}
	// a busy machine's server may need a while to answer
	if took := time.Since(start); took < 10*time.Second || took > 15*time.Second {
		t.Errorf("status took %s, want about 10 seconds", took)
	}
}

// A Spiffa that takes longer to start than a server has to answer is known as
// a Spiffa all that time: its health says that it starts, and where its log
// is, every other request is told only that, and the remote listener gives
// nothing at all. The command that started it and one that comes meanwhile
// wait for it, and say so; status and serve tell what it does.
func TestCommandsWaitForAServerThatStarts(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.ok("list")
	e.ok("stop")
	path := filepath.Join(e.home, "lock")
	held, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	// the home is in use, as by the server before it that still ends
	letGo, err := filelock.Lock(held, path)
	if err != nil {
		t.Fatal(err)
	}
	defer letGo()
	// and so is the database, once the home is free
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(e.home, "spiffa.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(t.Context(), "PRAGMA journal_mode=DELETE"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), "BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}

	type ran struct {
		out, errOut string
		code        int
		err         error
	}
	results := make(chan ran, 2)
	list := func() {
		out, errOut, code, err := e.runOnce("list")
		results <- ran{out, errOut, code, err}
	}
	began := time.Now()
	go list()
	var h *api.Health
	for until := began.Add(30 * time.Second); h == nil; time.Sleep(50 * time.Millisecond) {
		if h = e.startingHealth(); h == nil && time.Now().After(until) {
			t.Fatal("no server has the port 30 s after the command that starts one")
		}
	}
	if !h.Starting || h.Version != "1.0.0" || h.Home != e.home || h.Log != filepath.Join(e.home, "server.log") || h.PID == 0 || h.OK {
		t.Errorf("the health of a server that starts is %+v", h)
	}
	go list()
	if out := e.ok("status"); out != fmt.Sprintf("starting on %s (pid %d, version 1.0.0, reviews in %s)\nlog: %s\n", e.url(), h.PID, e.home, h.Log) {
		t.Errorf("status: %q", out)
	}
	if out := e.ok("serve"); out != "Spiffa is already running on "+e.url()+"\n" {
		t.Errorf("serve: %q", out)
	}

	// until it is ready, and whatever it does meanwhile
	nothingElse := func(when string) {
		t.Helper()
		for _, c := range []struct{ method, path string }{{"GET", "/"}, {"GET", "/a/char-06"}, {"GET", "/api/assets"}, {"GET", "/api/blobs/" + strings.Repeat("0", 64)},
			{"POST", "/api/health"}, {"GET", "/api/shutdown"}, {"GET", "/dist/app.js"}, {"POST", "/mcp"}} {
			req, err := http.NewRequestWithContext(t.Context(), c.method, e.url()+c.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("X-Spiffa", "1")
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Errorf("%s, %s %s: %v", when, c.method, c.path, err)
				continue
			}
			body, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil || res.StatusCode != http.StatusServiceUnavailable || strings.TrimSpace(string(body)) != `{"error":"Spiffa is starting"}` {
				t.Errorf("%s, %s %s answers %d %q (%v), want 503 and that Spiffa is starting", when, c.method, c.path, res.StatusCode, body, err)
			}
		}
		conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(e.tunnelPort), time.Second)
		if err != nil {
			return // nothing listens there yet
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(500 * time.Millisecond))
		if _, err := conn.Write([]byte("GET /api/health HTTP/1.1\r\nHost: 127.0.0.1\r\nConnection: close\r\n\r\n")); err != nil {
			return
		}
		if said, _ := io.ReadAll(conn); len(said) > 0 {
			t.Errorf("%s the remote listener answers %q, want nothing", when, said)
		}
	}
	nothingElse("while it waits for the home")
	time.Sleep(time.Until(began.Add(11 * time.Second))) // longer than a server has to answer
	letGo()
	for until := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(e.tunnelPort), time.Second)
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(until) {
			t.Fatalf("the server has not taken the remote address: %v", err)
		}
	}
	nothingElse("while it opens its database")
	if _, err := db.ExecContext(t.Context(), "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if r := <-results; r.err != nil || r.code != 0 || !strings.HasPrefix(r.errOut, waitsForStart) || strings.Count(r.errOut, "\n") != 1 {
			t.Errorf("list: %v, exit %d, %q; want it to say once that it waits", r.err, r.code, r.errOut)
		}
	}
	if now := e.health(); now == nil || now.PID != h.PID {
		t.Errorf("the server is %+v, want the one that started, pid %d", now, h.PID)
	}
}

// spiffa stop ends a server that is starting, at once, whatever it waits for.
// A command that waits for one says where its log is and what ends it, and
// Ctrl+C there ends the wait alone, and says how to go on.
func TestStopEndsAServerThatStarts(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if err := os.MkdirAll(e.home, 0o700); err != nil {
		t.Fatal(err)
	}
	letGo, err := filelock.Lock(t.Context(), filepath.Join(e.home, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer letGo()
	cmd := e.command("list")
	var said lockedBuffer
	cmd.Stderr = &said
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(e.home, "server.log")
	derivetest.Eventually(t, "the command to say that it waits", func() bool { return strings.Contains(said.String(), "\n") })
	if want := "Spiffa is starting; waiting until it is ready (its log: " + log + "; spiffa stop ends it)\n"; said.String() != want {
		t.Errorf("a command that waits says %q, want %q", said.String(), want)
	}
	h := e.startingHealth()
	if h == nil || !h.Starting {
		t.Fatalf("the server is %+v", h)
	}
	if runtime.GOOS == "windows" {
		_ = cmd.Process.Kill() // it has no signal for one process
		_ = cmd.Wait()
	} else {
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			t.Fatal(err)
		}
		err := cmd.Wait()
		want := "spiffa: stopped waiting: Spiffa goes on starting (pid " + strconv.Itoa(h.PID) + "); spiffa status tells how it is, " + log + " what it does, and spiffa stop ends it\n"
		if err == nil || !strings.HasSuffix(said.String(), ")\n"+want) {
			t.Errorf("Ctrl+C while it waits: %v, %q; want %q", err, said.String(), want)
		}
		if h := e.startingHealth(); h == nil || !h.Starting {
			t.Errorf("after Ctrl+C in a command the server is %+v, want it starting still", h)
		}
	}
	// the home is held still, as by the server before it that ends: stop
	// ends this one at once, and says "stopped" only once that has let go
	type stopSaid struct {
		out, errOut string
		code        int
		err         error
	}
	stopped := make(chan stopSaid, 1)
	began := time.Now()
	go func() {
		var s stopSaid
		s.out, s.errOut, s.code, s.err = e.runOnce("stop")
		stopped <- s
	}()
	derivetest.Eventually(t, "the starting server to end", func() bool { return e.startingHealth() == nil && !proc.Alive(h.PID) })
	if took := time.Since(began); took > 8*time.Second {
		t.Errorf("stop of a server that starts took %s", took)
	}
	select {
	case s := <-stopped:
		t.Fatalf("stop ended while the home was held: %+v", s)
	case <-time.After(1500 * time.Millisecond):
	}
	letGo()
	s := <-stopped
	if s.err != nil || s.code != 0 || s.out != "stopped\n" || s.errOut != "Spiffa is stopping; waiting until it has ended\n" {
		t.Errorf("stop: %+v, want it to say once that it waits, then that it stopped", s)
	}
	e.ok("list")
}

// lockedBuffer is what a command says while it runs.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// A server that cannot open its database ends as it starts, which the
// command that started it says at once, and where the log is that tells why.
func TestTheCommandSaysThatTheServerDidNotStart(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if err := os.MkdirAll(e.home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.home, "spiffa.db"), []byte(strings.Repeat("no database ", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(e.home, "server.log")
	if got := e.fails("list"); got != "spiffa: the server did not start; see "+log+"\n" {
		t.Errorf("list: %q", got)
	}
	if said, _ := os.ReadFile(log); !strings.Contains(string(said), "not a database") {
		t.Errorf("the log says %q, want why it did not start", said)
	}
	if h := e.startingHealth(); h != nil {
		t.Errorf("%+v still answers", h)
	}
}

// A program that holds the port and closes each connection at once, so no
// server answers there, holds it all the same: spiffa serve tells the
// system's "address in use" apart on every OS (Windows says it as
// WSAEADDRINUSE, which syscall.EADDRINUSE does not match) and ends with the
// status spiffa.service is not restarted on, before it opens its database.
func TestServeOnHeldPortEndsPortHeld(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ln := e.listen()
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	want := "spiffa: listening on 127.0.0.1:" + strconv.Itoa(e.port) + ": "
	if got := e.exits(install.ExitPortHeld, "serve"); !strings.HasPrefix(got, want) {
		t.Errorf("spiffa serve: %q, want it to start with %q", got, want)
	}
	if _, err := os.Stat(e.home); !os.IsNotExist(err) {
		t.Errorf("the home was written to: %v", err)
	}
}

// spiffa start starts the server in the background and says where it runs;
// once it runs, start leaves it as it is.
func TestStartStartsOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	want := "running on " + e.url() + " (version 1.0.0)\n"
	if out := e.ok("start"); out != want {
		t.Errorf("start: %q, want %q", out, want)
	}
	h := e.health()
	if h == nil {
		t.Fatal("no server answers after spiffa start")
	}
	if out := e.ok("status"); !strings.HasPrefix(out, "running on "+e.url()+" (pid "+strconv.Itoa(h.PID)+", version 1.0.0,") {
		t.Errorf("status after start: %q", out)
	}
	if out := e.ok("start"); out != want {
		t.Errorf("start again: %q, want %q", out, want)
	}
	if again := e.health(); again == nil || again.PID != h.PID {
		t.Errorf("after start again the server is %+v, want pid %d", again, h.PID)
	}
	if log, err := os.ReadFile(filepath.Join(e.home, "server.log")); err != nil || strings.Count(string(log), "listening") != 1 {
		t.Errorf("server.log: %v %q, want the one server that started", err, log)
	}
}

// spiffa stop returns once the server has ended, not only left its port: on
// Windows nothing replaces the program of one that still ends, as the
// installer that runs spiffa stop does.
func TestStopWaitsUntilTheServerIsGone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for range 3 {
		e.ok("start")
		h := e.health()
		if h == nil {
			t.Fatal("no server answers after spiffa start")
		}
		if out := e.ok("stop"); out != "stopped\n" {
			t.Errorf("stop: %q", out)
		}
		if now := e.startingHealth(); now != nil || proc.Alive(h.PID) {
			t.Errorf("after stop the server is %+v, and its process is there: %t", now, proc.Alive(h.PID))
		}
	}
}

// A new server takes the port before it opens, and may migrate, its
// database, and answers only then: a command waits for it.
func TestStatusWaitsForAServerThatIsStarting(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ln := e.listen()
	started := time.Now()
	starting := &httptest.Server{Listener: ln, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// it answers 3 seconds after it took the port
		time.Sleep(time.Until(started.Add(3 * time.Second)))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"version":"1.0.0","pid":4242,"home":` + strconv.Quote(e.home) + `}`))
	})}}
	starting.Start()
	defer starting.Close()
	if out := e.ok("status"); !strings.HasPrefix(out, "running on "+e.url()+" (pid 4242, version 1.0.0, reviews in "+e.home+")\n") {
		t.Errorf("status: %q", out)
	}
}

func TestRefusesTheServerOfAnotherHome(t *testing.T) {
	a := newEnv(t)
	a.ok("list")
	b := newEnvOn(t, a.port)
	r := stack(t)
	b.dir = r.Dir
	want := "spiffa: port " + strconv.Itoa(a.port) + " has the Spiffa server of " + a.home + "; set SPIFFA_PORT to use " + b.home + "\n"
	for _, cmd := range [][]string{{"open", "--no-browser", "part-1"}, {"start"}, {"status"}, {"stop"}} {
		if got := b.fails(cmd...); got != want {
			t.Errorf("spiffa %v: %q, want %q", cmd, got, want)
		}
	}
	if got := b.exits(install.ExitPortHeld, "serve"); got != want {
		t.Errorf("spiffa serve: %q, want %q", got, want)
	}
	if _, err := os.Stat(b.home); !os.IsNotExist(err) {
		t.Errorf("the other home was written to: %v", err)
	}
	if h := a.health(); h == nil {
		t.Errorf("the first home's server was stopped")
	}
}

func TestServeLogsWhereItListens(t *testing.T) {
	e := newEnv(t)
	e.ok("list")
	data, err := os.ReadFile(e.home + "/server.log")
	if err != nil || !regexp.MustCompile(`Spiffa listening on http://127\.0\.0\.1:`+strconv.Itoa(e.port)).Match(data) {
		t.Errorf("server.log: %v %q", err, data)
	}
	if strings.Count(string(data), "listening") != 1 {
		t.Errorf("more than one server started: %q", data)
	}
}

func TestAProgramThatAnswersWithoutEndIsAnotherProgram(t *testing.T) {
	e := newEnv(t)
	ln := e.listen()
	chunk := []byte(strings.Repeat("x", 1<<16))
	other := &httptest.Server{Listener: ln, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	})}}
	other.Start()
	defer other.Close()
	if got := e.fails("status"); got != "spiffa: "+e.url()+" is another program; set SPIFFA_PORT to a free port\n" {
		t.Errorf("status: %q", got)
	}
}

// When the remote listener's address is taken, the server serves local
// access alone, says so in its log, and health tells that the remote
// listener is down.
func TestServeWithoutTheRemotePort(t *testing.T) {
	e := newEnv(t)
	e.ok("list")
	if h := e.health(); h == nil || !h.Remote.Listening {
		t.Fatalf("health %+v, want the remote listener up", h)
	}
	e.ok("stop")
	taken := e.listenTunnel()
	defer taken.Close()
	e.ok("list")
	if h := e.health(); h == nil || h.Remote.Listening {
		t.Errorf("health %+v, want the remote listener down", h)
	}
	// the reason as this system words it
	listen := "127.0.0.1:" + strconv.Itoa(e.tunnelPort)
	_, held := remote.Take(config.Config{Remote: config.Remote{Mode: config.RemoteQuickTunnel, Listen: listen}})
	if held == nil {
		t.Fatalf("%s was taken twice", listen)
	}
	log := filepath.Join(e.home, "server.log")
	why := "the remote listener could not take " + listen + ": " + held.Error()
	data, err := os.ReadFile(log)
	if want := "Spiffa listening on " + e.url() + " only: " + why + ", so paired devices cannot reach it\n"; err != nil || !strings.Contains(string(data), want) {
		t.Errorf("server.log %q, want %q", data, want)
	}
	if out, want := e.ok("status"), "\nremote: down: "+why+"; see "+log+"\n"; !strings.HasSuffix(out, want) {
		t.Errorf("status: %q, want it to end %q", out, want)
	}
	// starting cloudflared would not help, so pair does not say to
	if got, want := e.fails("pair", "--owner"), "spiffa: "+why+"\n"; got != want {
		t.Errorf("pair: %q, want %q", got, want)
	}
}

// Whatever remote access is, the local listener, which asks nobody who they
// are, answers on 127.0.0.1 alone: not on another address of this machine.
func TestLocalListenerStaysOnLoopback(t *testing.T) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	var other string
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
			other = n.IP.String()
			break
		}
	}
	if other == "" {
		t.Skip("this machine has no IPv4 address but loopback's")
	}
	for _, mode := range []string{"off", "quick-tunnel", "direct"} {
		e := newEnv(t).with("SPIFFA_REMOTE=" + mode)
		e.ok("list")
		if h := e.health(); h == nil {
			t.Errorf("%s: no health on 127.0.0.1", mode)
		}
		if c, err := net.DialTimeout("tcp", net.JoinHostPort(other, strconv.Itoa(e.port)), 2*time.Second); err == nil {
			c.Close()
			t.Errorf("%s: the local listener answers on this machine's address %s", mode, other)
		}
	}
}

// A record of the server's log that repeats what a review holds, a file's
// name here, starts no line of its own in it.
func TestTheServersLogKeepsRecordsApart(t *testing.T) {
	testenv.SkipOnWindows(t, "a file's name holds no newline there")
	dir, name := t.TempDir(), "broken\nFORGED.png"
	e := newEnv(t).with("SPIFFA_ROOTS=" + dir)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("no picture"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.ok("publish", "char-06", "--kind", "image", "--file", "image="+path)
	e.ok("stop")
	data, err := os.ReadFile(filepath.Join(e.home, "server.log"))
	if err != nil || !strings.Contains(string(data), "FORGED") {
		t.Fatalf("server.log %q (%v) tells of no file %q", data, err, name)
	}
	for line := range strings.Lines(string(data)) {
		if strings.HasPrefix(line, "FORGED") {
			t.Errorf("server.log has the line %q", line)
		}
	}
}

// spiffa serve says in its log whether remote access is on, and how. Off, it
// takes no remote listener at all; direct mode without its certificate takes
// none either, and says why.
func TestServeSaysItsMode(t *testing.T) {
	cert := filepath.Join(t.TempDir(), "nope", "cert.pem") // an absolute path on every OS
	_, missing := os.ReadFile(cert)
	noFile, ok := errors.AsType[*fs.PathError](missing)
	if !ok {
		t.Fatalf("reading a missing file gave %v", missing)
	}
	for _, c := range []struct {
		mode      string
		settings  []string
		line      string
		listening bool
	}{
		{"off", nil, "Spiffa listening on <url>; remote access is off\n", false},
		{"quick-tunnel", nil, "Spiffa listening on <url>, and for the quick tunnel on <listen>\n", true},
		{"url", []string{"SPIFFA_REMOTE_URL=https://spiffa.example.test"}, "Spiffa listening on <url>, and for https://spiffa.example.test on <listen>\n", true},
		{"direct", nil, "Spiffa listening on <url>, and directly at https://<listen> on <listen>\n", true},
		{"direct", []string{"SPIFFA_REMOTE_CERT=" + cert, "SPIFFA_REMOTE_KEY=" + cert},
			"Spiffa listening on <url> only: the remote listener has no certificate: reading SPIFFA_REMOTE_CERT " + cert + ": " +
				noFile.Err.Error() + ", so paired devices cannot reach it\n", false},
	} {
		t.Run(strings.Join(append([]string{c.mode}, c.settings...), " "), func(t *testing.T) {
			e := newEnv(t).with(append([]string{"SPIFFA_REMOTE=" + c.mode}, c.settings...)...)
			listen := "127.0.0.1:" + strconv.Itoa(e.tunnelPort)
			line := strings.NewReplacer("<url>", e.url(), "<listen>", listen).Replace(c.line)
			e.ok("list")
			if h := e.health(); h == nil || h.Remote.Listening != c.listening {
				t.Errorf("health %+v, want the remote listener listening %t", h, c.listening)
			}
			if data, err := os.ReadFile(filepath.Join(e.home, "server.log")); err != nil || !strings.Contains(string(data), line) {
				t.Errorf("server.log %q, want %q", data, line)
			}
			if c.listening {
				return
			}
			ln, err := net.Listen("tcp", listen)
			if err != nil {
				t.Fatalf("the server took %s: %v", listen, err)
			}
			ln.Close()
		})
	}
}

// spiffa serve that spiffa install's service runs (--service) takes the port
// from a server of its version that a command started: had it ended as
// already running, systemd would start it again every 2 seconds. Its log is
// the service's.
func TestServeRunByAServiceTakesThePortOver(t *testing.T) {
	for kind, log := range map[string]string{"systemd": "journalctl --user -u spiffa", "launchd": ""} {
		t.Run(kind, func(t *testing.T) {
			e := newEnv(t)
			if log == "" {
				log = filepath.Join(e.home, "server.log")
			}
			// the tunnel's port is held throughout, so status tells where the
			// log that says why is: server.log for a server a command started
			taken := e.listenTunnel()
			defer taken.Close()
			e.ok("list")
			before := e.health()
			if before == nil {
				t.Fatal("no server after spiffa list")
			}
			if out := e.ok("status"); !strings.Contains(out, ")\nlog: "+filepath.Join(e.home, "server.log")+"\nremote: down: the remote listener could not take ") ||
				!strings.HasSuffix(out, "; see "+filepath.Join(e.home, "server.log")+"\n") {
				t.Errorf("status of the server a command started: %q", out)
			}
			if out := e.ok("serve"); out != "Spiffa is already running on "+e.url()+"\n" {
				t.Errorf("serve with no service: %q", out)
			}
			cmd := e.command("serve", "--service", kind)
			var out bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &out
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			for until := time.Now().Add(15 * time.Second); ; {
				if h := e.health(); h != nil && h.PID == cmd.Process.Pid {
					break
				}
				if time.Now().After(until) {
					_ = cmd.Process.Kill()
					t.Fatalf("the server is %+v, not the service's %d: %v\n%s", e.health(), cmd.Process.Pid, <-done, out.String())
				}
				select {
				case err := <-done:
					t.Fatalf("the service's spiffa serve ended: %v\n%s", err, out.String())
				case <-time.After(50 * time.Millisecond):
				}
			}
			if out := e.ok("status"); !strings.Contains(out, ")\nlog: "+log+"\nremote: down: the remote listener could not take ") ||
				!strings.HasSuffix(out, "; see "+log+"\n") {
				t.Errorf("status of the service's server: %q", out)
			}
			e.ok("stop")
			if err := <-done; err != nil {
				t.Errorf("the service's spiffa serve: %v", err)
			}
			if want := fmt.Sprintf("taking "+e.url()+" over from the server pid %d, which %s does not run\n", before.PID, kind); !strings.HasPrefix(out.String(), want) {
				t.Errorf("the service's spiffa serve said %q, want first %q", out.String(), want)
			}
		})
	}
}

// An update replaces the program, not the unit: the unit of Spiffa 0.2.4
// runs this version's spiffa serve without --service. Here as under systemd,
// with a server of this version that a command started on the port. The
// unit's takes the port over and stays: it does not end as already running,
// on which systemd would start it again every 2 seconds for good, and the
// other server is gone.
func TestAnOlderUnitRunsThisVersionOnce(t *testing.T) {
	testenv.SkipOnWindows(t, "runs spiffa serve through a POSIX shell, as systemd runs it")
	t.Parallel()
	e := newEnv(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// as 0.2.4 wrote it, for e's program, home and ports
	data, err := os.ReadFile(filepath.Join("..", "install", "testdata", "spiffa-0.2.4", "spiffa.service"))
	if err != nil {
		t.Fatal(err)
	}
	unit := strings.NewReplacer("/home/u/.local/bin/spiffa", exe, "/home/u/.spiffa", e.home,
		"PORT=7531", "PORT="+strconv.Itoa(e.port), "PORT=7532", "PORT="+strconv.Itoa(e.tunnelPort)).Replace(string(data))
	var command, environment []string
	for line := range strings.Lines(unit) {
		switch name, value, _ := strings.Cut(strings.TrimSpace(line), "="); name {
		case "ExecStart":
			command = strings.Fields(value)
		case "Environment":
			environment = append(environment, value)
		}
	}
	if len(command) != 2 || len(environment) != 4 || !strings.Contains(unit, "\nRestart=always\nRestartSec=2\nRestartPreventExitStatus=78\n") {
		t.Fatalf("the unit of 0.2.4 is not read as this test takes it:\n%s", unit)
	}

	e.ok("list")
	before := e.health()
	if before == nil {
		t.Fatal("no server after spiffa list")
	}

	// systemd: the program told its own pid, and started again 2 seconds
	// after it ends with any status but 78
	ctx, cancel := context.WithCancel(t.Context())
	var starts atomic.Int32
	var mu sync.Mutex
	var out bytes.Buffer
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for ctx.Err() == nil {
			cmd, err := e.tryCommand("serve")
			if err != nil {
				t.Error(err)
				return
			}
			starts.Add(1)
			cmd.Path, cmd.Args = "/bin/sh", append([]string{"sh", "-c", `SYSTEMD_EXEC_PID=$$ exec "$0" "$@"`}, command...)
			cmd.Env = append(cmd.Env, environment...)
			said, err := cmd.CombinedOutput()
			mu.Lock()
			out.Write(said)
			mu.Unlock()
			if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == install.ExitPortHeld {
				return
			}
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
			}
		}
	}()
	defer func() {
		cancel()
		e.ok("stop")
		<-ended
	}()
	said := func() string {
		mu.Lock()
		defer mu.Unlock()
		return out.String()
	}
	for until := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if h := e.health(); h != nil && h.PID != before.PID {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("the server is still pid %d, which a command started, after %d starts of the unit's:\n%s", before.PID, starts.Load(), said())
		}
	}
	// past the 2 seconds after which an ended one is started again
	time.Sleep(2500 * time.Millisecond)
	if n := starts.Load(); n != 1 {
		t.Errorf("the unit's server was started %d times, want once:\n%s", n, said())
	}
	if proc.Alive(before.PID) {
		t.Errorf("the server a command started, pid %d, still runs beside the unit's", before.PID)
	}
	if h := e.health(); h == nil || h.PID == before.PID || h.Log != "journalctl --user -u spiffa" {
		t.Errorf("the server is %+v, want the unit's, whose log is the journal", h)
	}
}

// A service's server whose port another program holds ends so that its system
// does not start it again and again: with ExitPortHeld for systemd's
// RestartPreventExitStatus, and without an error for launchd, which starts
// an agent again only after one. Both say whose port it is in their log. An
// unknown service is refused before the server starts.
func TestServeServiceFlag(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if got := e.fails("serve", "--service", "nope"); got != "spiffa: unknown service manager \"nope\" (systemd or launchd)\n" {
		t.Errorf("--service nope: %q", got)
	}
	if h := e.health(); h != nil {
		t.Errorf("--service nope started %+v", h)
	}

	ln := e.listen()
	other := &http.Server{Handler: http.NotFoundHandler()}
	go func() { _ = other.Serve(ln) }()
	defer other.Close()
	held := e.url() + " is another program; set SPIFFA_PORT to a free port"
	if got := e.exits(install.ExitPortHeld, "serve", "--service", "systemd"); got != "spiffa: "+held+"\n" {
		t.Errorf("systemd's spiffa serve: %q, want %q", got, held)
	}
	// launchd writes an agent's output to server.log
	path := filepath.Join(t.TempDir(), "server.log")
	log, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	cmd := e.command("serve", "--service", "launchd")
	cmd.Stdout, cmd.Stderr = log, log
	err = cmd.Run()
	log.Close()
	if said, _ := os.ReadFile(path); err != nil || string(said) != "the server does not run: "+held+"\n" {
		t.Errorf("launchd's spiffa serve: %v, %q; want no error and a log that says %q", err, said, held)
	}
}

// unit is spiffa install's unit for an env's server, and a systemctl that runs
// it, as systemd does.
type unit struct {
	*env
	// program is what the unit runs, a link, and file the unit's.
	program, file string
	pidFile       string
	calls         string
	seen          int
}

// withUnit puts spiffa install's unit in a home folder of the test's, for the
// server of e, whose home moves there, and in e.bin a systemctl that knows it.
// systemdOnly skips a test of the systemd unit that spiffa install writes,
// which it does on Linux alone.
func systemdOnly(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("spiffa install writes a systemd unit on Linux alone")
	}
}

func (e *env) withUnit() *unit {
	e.t.Helper()
	testenv.SkipOnWindows(e.t, "fakes systemctl with a POSIX shell script")
	// the unit names the port, so a server start that loses it fails the
	// test rather than move to a port the unit does not serve
	e.pinned = true
	home := e.t.TempDir()
	e.home = filepath.Join(home, ".spiffa")
	u := &unit{program: filepath.Join(home, ".local", "bin", "spiffa"), file: filepath.Join(home, ".config", "systemd", "user", "spiffa.service"),
		calls: filepath.Join(e.bin, "systemctl-calls"), pidFile: filepath.Join(e.bin, "unit.pid")}
	exe, err := os.Executable()
	if err != nil {
		e.t.Fatal(err)
	}
	e.record(u.file)
	if err := errors.Join(os.MkdirAll(filepath.Dir(u.program), 0o755), os.Symlink(exe, u.program)); err != nil {
		e.t.Fatal(err)
	}
	// systemctl --user for spiffa.service, which runs this program as the unit
	// does, and again whenever it ends, as with Restart=always, until it is told
	// to stop it; it notes what it is told to do
	script := `#!/bin/sh
pidfile='` + u.pidFile + `'
stop() {
	loop=$(cat "$pidfile.loop" 2>/dev/null)
	rm -f "$pidfile.on"
	# the server that the loop runs, also one it starts just now: the loop ends
	# once its server has, as nothing tells it to start another
	killed= i=0
	while [ -n "$loop" ] && kill -0 "$loop" 2>/dev/null && [ $i -lt 400 ]; do
		pid=$(cat "$pidfile" 2>/dev/null)
		if [ -n "$pid" ] && [ "$pid" != "$killed" ]; then kill "$pid" 2>/dev/null; killed=$pid; fi
		sleep 0.05; i=$((i+1))
	done
	rm -f "$pidfile" "$pidfile.loop"
}
start() {
	[ -f "$pidfile.on" ] && return 0
	echo $$ > "$pidfile.on"
	( run "$$" ) > /dev/null 2>&1 < /dev/null &
	echo $! > "$pidfile.loop"
}
# run is what systemd does of the start that the process $1 was told of: it
# notes each server it starts before it waits for it, so that a stop finds it
run() {
	while [ "$(cat "$pidfile.on" 2>/dev/null)" = "$1" ]; do
		SPIFFA_HOME='` + e.home + `' SPIFFA_PORT='` + strconv.Itoa(e.port) + `' '` + u.program + `' serve --service systemd >> '` + filepath.Join(e.home, "server.log") + `' 2>&1 &
		echo $! > "$pidfile"
		wait $!
		[ $? -eq 78 ] && rm -f "$pidfile.on"
		sleep 0.2
	done
}
case "$*" in
"--user show-environment") exit 0 ;;
"--user show --property=FragmentPath spiffa.service") echo 'FragmentPath=` + u.file + `'; exit 0 ;;
"--user show --property=FragmentPath spiffa-tunnel.service") echo 'FragmentPath='; exit 0 ;;
"--user show --property=LoadState,ActiveState,SubState spiffa.service")
	# asked while a start takes its time
	printf 'LoadState=loaded\nActiveState=active\nSubState=running\n'; exit 0 ;;
esac
echo "$*" >> '` + u.calls + `'
case "$*" in
"--user start spiffa.service") start ;;
"--user restart spiffa.service") stop; start ;;
"--user stop spiffa.service") stop ;;
"--user disable --now spiffa.service") stop ;;
"--user daemon-reload") ;;
"--user enable --now spiffa.service") start ;;
*) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(e.bin, "systemctl"), []byte(script), 0o755); err != nil {
		e.t.Fatal(err)
	}
	u.env = e.with("HOME=" + home)
	e.t.Cleanup(func() {
		u.run("stop")
		// and whatever a test left for systemd to start again
		_ = exec.Command(filepath.Join(e.bin, "systemctl"), "--user", "stop", "spiffa.service").Run()
	})
	return u
}

// record writes file, the unit of e's home and port, and the install.json in
// that home which lists it.
func (e *env) record(file string) {
	e.t.Helper()
	text := "[Service]\nEnvironment=SPIFFA_HOME=" + e.home + "\nEnvironment=SPIFFA_PORT=" + strconv.Itoa(e.port) + "\n"
	record, err := json.Marshal(map[string]any{"items": []map[string]string{{"kind": "systemd-unit", "path": file, "content": text}}})
	if err != nil {
		e.t.Fatal(err)
	}
	for path, content := range map[string]string{file: text, filepath.Join(e.home, "install.json"): string(record)} {
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(content), 0o600)); err != nil {
			e.t.Fatal(err)
		}
	}
}

// told is what systemctl was told to do since the last wantCalls.
func (u *unit) told() []string {
	data, _ := os.ReadFile(u.calls)
	if len(data) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")[u.seen:]
}

// wantCalls checks what systemctl was told to do since the last call.
func (u *unit) wantCalls(what string, want ...string) {
	u.t.Helper()
	got := u.told()
	u.seen += len(got)
	if !slices.Equal(got, want) {
		u.t.Errorf("%s ran systemctl %q, want %q", what, got, want)
	}
}

// pid is the process the unit runs, 0 for none.
func (u *unit) pid() int {
	data, _ := os.ReadFile(u.pidFile)
	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	return pid
}

// With spiffa install's unit serving the home's .spiffa and running this
// program, a command has systemd start the server, or restart it when
// another version answers, and spiffa stop stops the unit. A command of a
// program the unit does not run starts a server of its own, which spiffa stop
// stops too.
func TestCommandsRunTheServerThroughTheInstalledUnit(t *testing.T) {
	u := newEnv(t).withUnit()

	u.version = "0.0.9"
	u.ok("list")
	u.wantCalls("spiffa list with nothing running", "--user start spiffa.service")
	if h := u.health(); h == nil || h.Version != "0.0.9" || h.PID != u.pid() {
		t.Errorf("the server is %+v, want the unit's %d", h, u.pid())
	}
	u.version = "1.0.0"
	u.ok("list")
	u.wantCalls("spiffa list of a new version", "--user restart spiffa.service")
	if h := u.health(); h == nil || h.Version != "1.0.0" || h.PID != u.pid() {
		t.Errorf("the server is %+v, want the unit's %d", h, u.pid())
	}
	u.ok("list")
	u.wantCalls("spiffa list with its version running")
	if out := u.ok("stop"); out != "stopped spiffa.service\n" {
		t.Errorf("spiffa stop: %q", out)
	}
	u.wantCalls("spiffa stop", "--user stop spiffa.service")
	if h := u.health(); h != nil {
		t.Errorf("after spiffa stop the server is %+v", h)
	}

	// a program the unit does not run
	if err := os.Remove(u.program); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(u.bin, "systemctl"), u.program); err != nil {
		t.Fatal(err)
	}
	u.ok("list")
	u.wantCalls("spiffa list of a program the unit does not run")
	if h := u.health(); h == nil || h.Version != "1.0.0" {
		t.Errorf("the server is %+v, want its own", h)
	}
	if out := u.ok("stop"); out != "stopped\n" {
		t.Errorf("spiffa stop: %q", out)
	}
	u.wantCalls("spiffa stop", "--user stop spiffa.service")
	if h := u.health(); h != nil {
		t.Errorf("after spiffa stop the server is %+v", h)
	}
}

// The server of a process holds its home's lock file open, by which install
// tells whose server a service runs, also once the folder has another name.
func TestAServerHasItsHomesLockOpen(t *testing.T) {
	testenv.SkipOnWindows(t, "Windows has no such service")
	t.Parallel()
	e := newEnv(t)
	e.ok("list")
	h := e.health()
	copied, moved := filepath.Join(t.TempDir(), "lock"), e.home+" moved"
	if err := os.WriteFile(copied, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if h == nil || !proc.HasOpen(h.PID, filepath.Join(e.home, "lock")) || proc.HasOpen(h.PID, copied) {
		t.Fatalf("the server %+v has its home's lock open: not so, or a copy's", h)
	}
	if err := os.Rename(e.home, moved); err != nil {
		t.Fatal(err)
	}
	if !proc.HasOpen(h.PID, filepath.Join(moved, "lock")) {
		t.Error("the lock of a home that was renamed is not the server's any more")
	}
	if err := os.Rename(moved, e.home); err != nil {
		t.Fatal(err)
	}
	e.ok("stop")
	derivetest.Eventually(t, "the server to end", func() bool { return !proc.HasOpen(h.PID, filepath.Join(e.home, "lock")) })
}

// Where the service's manager cannot be reached, as from a shell without the
// user's bus, a command starts a server of its own, and replaces one of
// another version, rather than fail; spiffa stop stops it. A server that
// systemd runs it cannot stop from there, as systemd would start it again,
// and says so.
func TestCommandsWithoutTheServicesManager(t *testing.T) {
	testenv.SkipOnWindows(t, "Windows has no systemd")
	e := newEnv(t)
	e.pinned = true // the unit names the port
	home := t.TempDir()
	e.home = filepath.Join(home, ".spiffa")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// spiffa install's unit runs this program; the env's systemctl refuses
	// every call, as one without a bus does
	unitFile := filepath.Join(home, ".config", "systemd", "user", "spiffa.service")
	unit := "[Service]\nEnvironment=SPIFFA_HOME=" + e.home + "\nEnvironment=SPIFFA_PORT=" + strconv.Itoa(e.port) + "\n"
	record, err := json.Marshal(map[string]any{"items": []map[string]string{{"kind": "systemd-unit", "path": unitFile, "content": unit, "program": exe}}})
	if err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{unitFile: unit, filepath.Join(e.home, "install.json"): string(record)} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	u := e.with("HOME=" + home)
	t.Cleanup(func() { u.run("stop") })

	u.version = "0.0.9"
	u.ok("list")
	older := e.health()
	if older == nil || older.Log != filepath.Join(e.home, "server.log") {
		t.Fatalf("the server is %+v, want one the command started", older)
	}
	u.version = "1.0.0"
	u.ok("start")
	if h := e.health(); h == nil || h.Version != "1.0.0" || h.PID == older.PID {
		t.Errorf("the server is %+v, want this version's in place of %+v", h, older)
	}
	if out := u.ok("stop"); out != "stopped\n" {
		t.Errorf("spiffa stop: %q", out)
	}
	if h := e.health(); h != nil {
		t.Errorf("after spiffa stop the server is %+v", h)
	}

	// systemd's own, started where its bus was
	cmd := u.command("serve", "--service", "systemd")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	for until := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if h := e.health(); h != nil && h.PID == cmd.Process.Pid {
			break
		}
		if time.Now().After(until) {
			t.Fatal("systemd's spiffa serve does not answer")
		}
	}
	if got := u.fails("stop"); !strings.Contains(got, "systemd runs the server, and cannot be reached from here to stop it") || !strings.Contains(got, "no systemctl in this test") {
		t.Errorf("spiffa stop of systemd's server: %q", got)
	}
	if h := e.health(); h == nil || h.PID != cmd.Process.Pid {
		t.Errorf("after a stop that cannot, the server is %+v, want systemd's still", h)
	}
}

// A server whose binary is in no checkout unpacks the tools of derived files
// it holds into its home, unless SPIFFA_DERIVE names others. One that cannot
// says so in its log, and serves.
func TestServeUnpacksTheTools(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name            string
		others, blocked bool
	}{{name: "its own"}, {name: "SPIFFA_DERIVE's", others: true}, {name: "no room for them", blocked: true}} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			tools := filepath.Join(e.home, "tools")
			if c.others {
				e.vars = append(e.vars, "SPIFFA_DERIVE="+t.TempDir())
			}
			if c.blocked {
				// a file where the tools' folder goes
				if err := os.MkdirAll(e.home, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(tools, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			e.ok("start")
			_, err := os.Stat(filepath.Join(tools, "derive", "stats.mjs"))
			if unpacked := !c.others && !c.blocked; (err == nil) != unpacked {
				t.Errorf("tools/derive/stats.mjs: %v, want it there %v", err, unpacked)
			}
			log, _ := os.ReadFile(filepath.Join(e.home, "server.log"))
			if said := strings.Contains(string(log), "unpacking the thumbnail tools into "+filepath.Join(tools, "derive")); said != c.blocked {
				t.Errorf("server.log says that it could not unpack the tools: %v, want %v\n%s", said, c.blocked, log)
			}
		})
	}
}

// A server that cannot even mark the tools' folder as unfinished, as one it
// may not write to, runs none of the tools in it, though they look whole:
// they are another version's.
func TestServeRunsNoToolsItCouldNotUnpack(t *testing.T) {
	testenv.SkipOnWindows(t, "a folder's mode does not keep its owner from writing to it there")
	if os.Getuid() == 0 {
		t.Skip("root writes into every folder")
	}
	t.Parallel()
	e := newEnv(t)
	box := filepath.Join(derivetest.Fixtures(t), "box.glb")
	e.publishFrom(filepath.Dir(box))
	e.vars = append(e.vars, "SPIFFA_DERIVE_LANES=gltf")
	// an older version's, whole, with its packages
	folder := filepath.Join(e.home, "tools", "derive")
	for _, name := range []string{"package-lock.json", "stats.mjs", "node_modules/.package-lock.json"} {
		path := filepath.Join(folder, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(folder, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(folder, 0o700) })

	e.ok("publish", "box", "--kind", "model", "--file", "model="+box)
	data, err := os.ReadFile(box)
	if err != nil {
		t.Fatal(err)
	}
	route := fmt.Sprintf("/api/derivatives/model-stats/%x", sha256.Sum256(data))
	var stats []api.Derivative
	derivetest.Eventually(t, "the stats to end", func() bool {
		e.call(http.MethodGet, route, nil, &stats)
		return len(stats) == 1 && (stats[0].State == "failed" || stats[0].State == "done")
	})
	if stats[0].State != "failed" || !strings.Contains(stats[0].Error, "Spiffa could not unpack them, and its log says why") {
		t.Errorf("the stats by tools of another version: %+v, want them refused", stats[0])
	}
	if log, _ := os.ReadFile(filepath.Join(e.home, "server.log")); !strings.Contains(string(log), "unpacking the thumbnail tools into "+folder) || !strings.Contains(string(log), "permission denied") {
		t.Errorf("server.log does not say why:\n%s", log)
	}
}

// A server clears the scratch a killed server left in tmp/ before it opens
// the database, and leaves the rest of tmp/ as it is. A build's folder,
// the snapshot it runs on, goes once the build lane starts, unless its
// build is queued.
func TestServeClearsScratch(t *testing.T) {
	e := newEnv(t)
	tmp := filepath.Join(e.home, "tmp")
	for _, dir := range []string{"derive-x", "build-y"} {
		if err := os.MkdirAll(filepath.Join(tmp, dir, "part"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmp, dir, "part", "out.glb"), []byte("half"), 0o444); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{"ingest-z", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(tmp, file), []byte("half"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	e.ok("list")
	for _, name := range []string{"derive-x", "ingest-z"} {
		if _, err := os.Lstat(filepath.Join(tmp, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("tmp/%s after the server started: %v, want it gone", name, err)
		}
	}
	for until := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		_, err := os.Lstat(filepath.Join(tmp, "build-y"))
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("tmp/build-y 5 s after the server started: %v, want it gone", err)
		}
	}
	if _, err := os.Stat(filepath.Join(tmp, "notes.txt")); err != nil {
		t.Errorf("tmp/notes.txt after the server started: %v, want it kept", err)
	}
}

// A server keeps the partial uploads as it starts, so an upload resumes
// after a restart, while it clears the scratch beside them.
func TestServeKeepsUploads(t *testing.T) {
	e := newEnv(t)
	tmp := filepath.Join(e.home, "tmp")
	uploads := filepath.Join(tmp, "uploads")
	if err := os.MkdirAll(uploads, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(uploads, "x"), filepath.Join(uploads, "x.info"), filepath.Join(tmp, "ingest-z")} {
		if err := os.WriteFile(path, []byte("half"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	e.ok("list")
	for _, name := range []string{"x", "x.info"} {
		if _, err := os.Stat(filepath.Join(uploads, name)); err != nil {
			t.Errorf("tmp/uploads/%s after the server started: %v, want it kept", name, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(tmp, "ingest-z")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("tmp/ingest-z after the server started: %v, want it gone", err)
	}
}

// A server holds its home's lock while it runs, and one that starts waits
// for it before it clears tmp/ and opens the database, as a server it took
// over from may still finish its requests and stop its queue: one server
// owns the home.
func TestServeWaitsForTheHomeLock(t *testing.T) {
	e := newEnv(t)
	scratch := filepath.Join(e.home, "tmp", "derive-x")
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		t.Fatal(err)
	}
	// the server before it, which let go of the port, holds the home still
	letGo, err := filelock.Lock(context.Background(), filepath.Join(e.home, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer letGo()
	cmd := e.command("serve")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		select {
		case <-done:
		default:
			_ = cmd.Process.Kill()
			<-done
		}
	})
	time.Sleep(time.Second) // time enough to clear tmp/ and open the database
	if _, err := os.Stat(scratch); err != nil {
		t.Errorf("tmp/derive-x while the home's lock is held: %v, want it kept\n%s", err, out.String())
	}
	if _, err := os.Stat(filepath.Join(e.home, "spiffa.db")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("spiffa.db while the home's lock is held: %v, want it unopened", err)
	}

	letGo()
	for until := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if h := e.health(); h != nil && h.PID == cmd.Process.Pid {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("the server is %+v, not the one that waited: %s", e.health(), out.String())
		}
	}
	if _, err := os.Stat(scratch); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("tmp/derive-x once the server runs: %v, want it gone", err)
	}
	// it holds the lock now: one try finds it held
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if again, err := filelock.Lock(ended, filepath.Join(e.home, "lock")); !errors.Is(err, context.Canceled) {
		if err == nil {
			again()
		}
		t.Errorf("locking the home of a running server: %v, want it held", err)
	}
	e.ok("stop")
	if err := <-done; err != nil {
		t.Errorf("spiffa serve: %v\n%s", err, out.String())
	}
	done <- nil // for the cleanup
}

// A server that is asked to stop before it migrates its database leaves the
// database as it is, for the next one: it begins nothing then that nobody may
// cut short.
func TestAStoppedServerBeginsNoMigration(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.ok("list")
	e.ok("stop")
	// it has the home, and its database, until it has ended, after its port is
	// free
	unlock, err := filelock.Lock(t.Context(), filepath.Join(e.home, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(e.home, "spiffa.db"))+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, do := range []string{"PRAGMA journal_mode=DELETE",
		// its last migration is to be run again, as after an update
		"DELETE FROM goose_db_version WHERE version_id = (SELECT max(version_id) FROM goose_db_version)",
		// and the server that starts waits for it
		"BEGIN EXCLUSIVE"} {
		if _, err := db.ExecContext(t.Context(), do); err != nil {
			t.Fatal(err)
		}
	}
	cmd := e.command("serve")
	var said lockedBuffer
	cmd.Stdout, cmd.Stderr = &said, &said
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	// which it takes just before it opens the database
	derivetest.Eventually(t, "the server to take the remote address", func() bool {
		conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(e.tunnelPort), time.Second)
		if err == nil {
			conn.Close()
		}
		return err == nil
	})
	if runtime.GOOS == "windows" {
		time.Sleep(300 * time.Millisecond) // which does not tell what a process has open
	} else {
		derivetest.Eventually(t, "the server to open the database", func() bool {
			return proc.HasOpen(cmd.Process.Pid, filepath.Join(e.home, "spiffa.db"))
		})
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, e.url()+"/api/shutdown", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Spiffa", "1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if _, err := db.ExecContext(t.Context(), "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ended:
		if err != nil || said.String() != "" {
			t.Errorf("the server ended with %v and said %q, want nothing", err, said.String())
		}
	case <-time.After(2 * time.Minute):
		_ = cmd.Process.Kill()
		t.Fatalf("it had not ended after 2 minutes: %v, %q", <-ended, said.String())
	}
	if snapshots, _ := filepath.Glob(filepath.Join(e.home, "snapshots", "*")); len(snapshots) > 0 {
		t.Errorf("it began to migrate: %q", snapshots)
	}
}

// The process of a server that was asked to stop ends with 0, also when a
// request was still under way as its time ran out, and says what it cut.
func TestAServerThatIsStoppedEndsWell(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cmd := e.command("serve")
	var said lockedBuffer
	cmd.Stdout, cmd.Stderr = &said, &said
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	derivetest.Eventually(t, "the server", func() bool { return e.health() != nil })
	conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(e.port))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// its body never comes
	if _, err := fmt.Fprintf(conn, "POST /api/assets HTTP/1.1\r\nHost: 127.0.0.1:%d\r\nX-Spiffa: 1\r\nContent-Type: application/json\r\nContent-Length: 9\r\n\r\n", e.port); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	e.ok("stop")
	select {
	case err := <-ended:
		if err != nil || !strings.Contains(said.String(), `was cut: POST "/api/assets"`) {
			t.Errorf("the server ended with %v, and said\n%s", err, said.String())
		}
	case <-time.After(30 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("the server had not ended after 30 s: %v", <-ended)
	}
}

// A home that is named through a link is the same home: its server is this
// command's, whichever name it was started by.
func TestAHomeNamedThroughALink(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.ok("list")
	h := e.health()
	link := filepath.Join(t.TempDir(), "link")
	if err := links.Dir(e.home, link); err != nil {
		t.Fatal(err)
	}
	linked := e.with("SPIFFA_HOME=" + link)
	for _, args := range [][]string{{"list"}, {"status"}, {"start"}} {
		if _, said, code := linked.run(args...); code != 0 {
			t.Errorf("spiffa %s with the home named through a link: exit %d, %q", args[0], code, said)
		}
	}
	if now := e.health(); h == nil || now == nil || now.PID != h.PID {
		t.Errorf("the server is %+v, was %+v", now, h)
	}
	if out, said, code := linked.run("stop"); code != 0 || out != "stopped\n" {
		t.Errorf("stop: exit %d, %q, %q", code, out, said)
	}
}
