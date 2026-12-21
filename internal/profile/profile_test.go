package profile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/links"
)

// A build command is split by shell-word rules and never run by a shell:
// its quotes group words, and a ; is an argument like any other. Its
// {name} placeholders are filled from checked values only.
func TestSplitAndFillCommand(t *testing.T) {
	for cmd, want := range map[string][]string{
		`npm run build -- --copy {copy}`:        {"npm", "run", "build", "--", "--copy", "{copy}"},
		`node "build it.mjs" 'a b' c\ d "x\"y"`: {"node", "build it.mjs", "a b", "c d", `x"y`},
		`node build.mjs ; touch pwned`:          {"node", "build.mjs", ";", "touch", "pwned"},
		`node build.mjs $HOME && rm -rf x`:      {"node", "build.mjs", "$HOME", "&&", "rm", "-rf", "x"},
	} {
		got, err := SplitCommand(cmd)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("SplitCommand(%q) = %q, %v, want %q", cmd, got, err, want)
		}
	}
	for _, cmd := range []string{"", "   ", `node "build.mjs`, `node 'a`} {
		if got, err := SplitCommand(cmd); err == nil {
			t.Errorf("SplitCommand(%q) = %q, want an error", cmd, got)
		}
	}

	argv, err := SplitCommand(`node build.mjs --copy {copy} --out=out/{copy}-{mode} {copy} {} {0}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := Placeholders(argv); !slices.Equal(got, []string{"copy", "mode"}) {
		t.Errorf("Placeholders = %q, want copy and mode once each, in order", got)
	}
	defaults := map[string]string{"copy": "main", "mode": "fast"}
	got, err := Fill(argv, map[string]string{"copy": "try-x"}, defaults)
	want := []string{"node", "build.mjs", "--copy", "try-x", "--out=out/try-x-fast", "try-x", "{}", "{0}"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Fill with copy=try-x = %q, %v, want %q", got, err, want)
	}
	if got, err := Fill(argv, nil, defaults); err != nil || got[3] != "main" {
		t.Errorf("Fill with the defaults = %q, %v", got, err)
	}
	if !slices.Equal(argv[:4], []string{"node", "build.mjs", "--copy", "{copy}"}) {
		t.Errorf("Fill changed the command it was given: %q", argv)
	}

	long := strings.Repeat("a", 41)
	for _, c := range []struct {
		args       map[string]string
		defaults   map[string]string
		wantInText string
	}{
		{map[string]string{"branch": "main"}, defaults, "{branch}"},
		{map[string]string{"copy": "../x"}, defaults, `copy`},
		{map[string]string{"copy": "A"}, defaults, `copy`},
		{map[string]string{"copy": "a;b"}, defaults, `copy`},
		{map[string]string{"copy": "-rf"}, defaults, `copy`},
		{map[string]string{"copy": ""}, defaults, `copy`},
		{map[string]string{"copy": long}, defaults, `copy`},
		{nil, map[string]string{"copy": "main"}, "{mode}"},
		{nil, map[string]string{"copy": "main", "mode": "Fast"}, "mode"},
	} {
		got, err := Fill(argv, c.args, c.defaults)
		if err == nil || !strings.Contains(err.Error(), c.wantInText) {
			t.Errorf("Fill(%v over %v) = %q, %v; want an error naming %s", c.args, c.defaults, got, err, c.wantInText)
		}
	}
	if got, err := Fill(argv, map[string]string{"copy": strings.Repeat("a", 40), "mode": "0-9"}, nil); err != nil || got[3] != strings.Repeat("a", 40) {
		t.Errorf("Fill with 40 characters and a digit first = %q, %v", got, err)
	}
	if got, err := Fill([]string{"node", "dist/x.js"}, nil, nil); err != nil || !slices.Equal(got, []string{"node", "dist/x.js"}) {
		t.Errorf("Fill of a command without placeholders = %q, %v", got, err)
	}
}

// A build command's argument list is written back as the command it was
// split from: plain words as they are, braces too, and quoted only when a
// word needs it to split the same again.
func TestJoinCommand(t *testing.T) {
	for _, c := range []struct {
		argv []string
		want string
	}{
		{[]string{"npm", "run", "build", "--", "--copy", "{copy}"}, "npm run build -- --copy {copy}"},
		{[]string{"node", "build.mjs", ";", "$HOME", "&&", "x"}, "node build.mjs ; $HOME && x"},
		{[]string{"node", "build it.mjs", "", `x"y`}, `node 'build it.mjs' '' x\"y`},
	} {
		got := JoinCommand(c.argv)
		if got != c.want {
			t.Errorf("JoinCommand(%q) = %q, want %q", c.argv, got, c.want)
		}
		if back, err := SplitCommand(got); err != nil || !slices.Equal(back, c.argv) {
			t.Errorf("SplitCommand(%q) = %q, %v, want %q again", got, back, err, c.argv)
		}
	}
}

// A build's output is every file stored, a gzip twin of each JS, CSS and
// JSON file, and a manifest in Spiffa's own format, whose hash names the
// build: the same files make the same manifest.
func TestStoreOutputManifest(t *testing.T) {
	home := t.TempDir()
	fs, err := files.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	contents := map[string]string{"entry.js": "import './sub/x.mjs'", "sub/x.mjs": "export {}", "look.css": "body{}", "data.json": "{}",
		"sub/deep/x.wasm": "\x00asm", "brush.ktx2": "ktx"}
	for name, text := range contents {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := links.Dir(filepath.Join(dir, "sub"), filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	paths, err := Walk(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(paths)); !slices.Equal(got, []string{"brush.ktx2", "data.json", "entry.js", "look.css", "sub/deep/x.wasm", "sub/x.mjs"}) {
		t.Errorf("Walk = %q", got)
	}
	ingest := func(path string) (files.Blob, error) { return fs.IngestPath(t.Context(), path, []string{dir}) }
	out, err := StoreOutput(t.Context(), fs, "fake", "entry.js", paths, nil, ingest)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(fs.Path(out.Manifest.Hash))
	if err != nil {
		t.Fatal(err)
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), `{"spiffaProfileBuild":1,"profile":"fake","entry":"entry.js","files":{"brush.ktx2":`) || out.Manifest.MIME != "application/json" {
		t.Errorf("the manifest = %s (%s)", data, out.Manifest.MIME)
	}
	for name, text := range contents {
		f := m.Files[name]
		sum := sha256.Sum256([]byte(text))
		if f.Hash != hex.EncodeToString(sum[:]) || f.Size != int64(len(text)) || (f.GZ != "") != files.Gzipped(name) {
			t.Errorf("%s in the manifest: %+v", name, f)
		}
		if f.GZ != "" {
			if _, err := os.Stat(fs.Path(f.GZ)); err != nil {
				t.Errorf("the twin of %s: %v", name, err)
			}
		}
	}
	// the files, 4 twins and the manifest, for the database to record
	if len(out.Blobs) != len(contents)+4+1 || !slices.Contains(out.Blobs, out.Manifest) {
		t.Errorf("the blobs to record: %d %+v", len(out.Blobs), out.Blobs)
	}
	// the output hash is the manifest's, the twins and format left out
	if want, err := OutputHash(m); err != nil || out.Hash != want || out.Hash == out.Manifest.Hash {
		t.Errorf("the output hash = %q, want OutputHash of the manifest, %q (%v), not the manifest's blob %s", out.Hash, want, err, out.Manifest.Hash)
	}
	again, err := StoreOutput(t.Context(), fs, "fake", "entry.js", paths, nil, ingest)
	if err != nil || again.Manifest != out.Manifest || again.Hash != out.Hash {
		t.Errorf("the same files again: %+v, %v, want the manifest %s and the output %s", again, err, out.Manifest.Hash, out.Hash)
	}
	if other, err := StoreOutput(t.Context(), fs, "other", "entry.js", paths, nil, ingest); err != nil || other.Hash == out.Hash || other.Manifest.Hash == out.Manifest.Hash {
		t.Errorf("another profile's build of the same files: %+v, %v, want another manifest and output", other, err)
	}
	if other, err := StoreOutput(t.Context(), fs, "fake", "look.css", paths, nil, ingest); err != nil || other.Hash == out.Hash {
		t.Errorf("the same files with another entry: %+v, %v, want another output", other, err)
	}
	if _, err := StoreOutput(t.Context(), fs, "fake", "main.js", paths, nil, ingest); !errors.Is(err, ErrNoEntry) || err.Error() != "the entry main.js is not among the build's files" {
		t.Errorf("an entry the output lacks: %v", err)
	}
	// an extra file is stored beside the folder's, and may be the entry; it
	// is never one of them
	extra, err := StoreOutput(t.Context(), fs, "fake", "adapter.js", paths, map[string][]byte{"adapter.js": []byte("export {}")}, ingest)
	if err != nil || extra.Manifest.Hash == out.Manifest.Hash || len(extra.Blobs) != len(out.Blobs)+2 {
		t.Errorf("an extra adapter.js: %+v, %v, want another manifest with the adapter and its twin", extra.Manifest, err)
	}
	// the output hash covers the extra file, as the manifest lists it
	if err == nil {
		var em Manifest
		if data, err := os.ReadFile(fs.Path(extra.Manifest.Hash)); err != nil || json.Unmarshal(data, &em) != nil || em.Files["adapter.js"].Hash == "" {
			t.Errorf("the manifest with an extra adapter.js: %s, %v", data, err)
		} else if want, err := OutputHash(em); err != nil || extra.Hash != want || extra.Hash == out.Hash {
			t.Errorf("the output hash with an extra adapter.js = %q, want %q (%v), not %q", extra.Hash, want, err, out.Hash)
		}
	}
	for _, name := range []string{"entry.js", "../x.js", ""} {
		if _, err := StoreOutput(t.Context(), fs, "fake", "entry.js", paths, map[string][]byte{name: []byte("x")}, ingest); err == nil {
			t.Errorf("an extra file %q was stored", name)
		}
	}
	refused := errors.New("refused")
	if _, err := StoreOutput(t.Context(), fs, "fake", "entry.js", paths, nil, func(string) (files.Blob, error) { return files.Blob{}, refused }); !errors.Is(err, refused) {
		t.Errorf("an ingest that fails: %v", err)
	}
}

// A build's output hash is the SHA-256 of its profile, entry and files as
// canonical JSON: the gzip twins and the manifest's format are left out,
// so the same bytes of the same profile and entry stay one build across Go
// and Spiffa releases; a file's bytes, the profile and the entry each make
// another build.
func TestOutputHash(t *testing.T) {
	hashOf := func(text string) string {
		sum := sha256.Sum256([]byte(text))
		return hex.EncodeToString(sum[:])
	}
	entry, chunk, other := hashOf("entry"), hashOf("chunk"), hashOf("other")
	manifest := func(change func(m *Manifest)) Manifest {
		m := Manifest{Version: manifestVersion, Profile: "fake", Entry: "entry.js", Files: map[string]ManifestFile{
			"entry.js":     {Hash: entry, Size: 5, GZ: hashOf("entry's twin")},
			"sub/<&>.wasm": {Hash: chunk, Size: 5},
		}}
		if change != nil {
			change(&m)
		}
		return m
	}
	outputOf := func(m Manifest) string {
		t.Helper()
		h, err := OutputHash(m)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	withEntry := func(f ManifestFile) func(m *Manifest) { return func(m *Manifest) { m.Files["entry.js"] = f } }
	base := outputOf(manifest(nil))
	want := hashOf(`{"entry":"entry.js","files":{"entry.js":{"hash":"` + entry + `","size":5},"sub/<&>.wasm":{"hash":"` + chunk + `","size":5}},"profile":"fake"}`)
	if base != want {
		t.Errorf("OutputHash = %s, want the SHA-256 of the canonical JSON of the profile, entry and files, %s", base, want)
	}
	for name, change := range map[string]func(m *Manifest){
		"another twin": withEntry(ManifestFile{Hash: entry, Size: 5, GZ: hashOf("another Go's twin")}),
		"no twin":      withEntry(ManifestFile{Hash: entry, Size: 5}),
		"a twin added": func(m *Manifest) { m.Files["sub/<&>.wasm"] = ManifestFile{Hash: chunk, Size: 5, GZ: hashOf("a twin")} },
		"a new format": func(m *Manifest) { m.Version = manifestVersion + 1 },
	} {
		if got := outputOf(manifest(change)); got != base {
			t.Errorf("%s: OutputHash = %s, want the same build, %s", name, got, base)
		}
	}
	for name, change := range map[string]func(m *Manifest){
		"a file's bytes":  withEntry(ManifestFile{Hash: other, Size: 5, GZ: hashOf("entry's twin")}),
		"a file's size":   withEntry(ManifestFile{Hash: entry, Size: 6, GZ: hashOf("entry's twin")}),
		"a file renamed":  func(m *Manifest) { m.Files["main.js"] = m.Files["entry.js"]; delete(m.Files, "entry.js") },
		"a file added":    func(m *Manifest) { m.Files["more.js"] = ManifestFile{Hash: other, Size: 5} },
		"another profile": func(m *Manifest) { m.Profile = "other" },
		"another entry":   func(m *Manifest) { m.Entry = "sub/<&>.wasm" },
	} {
		if got := outputOf(manifest(change)); got == base {
			t.Errorf("%s: OutputHash = %s, want another build", name, got)
		}
	}
}

// A folder that is a symlink, as a copy swapped by renaming a link is, is
// walked where it leads, and its files keep their names under the link, by
// which the allowed folders take them.
func TestWalkLinkedFolder(t *testing.T) {
	copies := t.TempDir()
	real := filepath.Join(copies, "main.3")
	if err := os.MkdirAll(filepath.Join(real, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"entry.js", "sub/x.mjs"} {
		if err := os.WriteFile(filepath.Join(real, filepath.FromSlash(name)), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(copies, "main")
	if err := links.Dir(real, link); err != nil {
		t.Fatal(err)
	}
	paths, err := Walk(link)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"entry.js": filepath.Join(link, "entry.js"), "sub/x.mjs": filepath.Join(link, "sub", "x.mjs")}
	if !maps.Equal(paths, want) {
		t.Errorf("Walk of a linked folder = %q, want %q", paths, want)
	}
	if _, err := Walk(filepath.Join(copies, "gone")); err == nil {
		t.Error("Walk of a folder that is not there: no error")
	}
}
