package cli

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/gittest"
)

// withChar06 is an env where claude-code published char-06, its part
// char-06/head, and lamp; it returns the env and the agent.
func withChar06(t *testing.T) (*env, *env) {
	t.Helper()
	e := newEnv(t)
	image := "image=" + filepath.Join(e.writeFiles("char.png"), "char.png")
	claude := e.with("SPIFFA_AGENT=claude-code")
	for _, slug := range []string{"char-06", "char-06/head", "lamp"} {
		claude.ok("publish", slug, "--kind", "image", "--file", image)
	}
	return e, claude
}

// An agent's rename files a request for the owner, checked first; once
// allowed, the old slug leads to the renamed asset.
func TestRenameCommandAgent(t *testing.T) {
	t.Parallel()
	e, claude := withChar06(t)
	out := claude.ok("rename", "char-06", "char-07", "--reason", "a wrong name", "--session", "s1")
	if !asked.MatchString(out) || strings.Count(out, "\n") != 1 {
		t.Errorf("the agent's rename: %q", out)
	}
	if out := claude.ok("requests"); !strings.Contains(out, "pending  rename char-06 to char-07  by claude-code at ") ||
		!strings.HasSuffix(out, `  "a wrong name"`+"\n") {
		t.Errorf("requests: %q", out)
	}
	if out := claude.fails("rename", "char-06", "lamp"); out != "spiffa: lamp is taken by an asset\n" {
		t.Errorf("a rename onto a taken slug: %q", out)
	}
	if out := claude.fails("rename", "char-06"); out != "spiffa: usage: spiffa rename OLD NEW [--entry-of ASSET] [--reason TEXT] [--session ID]\n" {
		t.Errorf("rename without a new slug: %q", out)
	}
	var pending []api.Request
	e.call(http.MethodGet, "/api/requests", nil, &pending)
	if len(pending) != 1 {
		t.Fatalf("pending requests: %+v", pending)
	}
	e.call(http.MethodPost, "/api/requests/"+pending[0].ID+"/allow", nil, nil)
	var detail api.AssetDetail
	e.call(http.MethodGet, "/api/assets/char-06", nil, &detail)
	if detail.Slug != "char-07" || detail.RenamedFrom != "char-06" {
		t.Errorf("char-06 once allowed leads to %q, renamed from %q", detail.Slug, detail.RenamedFrom)
	}
}

// An agent's rename with --entry-of asks to take that asset's assets.json
// entry too.
func TestRenameCommandEntryOf(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := gittest.New(t)
	e.dir = r.Dir
	model := "model=" + filepath.Join(e.writeFiles("model.glb"), "model.glb")
	claude := e.with("SPIFFA_AGENT=claude-code")
	claude.ok("publish", "old-lamp", "--kind", "model", "--file", model)
	e.ok("assets", "init", r.Dir, "--owner")
	claude.ok("publish", "char-06", "--kind", "model", "--file", model)

	if out := claude.fails("rename", "old-lamp", "lamp", "--entry-of", "char-06"); out != "spiffa: char-06 carries no assets.json entry\n" {
		t.Errorf("taking the entry of an asset with none: %q", out)
	}
	out := claude.ok("rename", "char-06", "lamp", "--entry-of", "old-lamp")
	if !asked.MatchString(out) {
		t.Errorf("the agent's rename with --entry-of: %q", out)
	}
	if out := claude.ok("requests"); !strings.Contains(out, "pending  rename char-06 to lamp, taking old-lamp's assets.json entry  by claude-code at ") {
		t.Errorf("requests: %q", out)
	}
}

// The owner renames at once: the asset and each of its parts.
func TestRenameCommandOwner(t *testing.T) {
	t.Parallel()
	e, _ := withChar06(t)
	if out := e.ok("rename", "char-06", "char-07", "--owner"); out != "Renamed char-06 to char-07.\nRenamed char-06/head to char-07/head.\n" {
		t.Errorf("the owner's rename: %q", out)
	}
	if out := e.ok("rename", "lamp", "old-lamp", "--owner"); out != "Renamed lamp to old-lamp.\n" {
		t.Errorf("the owner's rename of an asset with no parts: %q", out)
	}
	if out := e.fails("rename", "char-07/head", "head", "--owner"); out != "spiffa: char-07/head is a part: rename char-07, and its parts follow\n" {
		t.Errorf("the owner's rename of a part: %q", out)
	}
	if out := e.ok("help"); !strings.Contains(out, "spiffa rename OLD NEW [--entry-of ASSET]") {
		t.Errorf("spiffa help does not name spiffa rename:\n%s", out)
	}
}
