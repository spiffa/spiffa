package derive

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// exchange swaps two folders, each with what it holds, and leaves nothing
// else beside them; a second folder that is not there is fs.ErrNotExist,
// and the first is left as it was.
func TestExchangeSwapsFolders(t *testing.T) {
	parent := t.TempDir()
	a, b := filepath.Join(parent, "build-a"), filepath.Join(parent, "build-b")
	for dir, text := range map[string]string{a: "newer", b: "older"} {
		if err := os.MkdirAll(filepath.Join(dir, "src"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "src", "which.txt"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := exchange(a, b); err != nil {
		t.Fatalf("exchange: %v", err)
	}
	for dir, want := range map[string]string{a: "older", b: "newer"} {
		if data, err := os.ReadFile(filepath.Join(dir, "src", "which.txt")); err != nil || string(data) != want {
			t.Errorf("%s after the exchange holds %q (%v), want %q", filepath.Base(dir), data, err, want)
		}
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 2 {
		t.Errorf("beside the two folders after the exchange: %v, %v; want them alone", entries, err)
	}

	missing := filepath.Join(parent, "build-c")
	if err := exchange(a, missing); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("exchange with a folder that is not there = %v, want fs.ErrNotExist", err)
	}
	if data, err := os.ReadFile(filepath.Join(a, "src", "which.txt")); err != nil || string(data) != "older" {
		t.Errorf("the first folder after a failed exchange holds %q (%v), want it as it was", data, err)
	}
}
