package cli

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/assetsfile"
	"github.com/spiffa/spiffa/internal/gittest"
)

// An agent adds, updates and deletes a decision, each in answer to the
// owner's Make a decision, and lists them.
func TestDecisionAddUpdateDelete(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := gittest.New(t)
	r.Commit("assets.json", string(assetsfile.New("", nil)), "assets")
	// a branch's worktree: Spiffa never writes the main checkout
	wt := filepath.Join(filepath.Dir(r.Dir), "wt")
	r.Git("worktree", "add", "-q", "-b", "feat/hero", wt)
	e.dir = wt
	files := e.writeFiles("front.png")
	claude := e.with("CLAUDECODE=1")
	claude.ok("publish", "char-06", "--kind", "image", "--file", "image="+filepath.Join(files, "front.png"))
	ask := func(body string) api.Thread {
		var th api.Thread
		e.call(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": body}, &th)
		e.call(http.MethodPost, "/api/threads/"+th.ID+"/decide", map[string]any{}, nil)
		return th
	}
	written := "assets.json updated in " + wt + ": commit it with your work\n"

	brim := ask("the brim")
	out := claude.ok("decision", "add", "char-06", "--text", "Keep the brim at 4 cm", "--from", brim.ID)
	var log api.DecisionLog
	e.call(http.MethodGet, "/api/assets/char-06/-/decisions", nil, &log)
	if len(log.Decisions) != 1 {
		t.Fatalf("the decisions = %+v, want one", log.Decisions)
	}
	id := log.Decisions[0].ID
	if want := "Decision " + id[:8] + " written on char-06.\n" + written; out != want {
		t.Errorf("decision add:\n%s\nwant:\n%s", out, want)
	}

	straw := ask("straw")
	claude.ok("decision", "update", "char-06", id, "--text", "Straw brim at 4 cm", "--from", straw.ID)
	want := id + "  Straw brim at 4 cm  (from " + brim.ID[:8] + "…, " + straw.ID[:8] + "…; refs 0)\n"
	if out := claude.ok("decision", "list", "char-06"); out != want {
		t.Errorf("decision list:\n%s\nwant:\n%s", out, want)
	}

	drop := ask("drop it")
	if out := claude.ok("decision", "delete", "char-06", id, "--for", drop.ID); out != written {
		t.Errorf("decision delete:\n%s\nwant:\n%s", out, written)
	}
	if out := claude.ok("decision", "list", "char-06"); out != "No decisions on char-06 yet.\n" {
		t.Errorf("decision list with none: %q", out)
	}
}
