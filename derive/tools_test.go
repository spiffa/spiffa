package derivetools

import (
	"bytes"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The binary holds every script and page of this folder and the two files
// that pin their packages, byte for byte, and nothing else: no test file,
// and no tool that names the tests' folder, which a release does not have.
func TestEmbeddedToolsAreTheFolder(t *testing.T) {
	want := map[string][]byte{}
	for _, pattern := range []string{"*.mjs", "*.html", "package.json", "package-lock.json"} {
		names, err := filepath.Glob(pattern)
		if err != nil || len(names) == 0 {
			t.Fatalf("%s names %q here, %v; want the tools", pattern, names, err)
		}
		for _, name := range names {
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			want[name] = data
		}
	}
	got := map[string][]byte{}
	err := fs.WalkDir(Files, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		got[path], err = Files.ReadFile(path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if names, all := slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)); !slices.Equal(names, all) {
		t.Fatalf("the binary holds %q, want %q", names, all)
	}
	for name, data := range got {
		if !bytes.Equal(data, want[name]) {
			t.Errorf("the embedded %s is not the file here", name)
		}
		if bytes.Contains(data, []byte("testfixtures")) {
			t.Errorf("%s names testfixtures/, which the binary does not hold", name)
		}
	}
}
