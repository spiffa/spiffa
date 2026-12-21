// Package logtest keeps what the standard logger writes during a test, for
// the tests of the packages whose servers log.
package logtest

import (
	"bytes"
	"log"
	"os"
	"sync"
	"testing"
)

// Log is what the standard logger wrote during a test.
type Log struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *Log) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *Log) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// Capture keeps the standard logger's lines, such as the tunnel watcher's,
// out of go test's output until the test and its cleanups end; a failed
// test shows them. A test reads them to check what was logged.
func Capture(t testing.TB) *Log {
	t.Helper()
	l := &Log{}
	log.SetOutput(l)
	t.Cleanup(func() {
		log.SetOutput(os.Stderr)
		if t.Failed() && l.String() != "" {
			t.Logf("the log:\n%s", l)
		}
	})
	return l
}
