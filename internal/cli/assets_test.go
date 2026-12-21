package cli

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/assetsfile"
	"github.com/spiffa/spiffa/internal/gittest"
)

// initEnv is an env whose agent published, from a checkout with no
// assets.json, the models prop-spruce-mature, kit-spruce-mature and char-06,
// which the owner approved, and a draft; and that agent.
func initEnv(t *testing.T) (*env, *env, *gittest.Repo) {
	t.Helper()
	e := newEnv(t)
	r := gittest.New(t)
	e.dir = r.Dir
	files := e.writeFiles("model.glb")
	claude := e.with("CLAUDECODE=1")
	for _, slug := range []string{"prop-spruce-mature", "kit-spruce-mature", "char-06"} {
		claude.ok("publish", slug, "--kind", "model", "--file", "model="+filepath.Join(files, "model.glb"))
	}
	claude.ok("publish", "prop-test-bale", "--kind", "model", "--draft", "--file", "model="+filepath.Join(files, "model.glb"))
	e.call(http.MethodPost, "/api/assets/char-06/-/versions/1/verdict", map[string]any{"value": "approved"}, nil)
	return e, claude, r
}

// The dry run prints the prefixes it strips (--strip), a line an entry,
// then the merges, the kept full slugs and what is left out, and writes
// nothing.
func TestAssetsInitDryRunPrintsPlan(t *testing.T) {
	t.Parallel()
	_, claude, r := initEnv(t)

	want := "char-06  model  game  accepted v1  ← char-06\n" +
		"spruce-mature  model  game  wip v0  ← kit-spruce-mature, prop-spruce-mature\n" +
		"Merges:\n" +
		"  spruce-mature ← kit-spruce-mature, prop-spruce-mature\n" +
		"Left out:\n" +
		"  prop-test-bale: a test asset: it has no version but drafts\n"
	if out := claude.ok("assets", "init", r.Dir, "--dry-run", "--strip", "prop-,kit-"); out != "Strips: prop-, kit-\n"+want {
		t.Errorf("assets init --dry-run --strip:\n%s\nwant:\n%s", out, want)
	}
	plain := "char-06  model  game  accepted v1  ← char-06\n" +
		"kit-spruce-mature  model  game  wip v0  ← kit-spruce-mature\n" +
		"prop-spruce-mature  model  game  wip v0  ← prop-spruce-mature\n" +
		"Left out:\n" +
		"  prop-test-bale: a test asset: it has no version but drafts\n"
	if out := claude.ok("assets", "init", r.Dir, "--dry-run"); out != plain {
		t.Errorf("assets init --dry-run, stripping nothing:\n%s\nwant:\n%s", out, plain)
	}
	if _, err := os.Stat(filepath.Join(r.Dir, "assets.json")); err == nil {
		t.Error("the dry run wrote assets.json")
	}
}

// An agent's init asks the owner; the owner's writes at once.
func TestAssetsInitFilesRequest(t *testing.T) {
	t.Parallel()
	e, claude, r := initEnv(t)

	out := claude.ok("assets", "init", r.Dir, "--reason", "the first fill")
	if !strings.HasPrefix(out, "Asked the owner: request ") || !strings.Contains(out, "/requests#r-") {
		t.Errorf("assets init as an agent:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(r.Dir, "assets.json")); err == nil {
		t.Error("the agent's init wrote assets.json")
	}
	held := "assets.json first fill held for a branch, since Spiffa never writes the main checkout " + r.Dir +
		": pick it into your worktree with spiffa assets pick --all, and commit it with your work\n"
	if out := e.ok("assets", "init", r.Dir, "--owner"); out != held {
		t.Errorf("assets init as the owner:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(r.Dir, "assets.json")); err == nil {
		t.Error("the owner's init wrote the main checkout's assets.json")
	}
	if got := e.fails("assets", "init", "--owner"); !strings.Contains(got, "usage: spiffa assets init FOLDER") {
		t.Errorf("assets init with no folder: %q", got)
	}
}

// spiffa assets pending lists what waits for a branch; spiffa assets pick
// writes it into the agent's worktree and is refused in the main checkout.
func TestAssetsPendingAndPick(t *testing.T) {
	t.Parallel()
	e, claude, r := initEnv(t)
	e.ok("assets", "init", r.Dir, "--owner")

	out := claude.ok("assets", "pending")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "char-06: new entry: model, use game, accepted v1 · init · ") {
		t.Fatalf("assets pending:\n%s", out)
	}
	if got := claude.fails("assets", "pick", "--all"); !strings.Contains(got, r.Dir+" is the project's main checkout") {
		t.Errorf("a pick in main: %q", got)
	}
	if got := claude.fails("assets", "pick"); !strings.Contains(got, "usage: spiffa assets init FOLDER") {
		t.Errorf("a pick of nothing: %q", got)
	}
	wt := filepath.Join(filepath.Dir(r.Dir), "wt")
	r.Git("worktree", "add", "-q", "-b", "chore/assets", wt)
	inWT := *claude
	inWT.dir = wt
	out = inWT.ok("assets", "pick", "char-06")
	if !strings.HasPrefix(out, "assets.json updated in "+wt+": commit it with your work\n  char-06: new entry") {
		t.Errorf("assets pick char-06:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(wt, "assets.json")); err != nil {
		t.Errorf("the pick wrote no assets.json in the worktree: %v", err)
	}
	if out := claude.ok("assets", "pending", "--project", wt); !strings.Contains(out, "picked into "+wt+" by claude-code, waiting for its merge") {
		t.Errorf("assets pending after the pick:\n%s", out)
	}
}

// spiffa assets adopt: an agent's asks the owner, the owner's restores main's
// file at once.
func TestAssetsAdopt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := gittest.New(t)
	const id = "0193a4f0-0000-7000-8000-000000000301"
	head := string(assetsfile.New("", []assetsfile.Entry{{ID: id, Name: "char-06", Kind: "image", Use: "game", Status: "wip"}}))
	r.Commit("assets.json", head, "assets")
	e.dir = r.Dir
	e.ok("project", "add", r.Dir)
	dirty := strings.Replace(head, `"wip"`, `"accepted"`, 1)
	if err := os.WriteFile(filepath.Join(r.Dir, "assets.json"), []byte(dirty), 0o644); err != nil {
		t.Fatal(err)
	}
	claude := e.with("CLAUDECODE=1")
	if out := claude.ok("assets", "adopt", "--reason", "main is dirty"); !strings.HasPrefix(out, "Asked the owner: request ") {
		t.Errorf("assets adopt as an agent:\n%s", out)
	}
	if out := e.ok("assets", "adopt", "--owner"); out != "assets.json in "+r.Dir+" restored to HEAD's; 1 change held for a branch: pick them into a worktree with spiffa assets pick\n" {
		t.Errorf("assets adopt as the owner:\n%s", out)
	}
	if got, _ := os.ReadFile(filepath.Join(r.Dir, "assets.json")); string(got) != head {
		t.Errorf("main's assets.json after the adopt:\n%s", got)
	}
	if out := claude.ok("assets", "pending"); !strings.HasPrefix(out, "char-06: status accepted · adopt · ") {
		t.Errorf("assets pending after the adopt:\n%s", out)
	}
}
