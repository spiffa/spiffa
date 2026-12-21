//go:build unix

package files

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
)

// A FIFO is no file to store, and one with no writer must not hang the
// ingest; Windows has no FIFO in a folder.
func TestIngestPathRefusesAFifo(t *testing.T) {
	f, home := openTest(t)
	root := t.TempDir()
	fifo := filepath.Join(root, "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.IngestPath(t.Context(), fifo, []string{root}); !errors.Is(err, ErrBadPath) || err.Error() != fifo+" is not a file" {
		t.Errorf("IngestPath(%s): %v, want %q", fifo, err, fifo+" is not a file")
	}
	tmp := filepath.Join(home, "tmp", "pipe")
	if err := syscall.Mkfifo(tmp, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.IngestOwned(t.Context(), tmp, "pipe"); !errors.Is(err, ErrBadPath) || err.Error() != tmp+" is not a file" {
		t.Errorf("IngestOwned(%s): %v, want %q", tmp, err, tmp+" is not a file")
	}
	if got := stored(t, home); !equal(got, []string{filepath.Join("tmp", "pipe")}) {
		t.Errorf("stored %v, want only the FIFO left in tmp", got)
	}
}
