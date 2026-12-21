package cli

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
)

// The owner purges a version's files with spiffa purge, which an agent may
// not; spiffa gc collects garbage, the owner's too, and with --dry-run says
// what it would remove, which an agent may ask as well, since it changes
// nothing.
func TestPurgeAndGC(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := e.writeFiles("hero.png")
	claude := e.with("CLAUDECODE=1")
	claude.ok("publish", "hero", "--kind", "image", "--file", "image="+filepath.Join(files, "hero.png"))

	if out := claude.fails("purge", "hero", "1"); !strings.Contains(out, "only the owner can purge a version's files") {
		t.Errorf("an agent's purge: %q", out)
	}
	if out := e.ok("purge", "hero", "1", "--owner"); out != "Purged the files of hero v1: the next garbage collection a day on removes them; the version and its threads stay.\n" {
		t.Errorf("purge: %q", out)
	}
	var v api.VersionDetail
	e.call(http.MethodGet, "/api/assets/hero/-/versions/1", nil, &v)
	if len(v.Files) != 1 || v.Files[0].Hash != "" || v.Files[0].Purged == "" {
		t.Errorf("v1's files once purged: %+v", v.Files)
	}
	if out, want := e.ok("version", "hero", "1"), "image · hero.png · purged: "+stamp(v.Files[0].Purged)+"\n"; out != want {
		t.Errorf("version 1 once purged: %q, want %q", out, want)
	}
	if out := e.fails("purge", "hero", "--owner"); !strings.Contains(out, "usage: spiffa purge ASSET N") {
		t.Errorf("purge without a version: %q", out)
	}

	if out := claude.fails("gc"); !strings.Contains(out, "only the owner can collect garbage") {
		t.Errorf("an agent's gc: %q", out)
	}
	if out := claude.ok("gc", "--dry-run"); !strings.HasPrefix(out, "A dry run: nothing was removed. A collection now would remove:\n") {
		t.Errorf("an agent's gc --dry-run: %q", out)
	}
	if out := e.ok("gc", "--dry-run"); !strings.HasPrefix(out, "A dry run: nothing was removed. A collection now would remove:\n") ||
		!strings.Contains(out, "\n  blobs              0\n") {
		t.Errorf("gc --dry-run: %q", out)
	}
	if out := e.ok("gc", "--owner"); !strings.HasPrefix(out, "Garbage collected:\n") || !strings.Contains(out, "\n  unseen devices     0\n") {
		t.Errorf("gc: %q", out)
	}
}
