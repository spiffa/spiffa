package derive

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/rename"
)

// twoFolders makes the folders build-a and build-b in a parent of their
// own, each with src/which.txt saying which it is, and returns them.
func twoFolders(t *testing.T) (a, b string) {
	t.Helper()
	parent := t.TempDir()
	a, b = filepath.Join(parent, "build-a"), filepath.Join(parent, "build-b")
	for dir, text := range map[string]string{a: "a", b: "b"} {
		if err := os.MkdirAll(filepath.Join(dir, "src"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "src", "which.txt"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return a, b
}

// holding opens the file path, as a virus scanner opens one just written,
// until the test ends or the returned function lets it go.
func holding(t *testing.T, path string) (letGo func()) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return func() { f.Close() }
}

// holds checks that the folders hold what their names say, and that
// nothing else is beside them.
func holds(t *testing.T, folders map[string]string) {
	t.Helper()
	var parent string
	for dir, want := range folders {
		parent = filepath.Dir(dir)
		if data, err := os.ReadFile(filepath.Join(dir, "src", "which.txt")); err != nil || string(data) != want {
			t.Errorf("%s holds %q (%v), want %q", filepath.Base(dir), data, err, want)
		}
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != len(folders) {
		t.Errorf("beside the folders: %v, %v; want them alone", entries, err)
	}
}

// Windows renames no folder while a file in it is open: exchange waits
// until it is let go, as a virus scanner soon lets go of a snapshot's file.
func TestExchangeWaitsForAFileInUse(t *testing.T) {
	a, b := twoFolders(t)
	letGo := holding(t, filepath.Join(b, "src", "which.txt"))
	if err := os.Rename(b, b+"-moved"); !rename.InUse(err) {
		t.Fatalf("renaming a folder with a file open in it = %v, want Windows to say it is in use", err)
	}
	time.AfterFunc(150*time.Millisecond, letGo)
	if err := exchange(a, b); err != nil {
		t.Fatalf("exchange with a file in use for a moment: %v", err)
	}
	holds(t, map[string]string{a: "b", b: "a"})
}

// A file in use longer than renameWait fails the exchange, which puts back
// what it moved: b, set aside before a's file stopped a's rename, is b again.
func TestExchangeGivesUpOnAFileHeldOn(t *testing.T) {
	old := renameWait
	renameWait = 200 * time.Millisecond
	t.Cleanup(func() { renameWait = old })
	a, b := twoFolders(t)
	holding(t, filepath.Join(a, "src", "which.txt"))
	start := time.Now()
	err := exchange(a, b)
	if !rename.InUse(err) {
		t.Fatalf("exchange with a file held on = %v, want Windows to say it is in use", err)
	}
	if took := time.Since(start); took < renameWait || took > renameWait+time.Second {
		t.Errorf("exchange gave up after %v, want about %v", took, renameWait)
	}
	holds(t, map[string]string{a: "a", b: "b"})
}

// A queued build whose folder is gone takes the newer folder by a rename,
// which waits until a file in it is let go, as exchange's renames do.
func TestTakeOverWaitsForAFileInUse(t *testing.T) {
	newer, gone := twoFolders(t)
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	b := &Builds{tools: Tools{TmpDir: filepath.Dir(newer)}}
	folder := b.folder("x")
	letGo := holding(t, filepath.Join(newer, "src", "which.txt"))
	if err := os.Rename(newer, folder); !rename.InUse(err) {
		t.Fatalf("renaming a folder with a file open in it = %v, want Windows to say it is in use", err)
	}
	time.AfterFunc(150*time.Millisecond, letGo)
	if err := b.takeOver("x", newer); err != nil {
		t.Fatalf("taking over a folder with a file in use for a moment: %v", err)
	}
	holds(t, map[string]string{folder: "a"})
}
