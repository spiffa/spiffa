//go:build unix

package proc_test

import (
	"runtime"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"
)

// ownPriority is this process's niceness.
func ownPriority() (string, error) {
	p, err := unix.Getpriority(unix.PRIO_PROCESS, 0)
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "linux" {
		// the system call itself answers 20 - niceness
		p = 20 - p
	}
	return strconv.Itoa(p), nil
}

// lowPriority is the niceness of a program started with Low: this test's
// own plus 10, at most 19. A test that already runs at 19 gives its
// children 19 without Low, so there the test proves nothing and is
// skipped.
func lowPriority(t *testing.T) string {
	t.Helper()
	own, err := ownPriority()
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(own)
	if err != nil {
		t.Fatal(err)
	}
	if n >= 19 {
		t.Skip("this test already runs at the lowest niceness")
	}
	return strconv.Itoa(min(n+10, 19))
}
