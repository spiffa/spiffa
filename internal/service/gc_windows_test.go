package service_test

import (
	"os"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/logtest"
)

// A stored file that another program has open, as a tool that reads it has,
// cannot be removed on Windows: the collection goes on without it, says so,
// and the next one removes it.
func TestGCLeavesAFileInUseToTheNext(t *testing.T) {
	logtest.Capture(t)
	d := newDeriving(t, "20971520")
	held, loose := d.orphan(t, "held", 25*time.Hour), d.orphan(t, "loose", 25*time.Hour)
	reading, err := os.Open(d.fs.Path(held)) // os.Open does not share its removal
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.svc.CollectGarbage(t.Context(), time.Now(), false); err != nil {
		t.Errorf("a collection with a file in use: %v", err)
	}
	if !d.onDisk(t, held) || d.onDisk(t, loose) {
		t.Errorf("after a collection with a file in use it is there %t, want so, and the other %t, want it gone", d.onDisk(t, held), d.onDisk(t, loose))
	}
	reading.Close()
	if _, err := d.svc.CollectGarbage(t.Context(), time.Now(), false); err != nil || d.onDisk(t, held) {
		t.Errorf("the next collection: %v, the file there %t; want it gone", err, d.onDisk(t, held))
	}
}
