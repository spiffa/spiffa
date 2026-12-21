package client_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/client"
)

// A server that starts takes away that Spiffa was stopped before it began,
// and leaves a stop of itself, which came after.
func TestAStopOfTheServerThatStartsStays(t *testing.T) {
	home := t.TempDir()
	began := time.Now()
	for _, c := range []struct {
		at    time.Time
		stays bool
	}{{began.Add(-time.Minute), false}, {began.Add(time.Second), true}} {
		note := filepath.Join(home, "stopped")
		if err := os.WriteFile(note, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(note, c.at, c.at); err != nil {
			t.Fatal(err)
		}
		if err := client.Starts(home, began); err != nil {
			t.Fatal(err)
		}
		if client.WasStopped(home) != c.stays {
			t.Errorf("a stop at %s of a server that began at %s: stopped %t, want %t", c.at, began, !c.stays, c.stays)
		}
	}
	if err := client.Starts(filepath.Join(home, "none"), began); err != nil {
		t.Errorf("in a home with no note: %v", err)
	}
}
