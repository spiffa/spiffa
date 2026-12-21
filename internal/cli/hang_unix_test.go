//go:build unix

package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/proc"
)

// hangs has every server of e hang as it starts, for good: it reads a file of
// its home that gives no byte, as one on a disk that is gone does, and hears
// nothing that it is asked.
func (e *env) hangs() {
	e.t.Helper()
	path := filepath.Join(e.home, "tools", "derive", "stats.mjs")
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.RemoveAll(path), syscall.Mkfifo(path, 0o600)); err != nil {
		e.t.Fatal(err)
	}
}

// awaitStarting is the health of the server that starts.
func (e *env) awaitStarting() (h *api.Health) {
	e.t.Helper()
	derivetest.Eventually(e.t, "a server to start", func() bool { h = e.startingHealth(); return h != nil && h.Starting })
	return h
}

// A server that hangs ends all the same once it was asked to and its time is
// over, and its log says so: its service's manager gives it far longer, for a
// migration.
func TestAServerThatHangsEnds(t *testing.T) {
	t.Parallel()
	e := newEnv(t).with("SPIFFA_TEST_END_WAIT=1s")
	e.hangs()
	cmd := e.command("serve")
	var said lockedBuffer
	cmd.Stderr = &said
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	e.awaitStarting()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ended:
		if err != nil || !strings.Contains(said.String(), "has not ended 1s after it was asked to") {
			t.Errorf("it ended with %v and said %q", err, said.String())
		}
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		<-ended
		t.Errorf("it had not ended 10 s after it was asked to, and said %q", said.String())
	}
}

// spiffa stop of a server that hangs as it starts is for good: a command that
// waits for that server, and an agent's call that does, end and say what
// happened, and start no other.
func TestStopOfAStartIsNotUndone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx, giveUp := context.WithCancel(t.Context())
	defer giveUp()
	cs := e.bridge(ctx, "claude-code", "")
	if _, err := cs.ListTools(ctx, nil); err != nil {
		t.Fatal(err)
	}
	e.ok("stop")
	derivetest.Eventually(t, "the server to end", func() bool { return e.startingHealth() == nil })
	e.hangs()
	t.Cleanup(func() {
		for range 3 { // whatever was started in its place
			e.run("stop")
		}
	})
	// as after an update or a restart: no command that waits started it
	cmd := e.command("serve")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = cmd.Wait() }()
	h := e.awaitStarting()
	lists, calls := make(chan string, 1), make(chan error, 1)
	list := e.command("list")
	var said lockedBuffer
	list.Stderr = &said
	if err := list.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = list.Process.Kill() }()
	go func() { _ = list.Wait(); lists <- strconv.Itoa(list.ProcessState.ExitCode()) + " " + said.String() }()
	go func() { _, err := cs.ListTools(ctx, nil); calls <- err }()
	time.Sleep(1500 * time.Millisecond) // both wait
	if out := e.ok("stop"); !strings.HasPrefix(out, "stopped") {
		t.Errorf("stop: %q", out)
	}
	words := "Spiffa (pid " + strconv.Itoa(h.PID) + ") ended before it was ready"
	over := time.After(15 * time.Second)
	for range 2 {
		select {
		case said := <-lists:
			if !strings.HasPrefix(said, "1 ") || !strings.Contains(said, "\nspiffa: "+words) {
				t.Errorf("the command that waited ends with %q, want %q", said, words)
			}
		case err := <-calls:
			if err == nil || !strings.Contains(err.Error(), words) {
				t.Errorf("the agent's call that waited ends with %v, want %q", err, words)
			}
		case <-over:
			t.Errorf("15 s after the stop what waited has not ended, and the server is %+v", e.startingHealth())
			giveUp()
		}
	}
	if now := e.startingHealth(); now != nil || proc.Alive(h.PID) {
		t.Errorf("the server is %+v after the stop, and the one that was stopped is there: %t", now, proc.Alive(h.PID))
	}
}

// Ctrl+C in spiffa stop ends its wait alone, and says how it goes on.
func TestStopInterrupted(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.hangs()
	server := e.command("serve")
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- server.Wait() }()
	defer func() { _ = server.Process.Kill(); <-ended }()
	e.awaitStarting()
	cmd := e.command("stop")
	var said lockedBuffer
	cmd.Stdout, cmd.Stderr = &said, &said
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	err := cmd.Wait()
	if want := "spiffa: stopped waiting: a Spiffa that was asked to stop goes on ending; spiffa status tells how it is\n"; err == nil || said.String() != want {
		t.Errorf("Ctrl+C in spiffa stop: %v, %q; want %q", err, said.String(), want)
	}
}

// With the server's service, whose manager gives it the time that a migration
// takes, spiffa stop says that it waits, and for what; Ctrl+C there has the
// manager go on.
func TestStopOfTheServiceSaysThatItWaits(t *testing.T) {
	u := newEnv(t).withUnit()
	u.hangs()
	u.run("status") // nothing runs
	if cmd := u.command("start"); cmd.Start() == nil {
		defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	}
	h := u.awaitStarting()
	defer func() { _ = syscall.Kill(h.PID, syscall.SIGKILL) }()
	cmd := u.command("stop")
	var said lockedBuffer
	cmd.Stdout, cmd.Stderr = &said, &said
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waits := "Spiffa is stopping; waiting until it has (its log: journalctl --user -u spiffa)\n"
	for until := time.Now().Add(5 * time.Second); said.String() != waits; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(until) {
			t.Errorf("after 5 s of waiting it said %q, want %q", said.String(), waits)
			break
		}
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	err := cmd.Wait()
	if want := waits + "spiffa: stopped waiting: a Spiffa that was asked to stop goes on ending; spiffa status tells how it is\n"; err == nil || said.String() != want {
		t.Errorf("Ctrl+C in spiffa stop: %v, %q; want %q", err, said.String(), want)
	}
}
