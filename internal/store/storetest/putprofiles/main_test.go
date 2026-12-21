package main

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/store"
)

// The profiles of a spec are written unclaimed, as spiffa.json gives them,
// and written again when put again; a spec spiffa.json could not give is
// refused, and so is a home of the real user's.
func TestPutWritesUnclaimedProfiles(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte("export function render() {}"), 0o644); err != nil {
		t.Fatal(err)
	}
	spec := filepath.Join(t.TempDir(), "spec.json")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(spec, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"profiles": {"fake": {"form": "file", "path": "` + filepath.ToSlash(filepath.Join(dir, "index.js")) + `", "entry": "index.js", "title": "Fake look"}}}`)
	if err := put(t.Context(), home, spec); err != nil {
		t.Fatal(err)
	}
	write(`{"profiles": {"fake": {"form": "file", "path": "` + filepath.ToSlash(filepath.Join(dir, "index.js")) + `", "entry": "index.js", "title": "Fake look",
		"ui": {"hide": ["tint"]}}}}`)
	if err := put(t.Context(), home, spec); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p, err := s.Profile(t.Context(), "", "fake")
	if err != nil || p.Project != "" || p.Title != "Fake look" || p.Form != "file" || string(p.UI) != `{"hide": ["tint"]}` {
		t.Errorf("the fake profile = %+v, %v, want it unclaimed with its ui", p, err)
	}

	write(`{"profiles": {"fake": {"form": "file", "path": "index.js", "entry": "index.js"}}}`)
	if err := put(t.Context(), home, spec); err == nil {
		t.Error("a relative path was put")
	}
	write(`{"profiles": {"fake": {"form": "file", "path": "/x/index.mjs", "entry": "index.mjs"}}}`)
	if err := put(t.Context(), home, spec); err == nil {
		t.Error("an entry that is no .js file was put")
	}
	// the real user's, whatever HOME says; the spec is none, so nothing is
	// written should the refusal fail
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	if err := put(t.Context(), filepath.Join(u.HomeDir, ".spiffa"), filepath.Join(t.TempDir(), "none.json")); err == nil ||
		!strings.Contains(err.Error(), "refusing") {
		t.Errorf("putting into the real home: %v, want it refused", err)
	}
}
