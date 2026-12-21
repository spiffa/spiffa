package links_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/links"
)

// A folder link leads to its folder: a file written through it is in the
// folder, and the link says where it leads. Neither a folder nor a file is a
// link. The folder's name has a space and a letter outside ASCII, as a
// Windows user's folders may.
func TestDirLinksAFolder(t *testing.T) {
	target := filepath.Join(t.TempDir(), "with space Ö")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := links.Dir(target, link); err != nil {
		t.Fatalf("links.Dir: %v", err)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if !links.Is(info) {
		t.Errorf("links.Is(the link) = false, mode %v", info.Mode())
	}
	if got, err := links.Target(link); err != nil || got != target {
		t.Errorf("links.Target = %q, %v, want %q", got, err, target)
	}
	if err := os.WriteFile(filepath.Join(link, "through.txt"), []byte("through"), 0o644); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(target, "through.txt")); err != nil || string(data) != "through" {
		t.Errorf("the file written through the link, in its folder: %q, %v", data, err)
	}
	for _, path := range []string{target, filepath.Join(target, "through.txt")} {
		if info, err := os.Lstat(path); err != nil || links.Is(info) {
			t.Errorf("links.Is(%s) = true, %v; want a folder or a file to be no link", path, err)
		}
	}
}

// A path is resolved through every folder link in it, the path's own end
// among them, a file's path too; what is not there is fs.ErrNotExist. On
// Windows the names have the case they were given.
func TestResolveFollowsFolderLinks(t *testing.T) {
	root, err := links.Resolve(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(root, "Real Ö")
	if err := os.MkdirAll(filepath.Join(real, "in"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "in", "File.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	first, second := filepath.Join(root, "first"), filepath.Join(root, "second")
	if err := errors.Join(links.Dir(real, first), links.Dir(first, second)); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{real: real, first: real, second: real, filepath.Join(second, "in"): filepath.Join(real, "in"),
		filepath.Join(second, "in", "File.txt"): filepath.Join(real, "in", "File.txt")}
	if runtime.GOOS == "windows" {
		want[strings.ToUpper(filepath.Join(second, "in", "File.txt"))] = filepath.Join(real, "in", "File.txt")
	}
	for path, to := range want {
		if got, err := links.Resolve(path); err != nil || got != to {
			t.Errorf("Resolve(%s) = %s, %v; want %s", path, got, err, to)
		}
	}
	if got, err := links.Resolve(filepath.Join(second, "gone")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Resolve of what is not there = %s, %v; want fs.ErrNotExist", got, err)
	}
}

// What is in a folder is so by every way to it, and what only looks so is
// not: the folder reached through a link and by its own name, a link in it
// that leads out and one outside that leads in, a name that merely begins the
// same, and what is not there.
func TestHoldsByWhereItLeads(t *testing.T) {
	root, err := links.Resolve(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(names ...string) string { return filepath.Join(append([]string{root}, names...)...) }
	for _, dir := range []string{at("real", "project", "in"), at("real", "project-2"), at("secret")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{at("real", "project", "in", "a.txt"), at("secret", "key")} {
		if err := os.WriteFile(file, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(links.Dir(at("real"), at("link")), links.Dir(at("secret"), at("real", "project", "out")),
		links.Dir(at("real", "project", "in"), at("secret", "way-in"))); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		dir, path, rel string // rel "" for none
		named          bool   // by its name
	}{
		{at("link", "project"), at("real", "project", "in", "a.txt"), filepath.Join("in", "a.txt"), false},
		{at("real", "project"), at("link", "project", "in", "a.txt"), filepath.Join("in", "a.txt"), false},
		{at("real", "project"), at("secret", "way-in", "a.txt"), filepath.Join("in", "a.txt"), false},
		{at("real", "project"), at("link", "project"), ".", false},
		{at("real", "project"), at("real", "project", "in", "a.txt"), filepath.Join("in", "a.txt"), true},
		// a link in the folder that leads out is in it by its name alone
		{at("real", "project"), at("real", "project", "out", "key"), "", true},
		{at("link", "project"), at("real", "project", "out", "key"), "", false},
		{at("real", "project"), at("link", "project", "out", "key"), "", false},
		{at("real", "project"), at("link", "project-2"), "", false},
		{at("real", "project"), at("link"), "", false},
		{at("gone"), at("real", "project"), "", false},
		{"", at("real", "project"), "", false},
	} {
		holder, rel, err := links.Holder(c.path, at("real", "project-2", "gone"), c.dir)
		if err != nil || holder != "" != (c.rel != "") || holder != "" && holder != c.dir || rel != c.rel {
			t.Errorf("Holder(%s) among %s = %q, %q, %v; want its place %q", c.path, c.dir, holder, rel, err, c.rel)
		}
		if got, want := links.Holds(c.dir, c.path), c.named || c.rel != ""; got != want {
			t.Errorf("Holds(%s, %s) = %t, want %t", c.dir, c.path, got, want)
		}
	}
	for _, path := range []string{at("link", "project", "gone.txt"), ""} {
		if holder, _, err := links.Holder(path, at("real")); holder != "" || !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Holder(%q), which is not there = %q, %v; want fs.ErrNotExist", path, holder, err)
		}
	}
	if !links.Holds(at("real"), at("real", "gone.txt")) || links.Holds(at("real"), "") {
		t.Error("what is not there is in a folder by its name, and \"\" in none")
	}
}

// One folder is one by every way to it, also once it is gone: what is left
// of the way tells. Two folders of one name are not, there or gone.
func TestSameByEveryWay(t *testing.T) {
	root, err := links.Resolve(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(names ...string) string { return filepath.Join(append([]string{root}, names...)...) }
	for _, dir := range []string{at("real", "home"), at("other", "home")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := links.Dir(at("real"), at("link")); err != nil {
		t.Fatal(err)
	}
	check := func(a, b string, want bool) {
		t.Helper()
		if got := links.Same(a, b); got != want {
			t.Errorf("Same(%s, %s) = %t, want %t", a, b, got, want)
		}
	}
	check(at("link", "home"), at("real", "home"), true)
	check(at("link", "home"), at("other", "home"), false)
	if err := os.Remove(at("real", "home")); err != nil {
		t.Fatal(err)
	}
	check(at("link", "home"), at("real", "home"), true)
	check(at("link", "home", "a"), at("real", "home", "a"), true)
	check(at("link", "home", "a"), at("real", "home", "b"), false)
	check(at("link", "home"), at("other", "home"), false)
	if err := os.Remove(at("other", "home")); err != nil {
		t.Fatal(err)
	}
	check(at("link", "home"), at("other", "home"), false)
}

// Where the file system takes two names for one, in another case or with an
// accent written the other way, so do Same and Holds; where it keeps them
// apart, so do they.
func TestNamesAsTheFileSystemTakesThem(t *testing.T) {
	root := t.TempDir()
	for name, other := range map[string]string{"Reviews": "reviews", "\u00d6ljy": "O\u0308ljy"} {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "a.txt"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := os.Stat(filepath.Join(root, other))
		one := err == nil
		if got := links.Same(dir, filepath.Join(root, other)); got != one {
			t.Errorf("Same of %+q and %+q = %t where they are one: %t", name, other, got, one)
		}
		if got := links.Holds(dir, filepath.Join(root, other, "a.txt")); got != one {
			t.Errorf("Holds of %+q for a file in %+q = %t where they are one: %t", name, other, got, one)
		}
	}
}

// Removing a folder removes the links in it, never what they lead to, as
// both os.RemoveAll and derive.RemoveAll remove a build's folder, whose
// node_modules lead to the user's own. derive.RemoveAll's second try, which
// makes a folder writable first, gets a read-only folder holding a link
// (Unix only: Windows removes what a read-only folder holds).
func TestRemoveAllLeavesLinkTargets(t *testing.T) {
	for _, c := range []struct {
		name     string
		remove   func(string) error
		readOnly bool
	}{
		{"os.RemoveAll", os.RemoveAll, false},
		{"derive.RemoveAll", derive.RemoveAll, runtime.GOOS != "windows"},
	} {
		t.Run(c.name, func(t *testing.T) {
			target := t.TempDir()
			keep := filepath.Join(target, "deep", "keep.txt")
			if err := os.MkdirAll(filepath.Dir(keep), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(keep, []byte("keep"), 0o644); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(t.TempDir(), "build")
			inside := []string{filepath.Join(dir, "link"), filepath.Join(dir, "src", "node_modules")}
			if c.readOnly {
				inside = append(inside, filepath.Join(dir, "locked", "node_modules"))
			}
			for _, link := range inside {
				if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := links.Dir(target, link); err != nil {
					t.Fatal(err)
				}
			}
			if c.readOnly {
				locked := filepath.Join(dir, "locked")
				if err := os.Chmod(locked, 0o500); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.Chmod(locked, 0o700) })
			}
			if err := c.remove(dir); err != nil {
				t.Fatalf("removing the folder: %v", err)
			}
			if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the folder after its removal: %v, want it gone", err)
			}
			if data, err := os.ReadFile(keep); err != nil || string(data) != "keep" {
				t.Errorf("the file a link in the folder led to: %q, %v, want it kept", data, err)
			}
		})
	}
}
