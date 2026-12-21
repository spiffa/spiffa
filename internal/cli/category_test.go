package cli

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/assetsfile"
	"github.com/spiffa/spiffa/internal/gittest"
)

// publish --category gives the asset its category.
func TestPublishCategoryFlag(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := e.writeFiles("front.png")
	claude := e.with("CLAUDECODE=1")
	out := claude.ok("publish", "char-06", "--kind", "image", "--file", "image="+filepath.Join(files, "front.png"), "--category", "characters/heroes")
	if !strings.HasPrefix(out, "Published char-06 v1: ") {
		t.Errorf("publish --category:\n%s", out)
	}
	var a api.AssetDetail
	e.call(http.MethodGet, "/api/assets/char-06", nil, &a)
	if a.Category != "characters/heroes" {
		t.Errorf("char-06's category = %q, want characters/heroes", a.Category)
	}
	if got := claude.fails("publish", "char-06", "--file", "image="+filepath.Join(files, "front.png"), "--category", "Characters"); !strings.Contains(got, `category "Characters": use lowercase words`) {
		t.Errorf("publish --category Characters: %q", got)
	}
}

// spiffa category ASSET prints the asset's category, a part's with its
// root's name; with a category it sets it, writing it into the entry of
// the checkout's assets.json, and --clear sets none. A part's set is
// refused in the server's words.
func TestCategoryCommand(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := gittest.New(t)
	const id = "0193a4f0-0000-7000-8000-000000000301"
	r.Commit("assets.json", string(assetsfile.New("", []assetsfile.Entry{{ID: id, Name: "char-06", Kind: "image", Use: "game", Status: "wip"}})), "assets")
	// a branch's worktree: Spiffa never writes the main checkout
	wt := filepath.Join(filepath.Dir(r.Dir), "wt")
	r.Git("worktree", "add", "-q", "-b", "feat/char", wt)
	e.dir = wt
	files := e.writeFiles("front.png")
	claude := e.with("CLAUDECODE=1")
	for _, slug := range []string{"char-06", "char-06/head"} {
		claude.ok("publish", slug, "--kind", "image", "--file", "image="+filepath.Join(files, "front.png"))
	}
	e.waitForEntry("char-06", id)
	written := "assets.json updated in " + wt + ": commit it with your work\n"

	if got := claude.ok("category", "char-06"); got != "char-06  none\n" {
		t.Errorf("spiffa category char-06 = %q", got)
	}
	if got := claude.ok("category", "char-06", "characters/heroes"); got != "Category of char-06: characters/heroes\n"+written {
		t.Errorf("spiffa category char-06 characters/heroes = %q", got)
	}
	if got := claude.ok("category", "char-06"); got != "char-06  characters/heroes\n" {
		t.Errorf("spiffa category char-06 after the set = %q", got)
	}
	if got := claude.ok("category", "char-06/head"); got != "char-06/head  characters/heroes  (char-06's)\n" {
		t.Errorf("spiffa category char-06/head = %q", got)
	}
	const part = "spiffa: char-06/head is a part: it shows char-06's category; set it on char-06\n"
	if got := claude.fails("category", "char-06/head", "characters/heads"); got != part {
		t.Errorf("a part's set = %q, want %q", got, part)
	}
	if got := claude.ok("category", "char-06", "--clear"); got != "Category of char-06: none\n"+written {
		t.Errorf("spiffa category char-06 --clear = %q", got)
	}
	if got := claude.ok("category", "char-06"); got != "char-06  none\n" {
		t.Errorf("spiffa category char-06 after --clear = %q", got)
	}
	// a publish's category is written too, and says so
	if got := claude.ok("publish", "char-06", "--file", "image="+filepath.Join(files, "front.png"), "--category", "characters/people"); !strings.HasPrefix(got, "Published char-06 v2: ") || !strings.HasSuffix(got, "\n"+written) {
		t.Errorf("publish --category with an entry:\n%s", got)
	}
	for _, args := range [][]string{{"category"}, {"category", "char-06", "characters/heroes", "--clear"}, {"category", "char-06", "a", "b"}} {
		if got := claude.fails(args...); !strings.Contains(got, "usage: spiffa category ASSET") {
			t.Errorf("spiffa %s: %q", strings.Join(args, " "), got)
		}
	}
}

// waitForEntry waits, for 10 seconds at most, until the server's reading
// of assets.json binds the asset slug to the entry id.
func (e *env) waitForEntry(slug, id string) {
	e.t.Helper()
	for until := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		var a api.AssetDetail
		e.call(http.MethodGet, "/api/assets/"+slug, nil, &a)
		if a.EntryID == id {
			return
		}
		if time.Now().After(until) {
			e.t.Fatalf("%s is not bound to the entry %s", slug, id)
		}
	}
}
