package service

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A note is written at most once a period per key, once for callers at the
// same time; a failed write is logged and tried again a period later, unless
// its caller went away, which logs nothing.
func TestNoterWritesOnceAMinute(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	n := noter{every: time.Minute}
	var writes atomic.Int32
	write := func() error {
		writes.Add(1)
		return nil
	}
	start := time.Now()
	at := func(d time.Duration) time.Time { return start.Add(d) }
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { n.note(t.Context(), "device a", start, write) })
	}
	wg.Wait()
	if got := writes.Load(); got != 1 {
		t.Fatalf("20 notes at once wrote %d times, want 1", got)
	}
	n.note(t.Context(), "device a", at(59*time.Second), write)
	n.note(t.Context(), "device b", at(59*time.Second), write)
	n.note(t.Context(), "device a", at(time.Minute), write)
	if got := writes.Load(); got != 3 {
		t.Errorf("notes of a within the minute, of b, and of a a minute on wrote %d times, want 3", got)
	}

	failed := func() error {
		writes.Add(1)
		return errors.New("noting device c: disk I/O error")
	}
	n.note(t.Context(), "device c", start, failed)
	if !strings.Contains(logged.String(), "noting device c: disk I/O error") {
		t.Errorf("a failed note: the log says %q", logged.String())
	}
	n.note(t.Context(), "device c", at(30*time.Second), failed)
	n.note(t.Context(), "device c", at(time.Minute), failed)
	if got := writes.Load(); got != 5 {
		t.Errorf("a failed note was tried %d times in a minute, want 2: at once, then a minute on", got-3)
	}

	// derived files are noted once an hour
	hourly := noter{every: time.Hour}
	hourly.note(t.Context(), "copy", start, write)
	hourly.note(t.Context(), "copy", at(59*time.Minute), write)
	hourly.note(t.Context(), "copy", at(time.Hour), write)
	if got := writes.Load(); got != 7 {
		t.Errorf("notes at once, 59 minutes and an hour on wrote %d times, want 2", got-5)
	}

	logged.Reset()
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	n.note(gone, "device d", start, func() error { return gone.Err() })
	if logged.Len() != 0 {
		t.Errorf("a note whose caller went away: the log says %q", logged.String())
	}
}
