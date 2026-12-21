package proc_test

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/testenv"
	"golang.org/x/sys/windows"
)

// ownPriority is this process's priority class.
func ownPriority() (string, error) {
	class, err := windows.GetPriorityClass(windows.CurrentProcess())
	if err != nil {
		return "", err
	}
	return strconv.FormatUint(uint64(class), 10), nil
}

// lowPriority is the priority class of a program started with Low. A test
// that already runs below normal gives its children that class without
// Low, so there the test proves nothing and is skipped.
func lowPriority(t *testing.T) string {
	t.Helper()
	own, err := ownPriority()
	if err != nil {
		t.Fatal(err)
	}
	want := strconv.Itoa(windows.BELOW_NORMAL_PRIORITY_CLASS)
	if own == want {
		t.Skip("this test already runs below normal priority, which its children inherit")
	}
	return want
}

// A Start that cannot join the job returns, even when the command's context
// ends meanwhile and its Cancel, the tree's Kill, wants the tree's lock.
func TestFailedStartWithEndedContextReturns(t *testing.T) {
	dir := t.TempDir()
	sleeper := testenv.FakeProgram(t, dir, "sleeper")
	for i := range 20 {
		ctx, cancel := context.WithCancel(context.Background())
		cmd := exec.CommandContext(ctx, sleeper, filepath.Join(dir, strconv.Itoa(i)+".pid"))
		tree, err := proc.Prepare(cmd, proc.Options{})
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		cmd.Cancel = tree.Kill
		// a closed tree has no job to join
		if err := tree.Close(); err != nil {
			cancel()
			t.Fatal(err)
		}
		started := make(chan error, 1)
		go func() { started <- tree.Start() }()
		time.Sleep(time.Duration(i%5) * time.Millisecond)
		cancel()
		select {
		case err := <-started:
			if err == nil {
				t.Fatalf("round %d: Start of a closed tree succeeded", i)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("round %d: Start did not return within 5 s of its context's end", i)
		}
	}
}
