package client_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/client"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/svc"
	"github.com/spiffa/spiffa/internal/testenv"
)

// TestMain lets the test binary stand in for systemctl, which notes what it
// is told to do in the file SPIFFA_FAKE_CALLS names, and fails at it with
// SPIFFA_FAKE_FAILS set. Asked for a unit's file, it says SPIFFA_FAKE_UNIT, and
// for its state SPIFFA_FAKE_STATE, else that it runs.
func TestMain(m *testing.M) {
	testenv.Dispatch(map[string]func(args []string) int{"sleeper": func([]string) int { time.Sleep(time.Minute); return 0 }, "systemctl": func(args []string) int {
		if slices.Contains(args, "show-environment") {
			return 0
		}
		if slices.Contains(args, "show") {
			fmt.Println("FragmentPath=" + os.Getenv("SPIFFA_FAKE_UNIT") + "\n" + cmp.Or(os.Getenv("SPIFFA_FAKE_STATE"), "LoadState=loaded\nActiveState=active\nSubState=running"))
			return 0
		}
		f, err := os.OpenFile(os.Getenv("SPIFFA_FAKE_CALLS"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err == nil {
			_, err = f.WriteString(strings.Join(args, " ") + "\n")
			f.Close()
		}
		if err != nil {
			return 3
		}
		if os.Getenv("SPIFFA_FAKE_FAILS") != "" {
			fmt.Fprintln(os.Stderr, "Job for spiffa.service failed.")
			return 1
		}
		return 0
	}})
	os.Exit(m.Run())
}

// A command of the program the service runs has the service started, or
// restarted in place of another version's server, rather than start one of
// its own; a command of any other program leaves the service alone.
func TestEnsureStartsTheService(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	testenv.FakeProgram(t, bin, "systemctl")
	t.Setenv("PATH", bin)
	for _, c := range []struct {
		name, running, want string
		ensure              func(*client.Client, context.Context) error
		program             string
	}{
		{"with nothing running", "", "--user start spiffa.service\n", (*client.Client).Ensure, exe},
		{"with another version running", "0.9.0", "--user restart spiffa.service\n", (*client.Client).Ensure, exe},
		{"with its version running", "1.0.0", "", (*client.Client).Ensure, exe},
		{"of any version with nothing running", "", "--user start spiffa.service\n", (*client.Client).EnsureAny, exe},
		{"of any version with another running", "0.9.0", "", (*client.Client).EnsureAny, exe},
		{"of any version by the service of another program", "", "--user start spiffa.service\n", (*client.Client).EnsureAny, bin},
	} {
		t.Run(c.name, func(t *testing.T) {
			calls := filepath.Join(t.TempDir(), "calls")
			t.Setenv("SPIFFA_FAKE_CALLS", calls)
			cfg := config.Config{Version: "1.0.0", Host: "127.0.0.1", Home: t.TempDir()}
			// the server on the port: c.running until systemctl has run, then
			// the service's
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				version := c.running
				if _, err := os.Stat(calls); err == nil {
					version = cfg.Version
				}
				if version == "" {
					panic(http.ErrAbortHandler) // nothing answers
				}
				_ = json.NewEncoder(w).Encode(api.Health{OK: true, Version: version, PID: 4242, Home: cfg.Home})
			}))
			defer server.Close()
			cfg.Port = server.Listener.Addr().(*net.TCPAddr).Port
			spiffa := client.New(cfg)
			spiffa.UseService(svc.Service{Kind: svc.Systemd, Name: "spiffa.service", Program: c.program})
			if err := c.ensure(spiffa, t.Context()); err != nil {
				t.Errorf("Ensure: %v", err)
			}
			if got, _ := os.ReadFile(calls); string(got) != c.want {
				t.Errorf("Ensure ran systemctl %q, want %q", got, c.want)
			}
		})
	}
}

// A server that did not stop is named by the pid its health reported, in
// the command that stops it on this OS: no lsof, which Windows and many
// Linux installs lack.
func TestDidNotStopNamesThePID(t *testing.T) {
	c := client.New(config.Config{Host: "127.0.0.1", Port: 47531})
	err := c.DidNotStop(&api.Health{Version: "0.9.0", PID: 4242})
	want := "stop it with: kill 4242"
	if runtime.GOOS == "windows" {
		want = "stop it with: taskkill /PID 4242 /F"
	}
	if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "lsof") ||
		!strings.Contains(err.Error(), "the server 0.9.0 on http://127.0.0.1:47531 did not stop") {
		t.Errorf("DidNotStop: %v, want the server, its address and %q", err, want)
	}
}

// fakeServer is the server on a port: what h answers then, nothing for nil.
// It returns the client's Config for it.
func fakeServer(t *testing.T, home string, h func(r *http.Request) *api.Health) config.Config {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		is := h(r)
		if is == nil {
			panic(http.ErrAbortHandler) // nothing answers
		}
		if is.Starting {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(is)
	}))
	t.Cleanup(server.Close)
	return config.Config{Version: "1.0.0", Host: "127.0.0.1", Home: home, Port: server.Listener.Addr().(*net.TCPAddr).Port}
}

// A server that never gets ready is an error in the end, which says how long
// it was waited for, where its log is and how to stop it; nothing stops it,
// and no other is started beside it.
func TestAServerThatHangsInItsStart(t *testing.T) {
	t.Cleanup(client.SetStartWait(1500 * time.Millisecond))
	home := t.TempDir()
	var mu sync.Mutex
	var asked []string
	cfg := fakeServer(t, home, func(r *http.Request) *api.Health {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, r.Method+" "+r.URL.Path)
		return &api.Health{Starting: true, Version: "0.9.0", PID: 4242, Home: home, Log: "its log"}
	})
	spiffa := client.New(cfg)
	var told []string
	spiffa.Notify(func(what string) { told = append(told, what) })
	err := spiffa.Ensure(t.Context())
	if err == nil || !regexp.MustCompile(`^Spiffa \(pid 4242\) has been starting for [12]s and is not ready; see its log; spiffa stop ends it$`).MatchString(err.Error()) {
		t.Errorf("Ensure: %v", err)
	}
	if want := []string{"Spiffa is starting; waiting until it is ready (its log: its log; spiffa stop ends it)"}; !slices.Equal(told, want) {
		t.Errorf("the user was told %q, want %q", told, want)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, what := range asked {
		if what != "GET /api/health" {
			t.Errorf("the server that starts was sent %s", what)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "server.log")); err == nil {
		t.Error("another server was started beside it")
	}
}

// An answer that says it is starting is a Spiffa's only where it is one:
// another program's is refused as any other answer of it is, at once.
func TestAnotherProgramThatIsUnavailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"version":"3.2","status":"starting"}`))
	}))
	defer server.Close()
	cfg := config.Config{Version: "1.0.0", Host: "127.0.0.1", Home: t.TempDir(), Port: server.Listener.Addr().(*net.TCPAddr).Port}
	began := time.Now()
	if err := client.New(cfg).Ensure(t.Context()); err == nil || err.Error() != cfg.URL()+" is another program; set SPIFFA_PORT to a free port" {
		t.Errorf("Ensure: %v", err)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("it took %s to say so", took)
	}
}

// The server that the service runs for this home is restarted through the
// service, also by a copy of Spiffa that the service does not run, and is
// back once another process answers. Where the manager runs another home's
// service under that name, it is told nothing; where the service does not
// come back, Restart says that Spiffa is stopped, and not that it restarted.
func TestRestartOfTheService(t *testing.T) {
	bin := t.TempDir()
	testenv.FakeProgram(t, bin, "systemctl")
	t.Setenv("PATH", bin)
	folder := t.TempDir()
	unit, others := filepath.Join(folder, "spiffa.service"), filepath.Join(folder, "others.service")
	for _, path := range []string{unit, others} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name, loaded, fails string
		calls               string
		restarted           bool
		err                 string
	}{
		{"the home's, run by another copy", unit, "", "--user restart spiffa.service\n", true, ""},
		{"the home's, which does not start", unit, "1", "--user restart spiffa.service\n", false, "Spiffa is stopped: run spiffa start (systemctl --user restart spiffa.service: exit status 1: Job for spiffa.service failed.)"},
		{"another home's", others, "", "", false, "the server 1.0.0 on "},
	} {
		t.Run(c.name, func(t *testing.T) {
			calls := filepath.Join(t.TempDir(), "calls")
			t.Setenv("SPIFFA_FAKE_CALLS", calls)
			t.Setenv("SPIFFA_FAKE_UNIT", c.loaded)
			t.Setenv("SPIFFA_FAKE_FAILS", c.fails)
			home := t.TempDir()
			cfg := fakeServer(t, home, func(*http.Request) *api.Health {
				h := &api.Health{OK: true, Version: "1.0.0", PID: 4242, Home: home}
				if _, err := os.Stat(calls); err == nil {
					if c.fails != "" {
						return nil
					}
					h.PID = 4343
				}
				return h
			})
			spiffa := client.New(cfg)
			spiffa.UseService(svc.Service{Kind: svc.Systemd, Name: "spiffa.service", Program: filepath.Join(bin, "another-spiffa"), File: unit})
			restarted, err := spiffa.Restart(t.Context())
			if restarted != c.restarted {
				t.Errorf("Restart says it restarted: %v, want %v", restarted, c.restarted)
			}
			if c.err == "" && err != nil || c.err != "" && (err == nil || !strings.HasPrefix(err.Error(), c.err)) {
				t.Errorf("Restart: %v, want %q", err, c.err)
			}
			if stopped := errors.Is(err, client.ErrStopped); stopped != (c.fails != "") {
				t.Errorf("Restart says that Spiffa is stopped: %v", stopped)
			}
			if got, _ := os.ReadFile(calls); string(got) != c.calls {
				t.Errorf("Restart ran systemctl %q, want %q", got, c.calls)
			}
		})
	}
}

// sleeper is a process of the test's own, which ends when the test does.
func sleeper(t *testing.T, args ...string) *os.Process {
	t.Helper()
	cmd := exec.Command(testenv.FakeProgram(t, t.TempDir(), "sleeper"), args...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { _ = cmd.Wait(); close(ended) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-ended })
	return cmd.Process
}

// A server that starts is ended by its own shutdown. While it migrates its
// database it is waited for, which is said; one that does not end in its time
// otherwise is killed for good, when it is this home's server as that noted
// itself: what answers on the port may name any process for its own.
func TestEndStart(t *testing.T) {
	t.Cleanup(client.SetEndWait(time.Second))
	for _, c := range []struct {
		name string
		// ends tells how long after it was asked to stop the server ends by
		// itself, and migrates how long of that it migrates; 0 is never.
		ends, migrates time.Duration
		// noted is the file in the home that names the process, "" for none, and
		// port how far from the server's the port is that it names.
		noted  string
		port   int
		killed bool
		told   []string
		err    string
	}{
		{"at once", 100 * time.Millisecond, 0, "", 0, false, nil, ""},
		{"after its migration", 2500 * time.Millisecond, 2500 * time.Millisecond, "", 0, false,
			[]string{"Spiffa is migrating its database, which is not cut short: waiting until that is done"}, ""},
		{"never", 0, 0, "server.json", 0, true, nil, ""},
		{"never, before it has the home", 0, 0, "starting.json", 0, true, nil, ""},
		{"never, and nothing proves whose it is", 0, 0, "", 0, false, nil, "did not stop"},
		{"never, and another port's server noted itself", 0, 0, "server.json", 1, false, nil, "did not stop"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			process := sleeper(t, "serve")
			home := t.TempDir()
			var asked atomic.Int64
			since := func() time.Duration {
				if at := asked.Load(); at > 0 {
					return time.Since(time.Unix(0, at))
				}
				return 0
			}
			cfg := fakeServer(t, home, func(r *http.Request) *api.Health {
				if r.Method == http.MethodPost && r.URL.Path == "/api/shutdown" {
					asked.Store(time.Now().UnixNano())
					return &api.Health{OK: true}
				}
				if c.ends > 0 && since() >= c.ends || !proc.Alive(process.Pid) {
					return nil
				}
				return &api.Health{Starting: true, Migrating: since() < c.migrates, Version: "1.0.0", PID: process.Pid, Home: home, Log: "its log"}
			})
			if c.noted != "" {
				note(t, home, c.noted, process.Pid, cfg.Port+c.port)
			}
			spiffa := client.New(cfg)
			var told []string
			spiffa.Notify(func(what string) { told = append(told, what) })
			h, err := spiffa.Running(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			killed, err := spiffa.EndStart(t.Context(), h)
			if killed != c.killed || !slices.Equal(told, c.told) || (err == nil) != (c.err == "") || err != nil && !strings.Contains(err.Error(), c.err) {
				t.Errorf("EndStart: killed %t, %v, told %q; want %t, %q and %q", killed, err, told, c.killed, c.err, c.told)
			}
			if proc.Alive(process.Pid) == c.killed {
				t.Errorf("the process is alive: %t", !c.killed)
			}
		})
	}
}

// note has the file name in the home say that the process pid is its server,
// on port.
func note(t *testing.T, home, name string, pid, port int) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, name), []byte(fmt.Sprintf(`{"pid":%d,"port":%d}`, pid, port)), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A process that the system has for itself is never named for a server's, nor
// told to be ended: kill 0 ends all that the shell started.
func TestNoServerIsTheSystemsProcess(t *testing.T) {
	t.Cleanup(client.SetEndWait(200 * time.Millisecond))
	for _, pid := range []int{-1, 0, 1} {
		home := t.TempDir()
		cfg := fakeServer(t, home, func(*http.Request) *api.Health {
			return &api.Health{Starting: true, Version: "0.9.0", PID: pid, Home: home, Log: "its log"}
		})
		note(t, home, "server.json", pid, cfg.Port)
		c := client.New(cfg)
		h := &api.Health{Starting: true, Version: "0.9.0", PID: pid, Home: home, Log: "its log"}
		killed, err := c.EndStart(t.Context(), h)
		for _, err := range []error{err, c.DidNotStop(h)} {
			if killed || err == nil || !strings.HasSuffix(err.Error(), " did not stop: end it yourself") || strings.Contains(err.Error(), "pid") {
				t.Errorf("with pid %d: killed %t, %v; want no process named", pid, killed, err)
			}
		}
	}
}

// The note of where this home's server runs counts only while that server
// answers there, with its home and its process: an old one, whose port another
// program has since, leads nowhere, and that program is asked for nothing else.
func TestWhere(t *testing.T) {
	home, other := t.TempDir(), t.TempDir()
	for what, c := range map[string]struct {
		noted int
		says  *api.Health
		moved bool
	}{
		"this home's server":           {4242, &api.Health{OK: true, Version: "0.9.0", PID: 4242, Home: home}, true},
		"it, as it starts":             {4242, &api.Health{Starting: true, Version: "0.9.0", PID: 4242, Home: home}, true},
		"another process of this home": {4242, &api.Health{OK: true, Version: "0.9.0", PID: 4243, Home: home}, false},
		"another home's server":        {4242, &api.Health{OK: true, Version: "0.9.0", PID: 4242, Home: other}, false},
		"one that names no home":       {4242, &api.Health{OK: true, Version: "0.9.0", PID: 4242}, false},
		"a program that is no Spiffa":  {4242, &api.Health{OK: true}, false},
		"nothing":                      {4242, nil, false},
		"a note of no process":         {0, &api.Health{OK: true, Version: "0.9.0", Home: home}, false},
		"a note of the system's":       {1, &api.Health{OK: true, Version: "0.9.0", PID: 1, Home: home}, false},
	} {
		for _, file := range []string{"server.json", "starting.json"} {
			var asked atomic.Pointer[string]
			at := fakeServer(t, home, func(r *http.Request) *api.Health {
				if r.Method != http.MethodGet || r.URL.Path != "/api/health" {
					what := r.Method + " " + r.URL.Path
					asked.Store(&what)
				}
				return c.says
			})
			for _, name := range []string{"server.json", "starting.json"} {
				_ = os.Remove(filepath.Join(home, name))
			}
			note(t, home, file, c.noted, at.Port)
			settings := at
			settings.Port = 1 // what they say now
			got, moved := client.Where(t.Context(), settings)
			want := settings.Port
			if c.moved {
				want = at.Port
			}
			if moved != c.moved || got.Port != want {
				t.Errorf("%s, by %s: Where = port %d, %t; want %d, %t", what, file, got.Port, moved, want, c.moved)
			}
			if besides := asked.Load(); besides != nil {
				t.Errorf("%s was asked for %s", what, *besides)
			}
		}
	}
}

// What answers on the port of the settings is this home's server only when it
// says so: another home's, or a program that names a version and no home, is
// asked for its health alone, and not to stop. So is one that came in the
// place of this home's server while that was waited for.
func TestOnlyThisHomesServerIsAskedToStop(t *testing.T) {
	home := t.TempDir()
	for what, c := range map[string]struct{ first, then *api.Health }{
		"one that names no home":                  {nil, &api.Health{OK: true, Version: "0.9.0", PID: 4242}},
		"one that names no home, as it starts":    {nil, &api.Health{Starting: true, Version: "0.9.0", PID: 4242}},
		"another home's server":                   {nil, &api.Health{OK: true, Version: "0.9.0", PID: 4242, Home: t.TempDir()}},
		"one in the place of this home's":         {&api.Health{Starting: true, Version: "0.9.0", PID: 4242, Home: home}, &api.Health{OK: true, Version: "0.9.0", PID: 4242}},
		"one that starts in the place of the one": {&api.Health{Starting: true, Version: "0.9.0", PID: 4242, Home: home}, &api.Health{Starting: true, Version: "0.9.0", PID: 4242}},
	} {
		for act, do := range map[string]func(*client.Client) error{
			"StopAndWait": func(c *client.Client) error { _, err := c.StopAndWait(t.Context()); return err },
			"Stop":        func(c *client.Client) error { _, err := c.Stop(t.Context()); return err },
			"Restart":     func(c *client.Client) error { _, err := c.Restart(t.Context()); return err },
			"Ensure":      func(c *client.Client) error { return c.Ensure(t.Context()) },
		} {
			if act == "Stop" && c.first != nil {
				continue // it asks this home's to stop as it starts
			}
			var looks atomic.Int32
			var asked atomic.Pointer[string]
			cfg := fakeServer(t, home, func(r *http.Request) *api.Health {
				if r.Method != http.MethodGet || r.URL.Path != "/api/health" {
					what := r.Method + " " + r.URL.Path
					asked.Store(&what)
				}
				if c.first != nil && looks.Add(1) == 1 {
					return c.first
				}
				return c.then
			})
			if err := do(client.New(cfg)); err == nil || !strings.Contains(err.Error(), "SPIFFA_PORT") {
				t.Errorf("%s with %s on the port: %v, want it refused", act, what, err)
			}
			if got := asked.Load(); got != nil {
				t.Errorf("%s sent %s to %s", act, *got, what)
			}
		}
	}
}

// Asked to stop as it starts, this home's server is not asked again once
// another program has its port.
func TestEndStartLeavesWhatComesAfter(t *testing.T) {
	home := t.TempDir()
	var asked atomic.Int32
	cfg := fakeServer(t, home, func(r *http.Request) *api.Health {
		if r.URL.Path == "/api/shutdown" {
			asked.Add(1)
		}
		if asked.Load() == 0 {
			return &api.Health{Starting: true, Version: "0.9.0", PID: 4242, Home: home}
		}
		return &api.Health{OK: true, Version: "0.9.0", PID: 4242}
	})
	stopped, err := client.New(cfg).Stop(t.Context())
	if err != nil || !stopped.Found || asked.Load() != 1 {
		t.Errorf("Stop = %+v, %v, and it asked %d times; want once", stopped, err, asked.Load())
	}
}

// A server notes itself in its home as it starts, and once it has the home,
// and takes each note away again, but not the one of a server after it.
func TestAServersNotes(t *testing.T) {
	cfg := config.Config{Home: filepath.Join(t.TempDir(), "not yet there"), Port: 7600}
	read := func(name string) string {
		data, _ := os.ReadFile(filepath.Join(cfg.Home, name))
		return strings.TrimSpace(string(data))
	}
	mine := fmt.Sprintf(`{"pid":%d,"port":7600}`, os.Getpid())
	started, err := client.NoteStart(cfg)
	if err != nil || read("starting.json") != mine {
		t.Fatalf("NoteStart: %v, and the note is %q, want %q", err, read("starting.json"), mine)
	}
	gone, err := client.NoteWhere(cfg)
	if err != nil || read("server.json") != mine {
		t.Fatalf("NoteWhere: %v, and the note is %q, want %q", err, read("server.json"), mine)
	}
	started()
	if got := read("starting.json"); got != "" {
		t.Errorf("once it has the home the note that it starts is %q", got)
	}
	note(t, cfg.Home, "server.json", 4242, 7601)
	gone()
	if got, want := read("server.json"), `{"pid":4242,"port":7601}`; got != want {
		t.Errorf("after its end the note of the one after it is %q, want %q", got, want)
	}
}

// A service whose server ends as it starts is told at once, with its log, not
// only once it was waited for.
func TestAServiceThatFailsIsToldAtOnce(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	testenv.FakeProgram(t, bin, "systemctl")
	t.Setenv("PATH", bin)
	t.Setenv("SPIFFA_FAKE_CALLS", filepath.Join(t.TempDir(), "calls"))
	t.Setenv("SPIFFA_FAKE_STATE", "LoadState=loaded\nActiveState=activating\nSubState=auto-restart")
	cfg := fakeServer(t, t.TempDir(), func(*http.Request) *api.Health { return nil })
	spiffa := client.New(cfg)
	spiffa.UseService(svc.Service{Kind: svc.Systemd, Name: "spiffa.service", Program: exe})
	began := time.Now()
	err = spiffa.Ensure(t.Context())
	if want := "the server did not start: spiffa.service: it failed, and systemd starts it again and again; see journalctl --user -u spiffa"; err == nil || err.Error() != want {
		t.Errorf("Ensure: %v, want %q", err, want)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("it took %s to say so", took)
	}
}
