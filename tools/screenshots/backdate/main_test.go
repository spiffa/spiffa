package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/links"
)

// Only a database under the temp folder is a scratch home's, wherever links
// in its path lead: a folder link there that leads out, a junction on Windows
// among them, makes none of a user's own.
func TestScratch(t *testing.T) {
	root := t.TempDir()
	temp, user := filepath.Join(root, "temp"), filepath.Join(root, "user")
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, temp)
	}
	for _, name := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(name, user)
	}
	database := func(dir string) string {
		t.Helper()
		path := filepath.Join(dir, "spiffa.db")
		if err := errors.Join(os.MkdirAll(dir, 0o755), os.WriteFile(path, nil, 0o600)); err != nil {
			t.Fatal(err)
		}
		return path
	}
	ours := database(filepath.Join(temp, "home"))
	live := database(filepath.Join(user, ".spiffa"))
	beside := database(filepath.Join(root, "temp-other"))
	database(filepath.Join(temp, "user", ".spiffa"))
	link := func(to, name string) string {
		t.Helper()
		at := filepath.Join(temp, name)
		if err := links.Dir(to, at); err != nil {
			t.Fatal(err)
		}
		return filepath.Join(at, "spiffa.db")
	}
	for path, refused := range map[string]string{
		ours:                                "",
		link(filepath.Dir(ours), "to ours"): "",
		live:                                "it is in the Spiffa home",
		link(filepath.Dir(live), "to live"): "it is in the Spiffa home",
		beside:                              "not under the temp folder",
		link(filepath.Dir(beside), "out"):   "not under the temp folder",
		filepath.Join(temp, "none.db"):      "none.db",
	} {
		if err := scratch(path); (err == nil) != (refused == "") || err != nil && !strings.Contains(err.Error(), refused) {
			t.Errorf("scratch(%s) = %v, want it refused with %q", path, err, refused)
		}
	}

	// a user whose own folder is under the temp folder has a Spiffa home still
	t.Setenv("HOME", filepath.Join(temp, "user"))
	t.Setenv("USERPROFILE", filepath.Join(temp, "user"))
	if err := scratch(filepath.Join(temp, "user", ".spiffa", "spiffa.db")); err == nil || !strings.Contains(err.Error(), "it is in the Spiffa home") {
		t.Errorf("the Spiffa home of a user under the temp folder: %v", err)
	}
}
