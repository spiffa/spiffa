package proc_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/testenv"
)

// A process is found by arguments it has one after another, whatever is in
// them, and by no others.
func TestWithArgs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a b", "it's $HOME=x.yml")
	cmd := exec.Command(testenv.FakeProgram(t, t.TempDir(), "waiter"), "tunnel", "--config", path, "", "--url", "http://127.0.0.1:1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	pid := cmd.Process.Pid
	for until := time.Now().Add(5 * time.Second); !proc.HasArgs(pid, "tunnel", "--config", path) && time.Now().Before(until); {
		time.Sleep(10 * time.Millisecond) // until it is the program it starts as
	}
	if found, err := proc.WithArgs("tunnel", "--config", path); err != nil || !slices.Equal(found, []int{pid}) {
		t.Errorf("WithArgs = %v, %v; want %d alone", found, err, pid)
	}
	for _, args := range [][]string{{"tunnel", "--config", path + "l"}, {"tunnel", "--config", filepath.Dir(path)}, {"--config", "tunnel", path}, {"tunnel", path}, {"unnel", "--config", path}} {
		if found, err := proc.WithArgs(args...); err != nil || len(found) > 0 || proc.HasArgs(pid, args...) {
			t.Errorf("by %q: %v, %v; want none", args, found, err)
		}
	}
	if proc.HasArgs(os.Getpid(), "tunnel", "--config", path) || proc.HasArgs(0, "tunnel") || proc.HasArgs(-1, "tunnel") {
		t.Error("a process without them has them")
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if proc.HasArgs(pid, "tunnel", "--config", path) {
		t.Error("a process that ended has them")
	}
}

// A process runs its program, by whatever name that is there, and not another
// that was put in its place, however alike the two are.
func TestRuns(t *testing.T) {
	program := testenv.FakeProgram(t, t.TempDir(), "waiter")
	data, err := os.ReadFile(program)
	if err != nil {
		t.Fatal(err)
	}
	// a file of its own: the stand-in may be a link to this test's binary
	own := filepath.Join(t.TempDir(), filepath.Base(program))
	if err := os.WriteFile(own, data, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(own)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	pid := cmd.Process.Pid
	is := func(when, path string, want bool) {
		t.Helper()
		if same, known := proc.Runs(pid, path); same != want || !known {
			t.Errorf("%s: Runs = %t, known %t; want %t", when, same, known, want)
		}
	}
	is("its program", own, true)
	is("a copy of it", program, false)
	moved := own + ".before"
	if err := os.Rename(own, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(own, data, 0o755); err != nil {
		t.Fatal(err)
	}
	is("another in its place", own, false)
	is("its program, by its new name", moved, true)
	if _, known := proc.Runs(0, own); known {
		t.Error("no process runs a program that is known")
	}
}
