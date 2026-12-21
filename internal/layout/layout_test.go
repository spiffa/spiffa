package layout

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/spiffa/spiffa/internal/filelock"
)

// write makes the file dir/name with text, and its folders, and returns its
// path.
func write(t *testing.T, dir, name, text string) string {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// realTemp is a temporary folder of the test's by its real name, as Resolve
// gives the checkout it finds.
func realTemp(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// setting is the lookup of one SPIFFA_ setting.
func setting(name, value string) func(string) string {
	return func(asked string) string {
		if asked == name {
			return value
		}
		return ""
	}
}

var unset = setting("", "")

// A binary in a checkout's dist/ runs the checkout's derive/, also when it
// is started through a link elsewhere.
func TestResolveInACheckout(t *testing.T) {
	repo, home := realTemp(t), filepath.Join(t.TempDir(), "home")
	write(t, repo, "go.mod", "module x\n")
	write(t, repo, "derive/package.json", "{}")
	exe := write(t, repo, "dist/spiffa-linux-amd64", "")
	want := Layout{Exe: exe, Checkout: repo, DeriveDir: filepath.Join(repo, "derive"), ToolsHome: filepath.Join(home, "tools")}
	if got, err := Resolve(home, exe, unset); err != nil || got != want {
		t.Errorf("Resolve = %+v, %v; want %+v", got, err, want)
	}

	link := filepath.Join(t.TempDir(), "spiffa")
	if err := os.Symlink(exe, link); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	want.Exe = link
	if got, err := Resolve(home, link, unset); err != nil || got != want {
		t.Errorf("Resolve through a link = %+v, %v; want %+v", got, err, want)
	}
}

// Any other binary has the tools unpacked in Spiffa's home: one in a folder
// of programs, and one in a dist/ beside which there is no checkout, or only
// part of one.
func TestResolveARelease(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	for what, files := range map[string][]string{
		"in a folder of programs":           {"bin/spiffa"},
		"in a dist/ of nothing":             {"dist/spiffa"},
		"in a dist/ with another module":    {"dist/spiffa", "go.mod"},
		"in a dist/ with another derive/":   {"dist/spiffa", "derive/package.json"},
		"in a checkout, but not its dist/":  {"bin/spiffa", "go.mod", "derive/package.json"},
		"in a folder of a checkout's dist/": {"dist/x/spiffa", "go.mod", "derive/package.json"},
	} {
		dir := t.TempDir()
		for _, name := range files {
			write(t, dir, name, "")
		}
		exe := filepath.Join(dir, filepath.FromSlash(files[0]))
		want := Layout{Exe: exe, DeriveDir: filepath.Join(home, "tools", "derive"), ToolsHome: filepath.Join(home, "tools")}
		if got, err := Resolve(home, exe, unset); err != nil || got != want {
			t.Errorf("Resolve of a binary %s = %+v, %v; want %+v", what, got, err, want)
		}
	}
	// a binary that is not there cannot tell where its tools are
	if got, err := Resolve(home, filepath.Join(home, "gone"), unset); err == nil || !strings.Contains(err.Error(), "SPIFFA_DERIVE") {
		t.Errorf("Resolve of a missing binary = %+v, %v; want an error naming SPIFFA_DERIVE", got, err)
	}
}

// SPIFFA_DERIVE names the tools' folder for any binary, in a checkout too.
func TestDeriveSettingWins(t *testing.T) {
	repo, home, derive := realTemp(t), filepath.Join(t.TempDir(), "home"), filepath.Join(t.TempDir(), "x", "derive")
	write(t, repo, "go.mod", "module x\n")
	write(t, repo, "derive/package.json", "{}")
	for exe, checkout := range map[string]string{
		write(t, repo, "dist/spiffa", ""):        repo,
		write(t, t.TempDir(), "bin/spiffa", ""):  "",
		filepath.Join(home, "no", "such", "exe"): "",
	} {
		got, err := Resolve(home, exe, setting("SPIFFA_DERIVE", derive+string(filepath.Separator)))
		if want := (Layout{Exe: exe, Checkout: checkout, DeriveDir: derive, ToolsHome: filepath.Join(home, "tools")}); err != nil || got != want {
			t.Errorf("Resolve(%s) = %+v, %v; want %+v", exe, got, err, want)
		}
	}
}

// tree is the files under dir, by their slash-separated paths, with what
// each holds.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		files[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// Unpack writes the tools a release lacks or has older, and only those:
// what it wrote before and the binary no longer holds goes, and the npm
// packages and files of others stay.
func TestUnpackWritesOnlyChanges(t *testing.T) {
	home := t.TempDir()
	l := Layout{DeriveDir: filepath.Join(home, "tools", "derive"), ToolsHome: filepath.Join(home, "tools")}
	tools := fstest.MapFS{"a.mjs": {Data: []byte("a")}, "package.json": {Data: []byte("{}")}}
	unpack := func(want ...string) {
		t.Helper()
		written, err := l.Unpack(t.Context(), tools)
		if err != nil || !slices.Equal(written, want) {
			t.Errorf("Unpack wrote %q, %v; want %q", written, err, want)
		}
	}
	unpack("a.mjs", "package.json")
	if got := tree(t, l.DeriveDir); got["a.mjs"] != "a" || got["package.json"] != "{}" {
		t.Errorf("the tools' folder holds %q", got)
	}
	write(t, l.DeriveDir, "node_modules/keep/index.js", "k")
	write(t, l.DeriveDir, "mine.mjs", "m")

	// a file that is as it was is not written again: the lock file's time
	// tells whether the packages are older (derive's rule)
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(l.DeriveDir, "a.mjs"), old, old); err != nil {
		t.Fatal(err)
	}
	unpack()
	if info, err := os.Stat(filepath.Join(l.DeriveDir, "a.mjs")); err != nil || info.ModTime().After(old.Add(time.Minute)) {
		t.Errorf("an unchanged a.mjs was written again: %v %v", info, err)
	}

	// the next release: one tool gone, one changed, one new
	tools = fstest.MapFS{"b.mjs": {Data: []byte("b")}, "package.json": {Data: []byte(`{"v": 2}`)}}
	unpack("b.mjs", "package.json")
	got := tree(t, l.DeriveDir)
	delete(got, manifest)
	want := map[string]string{"b.mjs": "b", "package.json": `{"v": 2}`, "mine.mjs": "m", "node_modules/keep/index.js": "k"}
	if len(got) != len(want) {
		t.Errorf("the tools' folder holds %q, want %q", got, want)
	}
	for name, text := range want {
		if got[name] != text {
			t.Errorf("%s holds %q, want %q", name, got[name], text)
		}
	}

	// a tool changed by hand is put back
	write(t, l.DeriveDir, "b.mjs", "changed")
	unpack("b.mjs")
}

// The list of what was unpacked removes nothing outside the tools' folder
// and no npm package, whatever it says.
func TestUnpackRemovesOnlyItsOwnFiles(t *testing.T) {
	home := t.TempDir()
	l := Layout{DeriveDir: filepath.Join(home, "tools", "derive"), ToolsHome: filepath.Join(home, "tools")}
	outside := write(t, home, "spiffa.db", "reviews")
	pkg := write(t, l.DeriveDir, "node_modules/sharp/index.js", "s")
	write(t, l.DeriveDir, manifest, "../../spiffa.db\n"+outside+"\nnode_modules/sharp/index.js\nnode_modules\n.\n\ngone.mjs\n")
	if _, err := l.Unpack(t.Context(), fstest.MapFS{"a.mjs": {Data: []byte("a")}}); err != nil {
		t.Errorf("Unpack: %v", err)
	}
	for _, path := range []string{outside, pkg} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("Unpack removed a file it never wrote: %v", err)
		}
	}
}

// Nothing is unpacked into a checkout's derive/, nor into a folder
// SPIFFA_DERIVE names elsewhere.
func TestUnpackLeavesOtherFolders(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	tools := fstest.MapFS{"a.mjs": {Data: []byte("a")}}
	for _, l := range []Layout{
		{Checkout: repo, DeriveDir: filepath.Join(repo, "derive"), ToolsHome: filepath.Join(home, "tools")},
		{DeriveDir: filepath.Join(home, "tools-of-mine"), ToolsHome: filepath.Join(home, "tools")},
	} {
		if written, err := l.Unpack(t.Context(), tools); err != nil || len(written) != 0 {
			t.Errorf("Unpack into %s wrote %q, %v; want nothing", l.DeriveDir, written, err)
		}
	}
	if got := len(tree(t, home)) + len(tree(t, repo)); got != 0 {
		t.Errorf("%d files written, want none", got)
	}
}

// tools is a release of two tools whose text names it.
func release(text string, more ...string) fstest.MapFS {
	files := fstest.MapFS{}
	for _, name := range append([]string{"a.mjs", "b.mjs"}, more...) {
		files[name] = &fstest.MapFile{Data: []byte(text)}
	}
	return files
}

// names are the names in the folder dir, without the tools' node_modules.
func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// An Unpack that cannot write every changed tool renames none into place:
// the release before stays whole. The folder is told apart all the same, as
// its tools are not this binary's (Unfinished), and the next Unpack mends
// it.
func TestUnpackThatCannotWriteChangesNothing(t *testing.T) {
	home := t.TempDir()
	l := Layout{DeriveDir: filepath.Join(home, "tools", "derive"), ToolsHome: filepath.Join(home, "tools")}
	if _, err := l.Unpack(t.Context(), release("old")); err != nil || Unfinished(l.DeriveDir) {
		t.Fatalf("the first Unpack: %v, unfinished %v", err, Unfinished(l.DeriveDir))
	}
	// the last name, which no file system takes, fails after the others are
	// written, as a full disk does
	written, err := l.Unpack(t.Context(), release("new", strings.Repeat("z", 300)))
	if err == nil || len(written) != 0 {
		t.Errorf("an Unpack with a file it cannot write: %q, %v; want nothing written and an error", written, err)
	}
	got := tree(t, l.DeriveDir)
	if got["a.mjs"] != "old" || got["b.mjs"] != "old" || len(got) != 3 {
		t.Errorf("the folder holds %q, want the release before, whole, and its list", got)
	}
	if !Unfinished(l.DeriveDir) {
		t.Error("the folder does not tell that its tools are not this binary's")
	}
	if _, err := l.Unpack(t.Context(), release("new")); err != nil || Unfinished(l.DeriveDir) {
		t.Errorf("the next Unpack: %v, unfinished %v", err, Unfinished(l.DeriveDir))
	}
	if got := names(t, l.DeriveDir); !slices.Equal(got, []string{manifest, "a.mjs", "b.mjs"}) {
		t.Errorf("the folder has %q", got)
	}
}

// An Unpack cut short between two renames leaves two releases' tools in one
// folder, which tells so until an Unpack has mended it, one that finds every
// tool as it should be included. What a killed one left behind is cleared.
func TestUnpackCutShortIsTold(t *testing.T) {
	home := t.TempDir()
	l := Layout{DeriveDir: filepath.Join(home, "tools", "derive"), ToolsHome: filepath.Join(home, "tools")}
	if _, err := l.Unpack(t.Context(), release("old")); err != nil {
		t.Fatal(err)
	}
	// a folder where b.mjs goes stops the second rename
	b := filepath.Join(l.DeriveDir, "b.mjs")
	if err := os.Remove(b); err != nil {
		t.Fatal(err)
	}
	in := write(t, l.DeriveDir, "b.mjs/in/the-way", "")
	if _, err := l.Unpack(t.Context(), release("new")); err == nil {
		t.Fatal("an Unpack over a folder in a tool's place succeeded")
	}
	if got := tree(t, l.DeriveDir); got["a.mjs"] != "new" {
		t.Fatalf("the folder holds %q, want a.mjs renamed before b.mjs failed", got)
	}
	if !Unfinished(l.DeriveDir) {
		t.Error("a folder with one new tool does not tell that it is unfinished")
	}
	if err := os.RemoveAll(filepath.Dir(filepath.Dir(in))); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Unpack(t.Context(), release("new")); err != nil || Unfinished(l.DeriveDir) {
		t.Errorf("the next Unpack: %v, unfinished %v", err, Unfinished(l.DeriveDir))
	}

	// a server killed while it wrote, and one killed as it was done
	write(t, filepath.Join(l.DeriveDir, unfinished), "a.mjs", "half")
	if !Unfinished(l.DeriveDir) {
		t.Error("a folder with a tool half written does not tell that it is unfinished")
	}
	if written, err := l.Unpack(t.Context(), release("new")); err != nil || len(written) != 0 {
		t.Errorf("an Unpack with nothing to change wrote %q, %v", written, err)
	}
	if got := names(t, l.DeriveDir); !slices.Equal(got, []string{manifest, "a.mjs", "b.mjs"}) {
		t.Errorf("the folder has %q, want nothing of the killed Unpack's", got)
	}
}

// Two Unpacks at once, as a server's and spiffa setup's, do not mix: each
// waits for the other, and the folder is the last one's, whole.
func TestUnpackLocks(t *testing.T) {
	home := t.TempDir()
	l := Layout{DeriveDir: filepath.Join(home, "tools", "derive"), ToolsHome: filepath.Join(home, "tools")}
	if err := os.MkdirAll(l.ToolsHome, 0o700); err != nil {
		t.Fatal(err)
	}
	unlock, err := filelock.Lock(t.Context(), filepath.Join(l.ToolsHome, ".lock"))
	if err != nil {
		t.Fatal(err)
	}
	soon, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if written, err := l.Unpack(soon, release("a")); !errors.Is(err, context.DeadlineExceeded) || len(written) != 0 {
		t.Errorf("Unpack while another holds the lock: %q, %v; want it to wait", written, err)
	}
	if _, err := os.Stat(l.DeriveDir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the tools' folder while another holds the lock: %v, want none", err)
	}
	unlock()

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			text := strconv.Itoa(i)
			if _, err := l.Unpack(t.Context(), release(text, "only-"+text)); err != nil {
				t.Errorf("Unpack %d: %v", i, err)
			}
		})
	}
	wg.Wait()
	got := tree(t, l.DeriveDir)
	delete(got, manifest)
	text := got["a.mjs"]
	if want := map[string]string{"a.mjs": text, "b.mjs": text, "only-" + text: text}; !maps.Equal(got, want) || Unfinished(l.DeriveDir) {
		t.Errorf("after 8 Unpacks at once the folder holds %q (unfinished %v), want one release, whole", got, Unfinished(l.DeriveDir))
	}
}

// A tools folder that leads into a checkout, as someone who works on the
// tools may link it, is the checkout's: Unpack writes nothing there.
func TestUnpackLeavesALinkedCheckout(t *testing.T) {
	repo := t.TempDir()
	write(t, repo, "go.mod", "module x\n")
	mine := write(t, repo, "derive/a.mjs", "mine")
	for what, link := range map[string]string{"tools/derive": "derive", "tools": ""} {
		home := t.TempDir()
		at := filepath.Join(home, filepath.FromSlash(what))
		if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(repo, link), at); err != nil {
			t.Skipf("no symbolic links here: %v", err)
		}
		l := Layout{DeriveDir: filepath.Join(home, "tools", "derive"), ToolsHome: filepath.Join(home, "tools")}
		if written, err := l.Unpack(t.Context(), release("new")); err != nil || len(written) != 0 {
			t.Errorf("Unpack with %s leading into a checkout wrote %q, %v", what, written, err)
		}
		if got := tree(t, filepath.Dir(mine)); len(got) != 1 || got["a.mjs"] != "mine" {
			t.Errorf("with %s leading into it, the checkout's derive/ holds %q", what, got)
		}
	}

	// a link to another folder, such as one on another disk, is the tools'
	home, disk := t.TempDir(), filepath.Join(t.TempDir(), "disk")
	if err := os.Mkdir(disk, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(disk, filepath.Join(home, "tools")); err != nil {
		t.Fatal(err)
	}
	l := Layout{DeriveDir: filepath.Join(home, "tools", "derive"), ToolsHome: filepath.Join(home, "tools")}
	if written, err := l.Unpack(t.Context(), release("new")); err != nil || len(written) != 2 {
		t.Errorf("Unpack with tools/ on another disk wrote %q, %v; want both tools", written, err)
	}
}
