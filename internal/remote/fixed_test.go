package remote

import (
	"context"
	"testing"
	"time"
)

// The address of url and direct mode is the settings' own: every question
// gets it, nothing is read, and there is nothing to run.
func TestFixedNeverChanges(t *testing.T) {
	for _, f := range []Fixed{"spiffa.example.com", ""} {
		want := string(f)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		ran := make(chan struct{})
		go func() {
			f.Run(ctx)
			close(ran)
		}()
		select {
		case <-ran:
		case <-time.After(5 * time.Second):
			t.Fatalf("Fixed(%q).Run did not return", want)
		}
		f.Refresh(context.Background())
		if f.Host() != want || f.Known() != want || f.Current(context.Background()) != want {
			t.Fatalf("Fixed(%q): Host %q, Known %q, Current %q", want, f.Host(), f.Known(), f.Current(context.Background()))
		}
	}
}
