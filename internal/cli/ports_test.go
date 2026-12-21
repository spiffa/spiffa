package cli

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/spiffa/spiffa/internal/oserr"
)

// freePort never hands out a port twice in one test process, so parallel
// envs never share one, though the OS may give a port back once it is let
// go.
func TestFreePortHandsEachPortOutOnce(t *testing.T) {
	t.Parallel()
	seen := map[int]bool{}
	for range 300 {
		port := freePort(t)
		if seen[port] {
			t.Fatalf("freePort handed out %d twice", port)
		}
		seen[port] = true
	}
}

// A port the test holds as another program would (listen) is one the OS
// gives it then, held from that moment: another program that took the port
// the env was given meanwhile is no matter.
func TestListenHoldsAPortNoOtherProgramHas(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	given := e.port
	// another program takes the port the env was given (or one already has)
	if other, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(given)); err == nil {
		defer other.Close()
	} else if !oserr.AddrInUse(err) {
		t.Fatal(err)
	}
	ln := e.listen()
	defer ln.Close()
	if held := ln.Addr().(*net.TCPAddr).Port; e.port != held || held == given {
		t.Errorf("the env is on port %d and holds %d, want it on the port it holds, not on %d", e.port, held, given)
	}
}

// A spiffa whose server cannot take a port the test pinned, because another
// program took it after the test was given it ("address already in use"),
// fails the test with a message that says so, rather than with "the server
// did not start", as one does whose start on a fresh port lost that too.
func TestAPortTakenAtStartIsSaid(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.pinned = true
	bindOnly(t, e.port)
	_, err := e.tryOK("list")
	if err == nil || !strings.Contains(err.Error(), "address already in use") || !strings.Contains(err.Error(), "port "+strconv.Itoa(e.port)) {
		t.Errorf("spiffa list on a taken port: %v", err)
	}
}

// A server start that loses the env's port to another program, which took
// it after the test was given it, is tried once more on a fresh port, which
// the env and its copies move to; the server's log keeps no line of the
// start that lost the port.
func TestAServerStartThatLosesItsPortTriesOnceMore(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	copied := e.with()
	given := e.port
	bindOnly(t, given)
	e.ok("list")
	if e.port == given || copied.port != e.port {
		t.Errorf("the env is on port %d and its copy on %d, want both moved off %d", e.port, copied.port, given)
	}
	if h := copied.health(); h == nil {
		t.Errorf("no server answers on the port the env moved to, %d", e.port)
	}
	if log, err := os.ReadFile(filepath.Join(e.home, "server.log")); err != nil ||
		bytes.Contains(log, []byte(": bind: ")) || strings.Count(string(log), "listening") != 1 {
		t.Errorf("server.log: %v %q, want the one server that started", err, log)
	}
}

// bindOnly binds a socket to port without listening, as another program's
// connection may, until the test ends: a server finds the port free of any
// server (connection refused), and cannot bind it.
func bindOnly(t *testing.T, port int) {
	t.Helper()
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Close(fd) })
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{Port: port, Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatal(err)
	}
}
