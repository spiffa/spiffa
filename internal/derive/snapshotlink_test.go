package derive

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/store"
)

// snapshotOf takes the snapshot of the profile folder dir into a new
// build folder, and returns the snapshot's folder.
func snapshotOf(t *testing.T, dir string) string {
	t.Helper()
	build := t.TempDir()
	if err := takeSnapshot(t.Context(), store.Profile{Path: dir, Out: derivetest.FakeOut}, build); err != nil {
		t.Fatalf("taking the snapshot: %v", err)
	}
	return filepath.Join(build, snapshotDir)
}

// mustLeadTo fails the test unless path is a link (a junction on Windows)
// that leads to target.
func mustLeadTo(t *testing.T, path, target string) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Errorf("%s: %v", path, err)
		return
	}
	if !links.Is(info) {
		t.Errorf("%s is no link (%v), want one to %s", path, info.Mode(), target)
		return
	}
	if got, err := links.Target(path); err != nil || got != target {
		t.Errorf("%s leads to %q (%v), want %s", path, got, err, target)
	}
}

// A snapshot links each node_modules to the profile's own, a folder or a
// link to one (a junction on Windows) alike, rather than copying it: the
// build finds the packages where they are installed.
func TestSnapshotLinksNodeModules(t *testing.T) {
	dir := derivetest.FakeFolder(t, "A")
	shared := t.TempDir()
	if err := os.MkdirAll(filepath.Join(shared, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shared, "pkg", "index.js"), []byte("shared"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := links.Dir(shared, filepath.Join(dir, "web", "node_modules")); err != nil {
		t.Fatal(err)
	}
	from, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	snap := snapshotOf(t, dir)
	for _, rel := range []string{"node_modules", filepath.Join("web", "node_modules")} {
		mustLeadTo(t, filepath.Join(snap, rel), filepath.Join(from, rel))
	}
	for path, want := range map[string]string{
		filepath.Join(snap, "node_modules", "fake", "index.js"):       "module.exports = { tag: 'fake' };\n",
		filepath.Join(snap, "web", "node_modules", "pkg", "index.js"): "shared",
	} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Errorf("%s through the snapshot's link: %q, %v, want %q", path, data, err, want)
		}
	}
}

// The other links in a profile's folder are copied as links on Unix, each
// leading where it did. Windows has no links for everyone: a link to a
// folder becomes a junction, leading where the link leads from its place
// in the snapshot; a link to a file becomes a copy of the file; and one that
// leads nowhere is left out. A file link and a relative link are made only
// where the test may make symlinks (on Windows, in Developer Mode).
func TestSnapshotCopiesOtherLinks(t *testing.T) {
	dir := derivetest.FakeFolder(t, "A")
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "lib.js"), []byte("lib"), 0o644); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(t.TempDir(), "gone")
	for _, err := range []error{
		links.Dir(outside, filepath.Join(dir, "vendor")),
		os.Mkdir(gone, 0o755),
		links.Dir(gone, filepath.Join(dir, "dangling")),
		os.Remove(gone),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	fileLink := os.Symlink(filepath.Join(outside, "lib.js"), filepath.Join(dir, "lib.js"))
	relLink := os.Symlink("src", filepath.Join(dir, "source"))
	if runtime.GOOS != "windows" && (fileLink != nil || relLink != nil) {
		t.Fatal(errors.Join(fileLink, relLink))
	}
	snap := snapshotOf(t, dir)

	mustLeadTo(t, filepath.Join(snap, "vendor"), outside)
	if data, err := os.ReadFile(filepath.Join(snap, "vendor", "lib.js")); err != nil || string(data) != "lib" {
		t.Errorf("vendor/lib.js through the snapshot's link: %q, %v", data, err)
	}
	if runtime.GOOS != "windows" {
		mustLeadTo(t, filepath.Join(snap, "dangling"), gone)
		mustLeadTo(t, filepath.Join(snap, "lib.js"), filepath.Join(outside, "lib.js"))
		mustLeadTo(t, filepath.Join(snap, "source"), "src")
		return
	}
	if _, err := os.Lstat(filepath.Join(snap, "dangling")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the snapshot's copy of a link that leads nowhere: %v, want none", err)
	}
	if fileLink != nil {
		t.Logf("no file link: %v", fileLink)
	} else if info, err := os.Lstat(filepath.Join(snap, "lib.js")); err != nil || !info.Mode().IsRegular() {
		t.Errorf("the snapshot's lib.js, a link to a file: %v, %v, want a copy of the file", info, err)
	} else if data, err := os.ReadFile(filepath.Join(snap, "lib.js")); err != nil || string(data) != "lib" {
		t.Errorf("the snapshot's lib.js = %q, %v, want the file's text", data, err)
	}
	if relLink != nil {
		t.Logf("no relative link: %v", relLink)
	} else {
		mustLeadTo(t, filepath.Join(snap, "source"), filepath.Join(snap, "src"))
	}
}
