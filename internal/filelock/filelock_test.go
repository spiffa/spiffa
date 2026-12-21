package filelock_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/filelock"
	"github.com/spiffa/spiffa/internal/testenv"
)

func TestMain(m *testing.M) {
	testenv.Dispatch(map[string]func(args []string) int{"holder": holder})
	os.Exit(m.Run())
}

// holder locks args[0], says "locked" on its stdout, and holds the lock
// until its stdin closes.
func holder(args []string) int {
	unlock, err := filelock.Lock(context.Background(), args[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer unlock()
	fmt.Println("locked")
	_, _ = io.Copy(io.Discard, os.Stdin)
	return 0
}

// A held lock keeps the next one waiting until its context ends; once it is
// let go of, the next one gets it.
func TestLockExcludes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	unlock, err := filelock.Lock(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if again, err := filelock.Lock(ctx, path); !errors.Is(err, context.DeadlineExceeded) {
		if err == nil {
			again()
		}
		t.Errorf("locking a held lock: %v, want %v", err, context.DeadlineExceeded)
	}
	unlock()
	again, err := filelock.Lock(context.Background(), path)
	if err != nil {
		t.Fatalf("locking a lock let go of: %v", err)
	}
	again()
}

// An ended context still tries once: a free lock is taken, a held one is
// the context's error.
func TestEndedContextTriesOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	unlock, err := filelock.Lock(ended, path)
	if err != nil {
		t.Fatalf("locking a free lock with an ended context: %v", err)
	}
	if again, err := filelock.Lock(ended, path); !errors.Is(err, context.Canceled) {
		if err == nil {
			again()
		}
		t.Errorf("locking a held lock with an ended context: %v, want %v", err, context.Canceled)
	}
	unlock()
}

// The lock's file is made when it is missing, readable by this user only,
// and stays once the lock is let go of.
func TestLockMakesTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	unlock, err := filelock.Lock(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("the lock's file: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("the lock's file is %v, want -rw-------", info.Mode().Perm())
	}
	if _, err := filelock.Lock(context.Background(), filepath.Join(t.TempDir(), "missing", "lock")); err == nil {
		t.Error("locking in a missing folder worked, want an error")
	}
}

// A lock another process holds is held for this one too, until that
// process lets go of it.
func TestLockExcludesAnotherProcess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	cmd := exec.Command(testenv.FakeProgram(t, t.TempDir(), "holder"), path)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	t.Cleanup(func() {
		if !waited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	if line, err := bufio.NewReader(stdout).ReadString('\n'); line != "locked\n" {
		t.Fatalf("the holder said %q (%v), want locked", line, err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if again, err := filelock.Lock(ended, path); !errors.Is(err, context.Canceled) {
		if err == nil {
			again()
		}
		t.Errorf("locking what another process holds: %v, want %v", err, context.Canceled)
	}
	stdin.Close()
	waited = true
	if err := cmd.Wait(); err != nil {
		t.Fatalf("the holder: %v", err)
	}
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	unlock, err := filelock.Lock(ctx, path)
	if err != nil {
		t.Fatalf("locking what another process let go of: %v", err)
	}
	unlock()
}
