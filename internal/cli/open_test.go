package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/install"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

func reviewID(t *testing.T, out string) string {
	t.Helper()
	m := regexp.MustCompile(`review (\S+),`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no review id in %q", out)
	}
	return m[1]
}

func TestARangeNeedsNoDefaultBranch(t *testing.T) {
	e := newEnv(t)
	r := gittest.New(t)
	r.Git("branch", "-m", "main", "trunk")
	r.Git("checkout", "-q", "-b", "feat")
	r.Commit("b.txt", "b\n", "b")
	e.dir = r.Dir
	for _, args := range [][]string{{"trunk..feat"}, {"trunk...feat"}} {
		if out := e.ok(append([]string{"open", "--no-browser"}, args...)...); !strings.HasPrefix(out, "feat\n") {
			t.Errorf("open %v: %q", args, out)
		}
	}
	if got := e.fails("open", "--no-browser", "feat"); got != "spiffa: no default branch found; pass --base\n" {
		t.Errorf("open feat: %q", got)
	}
	if got := e.fails("open", "--no-browser", "trunk..-x"); got != "spiffa: not a ref: -x\n" {
		t.Errorf("open trunk..-x: %q", got)
	}
	// both ranges are the same review
	if out := e.ok("list"); strings.Count(out, "\n") != 1 {
		t.Errorf("list: %q", out)
	}
}

func TestADetachedHeadOpensByCommit(t *testing.T) {
	e := newEnv(t)
	r := stack(t)
	r.Git("checkout", "-q", "--detach", "part-1")
	e.dir = r.Dir
	sha, full := r.Git("rev-parse", "--short", "HEAD"), r.Git("rev-parse", "HEAD")
	out := e.ok("open", "--no-browser")
	if !strings.HasPrefix(out, sha+"\n") {
		t.Fatalf("open on a detached HEAD: %q", out)
	}
	var review api.AssetDetail
	e.call(http.MethodGet, "/api/assets/"+reviewID(t, out), nil, &review)
	var meta struct{ Items []struct{ Head string } }
	if err := json.Unmarshal(review.Meta, &meta); err != nil || meta.Items[0].Head != full {
		t.Errorf("the item's head is %+v (%v), want %s", meta, err, full)
	}
}

func TestShortAndUnknownThreadIDs(t *testing.T) {
	e := newEnv(t)
	r := stack(t)
	e.dir = r.Dir
	id := reviewID(t, e.ok("open", "--no-browser", "--base", "main", "part-1"))
	var one, two api.Thread
	e.call(http.MethodPost, "/api/assets/"+id+"/-/threads", map[string]any{"body": "one"}, &one)
	e.call(http.MethodPost, "/api/assets/"+id+"/-/threads", map[string]any{"body": "two"}, &two)
	if got := e.fails("resolve", "1"); got != "spiffa: id \"1\" is too short: give at least 4 characters\n" {
		t.Errorf("resolve 1: %q", got)
	}
	unknown := "ffff"
	if strings.HasPrefix(one.ID, unknown) || strings.HasPrefix(two.ID, unknown) {
		unknown = "eeee"
	}
	if got := e.fails("reply", unknown, "x"); got != "spiffa: no thread "+unknown+"\n" {
		t.Errorf("reply %s: %q", unknown, got)
	}
	if out := e.ok("resolve", one.ID[:8]); out != "thread "+one.ID[:8]+" updated\n" {
		t.Errorf("resolve %s: %q", one.ID[:8], out)
	}
	if got := threads(e, id); got[0].Status != "resolved" || got[1].Status != "open" {
		t.Errorf("resolve %s resolved %+v", one.ID[:8], got)
	}
}

func TestAReviewOutlivesItsWorktree(t *testing.T) {
	e := newEnv(t)
	r := stack(t)
	wt := filepath.Join(filepath.Dir(r.Dir), "wt")
	r.Git("worktree", "add", "-q", wt, "-b", "wt-branch", "part-1")
	e.dir = wt
	id := reviewID(t, e.ok("open", "--no-browser"))
	var root api.Thread
	e.call(http.MethodPost, "/api/assets/"+id+"/-/threads", map[string]any{"body": "x"}, &root)
	r.Git("worktree", "remove", wt)
	e.dir = r.Dir
	sha := r.Git("rev-parse", "--short", "wt-branch")
	if out := e.ok("comments", "--review", id); !strings.Contains(out, fmt.Sprintf("## 1. wt-branch (main...wt-branch at %s)", sha)) {
		t.Errorf("comments after removing the worktree:\n%s", out)
	}
	e.ok("reply", root.ID[:8], "done")
}

func TestCompareAndHeads(t *testing.T) {
	e := newEnv(t)
	r := stack(t)
	e.dir = r.Dir
	first := r.Git("rev-parse", "part-2")
	out := e.ok("open", "--no-browser", "--base", "main", "part-1", "part-2")
	id := reviewID(t, out)
	r.Commit("c.txt", "c\n", "fix review")
	second := r.Git("rev-parse", "--short", "part-2")

	heads := e.ok("heads")
	want := regexp.MustCompile(`^# part-1 → part-2\n` + regexp.QuoteMeta(e.in()) + `/a/` + id + `\n\n## 1\. part-1\n[0-9a-f]{7}  \d{4}-\d\d-\d\d \d\d:\d\d  \(current\)\n\n## 2\. part-2\n` +
		second + `  \d{4}-\d\d-\d\d \d\d:\d\d  \(current\)\n` + first[:7] + `  \d{4}-\d\d-\d\d \d\d:\d\d\n$`)
	if !want.MatchString(heads) {
		t.Errorf("heads:\n%s", heads)
	}

	link := e.in() + "/a/" + id + "?from=" + first + "#2"
	if out := e.ok("compare", first[:7], "--item", "2"); out != "part-2: "+first[:7]+" → "+second+", 1 commit\n"+link+"\n" {
		t.Errorf("compare:\n%s", out)
	}
	if got := e.opened(); len(got) != 1 || got[0] != link {
		t.Errorf("the browser opened %v, want %s", got, link)
	}
	main := r.Git("rev-parse", "main")
	mainShort := r.Git("rev-parse", "--short", "main")
	out = e.ok("compare", first, "--to", "main", "--item", "2", "--review", id, "--no-browser")
	if want := "part-2: " + first[:7] + " → " + mainShort + ", 0 commits (" + first[:7] + " is not an ancestor: the branch was rebased)\n" + e.in() + "/a/" + id + "?from=" + first + "&to=" + mainShort + "#2\n"; out != want {
		t.Errorf("compare --to main:\n%s\nwant:\n%s", out, want)
	}
	if out := e.ok("compare", "main", "--no-browser"); !strings.HasPrefix(out, "part-1: "+main[:7]+" → ") || !strings.Contains(out, ", 1 commit\n") {
		t.Errorf("compare main: %q", out)
	}
	for args, wantErr := range map[string]string{
		"compare":                             "spiffa: usage: spiffa compare COMMIT [--to COMMIT] [--item N] [--review SLUG]\n",
		"compare nope --no-browser":           "spiffa: no commit nope in this repository\n",
		"compare -x --no-browser":             "spiffa: no commit -x in this repository\n",
		"compare main --item 3":               "spiffa: --item must be 1 to 2\n",
		"compare main --item 0":               "spiffa: --item must be 1 to 2\n",
		"compare main --item one":             "spiffa: --item must be 1 to 2\n",
		"compare main --to nope --no-browser": "spiffa: no commit nope in this repository\n",
	} {
		if got := e.fails(strings.Fields(args)...); got != wantErr {
			t.Errorf("spiffa %s: %q, want %q", args, got, wantErr)
		}
	}
}

// Without --review, a checkout reads its own review that was opened or
// written on last, never the review of another worktree of the repository,
// even one with a newer version.
func TestCommentsReadTheReviewOfThisCheckoutOpenedLast(t *testing.T) {
	e := newEnv(t)
	r := stack(t)
	wtA := filepath.Join(filepath.Dir(r.Dir), "wt-a")
	wtB := filepath.Join(filepath.Dir(r.Dir), "wt-b")
	r.Git("worktree", "add", "-q", wtA, "-b", "a", "part-1")
	r.Git("worktree", "add", "-q", wtB, "-b", "b", "part-1")
	header := func(slug, name string) string { return "# " + name + "\n" + e.url() + "/p/repo/a/" + slug + "\n" }

	e.dir = wtA
	a := reviewID(t, e.ok("open", "--no-browser", "--base", "main"))
	e.dir = wtB
	reviewID(t, e.ok("open", "--no-browser", "--base", "main"))
	// wt-b's branch moves on, and reading its review records v2
	r.Git("-C", wtB, "commit", "-q", "--allow-empty", "-m", "b moves on")
	e.ok("comments")

	e.dir = wtA
	e.ok("open", "--no-browser", "--base", "main")
	if out := e.ok("comments"); !strings.HasPrefix(out, header(a, "a")) {
		t.Errorf("comments in wt-a after opening its review again:\n%s", out)
	}
	// a second review in wt-a, then the first opened again
	second := reviewID(t, e.ok("open", "--no-browser", "--base", "main", "part-2"))
	if out := e.ok("heads"); !strings.HasPrefix(out, header(second, "part-2")) {
		t.Errorf("heads in wt-a after opening part-2:\n%s", out)
	}
	e.ok("open", "--no-browser", "--base", "main")
	if out := e.ok("comments"); !strings.HasPrefix(out, header(a, "a")) {
		t.Errorf("comments in wt-a after opening a again:\n%s", out)
	}
	// a new thread is activity too
	e.call(http.MethodPost, "/api/assets/"+second+"/-/threads", map[string]any{"body": "why part-2?"}, nil)
	if out := e.ok("comments"); !strings.HasPrefix(out, header(second, "part-2")) {
		t.Errorf("comments in wt-a after a thread on part-2:\n%s", out)
	}
}

// A thread on an item the review does not have, as an import could leave
// one, is printed under a heading of its own, never left out.
func TestCommentsPrintAThreadOnNoItemOfTheReview(t *testing.T) {
	e := newEnv(t)
	r := stack(t)
	e.dir = r.Dir
	id := reviewID(t, e.ok("open", "--no-browser", "--base", "main", "part-1", "part-2"))
	var general api.Thread
	e.call(http.MethodPost, "/api/assets/"+id+"/-/threads", map[string]any{"anchor": map[string]any{"kind": "code", "item": 1}, "body": "Looks good"}, &general)

	// the API refuses such a thread, so it goes into the database directly
	st, err := store.Open(e.home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()
	a, err := st.AssetBySlug(ctx, "", id)
	if err != nil {
		t.Fatal(err)
	}
	v, err := st.VersionByNumber(ctx, a.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	var lost store.Thread
	err = st.Write(ctx, func(tx *store.Tx) error {
		lost, err = tx.NewThread(store.NewThread{AssetID: a.ID, VersionID: v.ID, AuthorID: store.OwnerID, Body: "Where is this?",
			Anchor: json.RawMessage(`{"kind":"code","item":5,"file":"x.txt","side":"new","line":3,"code":"x"}`)})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	want := fmt.Sprintf("# part-1 → part-2\n%s/a/%s\n\n## 2. part-2 (part-1...part-2 at %s)\n\n### general [%s]\n- You: Looks good\n\n"+
		"## Other threads (on no item of this review)\n\n### x.txt:3 (new line) [%s]\n```\nx\n```\n- You: Where is this?\n\n",
		e.in(), id, r.Git("rev-parse", "--short", "part-2"), general.ID[:8], lost.ID[:8])
	if out := e.ok("comments"); out != want {
		t.Errorf("comments:\n%s\nwant:\n%s", out, want)
	}
}

// linkOpener is a command of e's server, the one the app goes to, whose
// openLink runs in WSL against a fake System32: its reg.exe exits with regStatus, so 0 tells that the
// Spiffa app is installed, and reg.exe and rundll32.exe note their arguments
// in a file whose lines the second result reads. The browser is e's.
func linkOpener(t *testing.T, e *env, regStatus int) (*command, func() []string) {
	t.Helper()
	testenv.SkipOnWindows(t, "fakes reg.exe and rundll32.exe with POSIX shell scripts")
	system32 := t.TempDir()
	calls := filepath.Join(system32, "calls")
	for name, status := range map[string]int{"reg.exe": regStatus, "rundll32.exe": 0, "schtasks.exe": 0} {
		script := "#!/bin/sh\necho \"" + name + " $*\" >> " + calls + "\nexit " + strconv.Itoa(status) + "\n"
		if name == "schtasks.exe" { // the task that starts this WSL for the app
			script = "#!/bin/sh\necho '<Arguments>--headless wsl.exe -d Ubuntu --exec /bin/true</Arguments>'\n"
		}
		if err := os.WriteFile(filepath.Join(system32, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SPIFFA_TEST_OPENED", e.openedFile())
	// the session's service is e's, by its file: no manager is asked
	t.Setenv("PATH", system32)
	configs := t.TempDir()
	unit := filepath.Join(configs, "systemd", "user", "spiffa.service")
	text := "[Service]\nEnvironment=SPIFFA_HOME=" + e.home + "\nEnvironment=SPIFFA_PORT=" + strconv.Itoa(e.port) + "\n"
	if err := errors.Join(os.MkdirAll(filepath.Dir(unit), 0o755), os.WriteFile(unit, []byte(text), 0o644)); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Home: e.home, Host: "127.0.0.1", Port: e.port}
	c := &command{cfg: cfg, stdout: io.Discard, stderr: io.Discard, appEnv: func() (install.Env, error) {
		return install.Env{OS: "linux", System32: system32, Distro: "Ubuntu", ConfigHome: configs, Server: cfg}, nil
	}}
	return c, func() []string {
		data, _ := os.ReadFile(calls)
		var lines []string
		for line := range strings.Lines(string(data)) {
			lines = append(lines, strings.TrimSuffix(line, "\n"))
		}
		return lines
	}
}

// When nothing opens the page, the command goes on, and says which address
// to open.
func TestOpenLinkSaysTheURLWhenNothingOpens(t *testing.T) {
	e := newEnv(t)
	r := stack(t)
	e.dir = r.Dir
	out, errOut, code := e.with("SPIFFA_TEST_OPENED=").run("open", "--base", "main", "part-1")
	link, _, _ := strings.Cut(strings.TrimPrefix(out, "part-1\n"), "\n")
	if want := "open " + link + " in your browser (no browser in this test)\n"; code != 0 || !strings.HasPrefix(link, e.url()+"/") || errOut != want {
		t.Errorf("open with no browser: exit %d, %q, %q; want 0 and stderr %q", code, out, errOut, want)
	}
	if out, errOut, code := e.with("SPIFFA_TEST_OPENED=").run("open", "--no-browser", "--base", "main", "part-1"); code != 0 || errOut != "" {
		t.Errorf("open --no-browser: exit %d, %q, %q; want 0 and no word of a browser", code, out, errOut)
	}
}

func TestOpenInBrowserWithoutApp(t *testing.T) {
	e := newEnv(t)
	c, windowsCalls := linkOpener(t, e, 1)
	link := e.url() + "/a/char-06/v/3#t-1a2b3c4d"
	c.openLink(t.Context(), link)
	if got := e.opened(); len(got) != 1 || got[0] != link {
		t.Errorf("the browser opened %v, want %s", got, link)
	}
	if got := windowsCalls(); len(got) != 1 || got[0] != `reg.exe query HKCU\Software\Classes\spiffa` {
		t.Errorf("Windows ran %q, want only reg.exe's query", got)
	}
}

func TestOpenLinkHandsAssetLinksToTheApp(t *testing.T) {
	e := newEnv(t)
	c, windowsCalls := linkOpener(t, e, 0)
	c.openLink(t.Context(), e.url()+"/a/char-06/v/3#t-1a2b3c4d")
	if got := windowsCalls(); len(got) != 2 || got[1] != "rundll32.exe url.dll,FileProtocolHandler spiffa://a/char-06/v/3#t-1a2b3c4d" {
		t.Errorf("Windows ran %q, want rundll32.exe opening the spiffa:// link", got)
	}
	if got := e.opened(); len(got) != 0 {
		t.Errorf("the browser opened %v as well", got)
	}
}

// spiffa open and the thread links print the /p/<handle>/a/<slug> address
// the server gives an asset's page; the app opens it too.
func TestOpenLinkHandsProjectAssetLinksToTheApp(t *testing.T) {
	e := newEnv(t)
	c, windowsCalls := linkOpener(t, e, 0)
	c.openLink(t.Context(), e.url()+"/p/repo/a/repo/part-1/v/2#t-1a2b3c4d")
	if got := windowsCalls(); len(got) != 2 || got[1] != "rundll32.exe url.dll,FileProtocolHandler spiffa://p/repo/a/repo/part-1/v/2#t-1a2b3c4d" {
		t.Errorf("Windows ran %q, want rundll32.exe opening the spiffa://p/ link", got)
	}
	if got := e.opened(); len(got) != 0 {
		t.Errorf("the browser opened %v as well", got)
	}
}

func TestOpenLinkSendsCompareToBrowser(t *testing.T) {
	e := newEnv(t)
	c, windowsCalls := linkOpener(t, e, 0)
	link := e.url() + "/a/repo/part-1/v/1?from=0123456789abcdef0123456789abcdef01234567#1"
	c.openLink(t.Context(), link)
	if got := e.opened(); len(got) != 1 || got[0] != link {
		t.Errorf("the browser opened %v, want %s", got, link)
	}
	if got := windowsCalls(); len(got) != 0 {
		t.Errorf("Windows ran %q for a compare link, want nothing", got)
	}
}

// <handle>:<slug> names another project's asset: the threads, versions and
// heads read after it are that asset's, never the checkout's own asset of
// the slug.
func TestAQualifiedNameReadsThatProjectsAsset(t *testing.T) {
	e := newEnv(t)
	here, there := stack(t), stack(t) // two projects, each with a review repo/part-1
	e.dir = here.Dir
	slug := reviewID(t, e.ok("open", "--no-browser", "--base", "main", "part-1"))
	e.call(http.MethodPost, "/api/assets/"+slug+"/-/threads?project="+url.QueryEscape(here.Dir), map[string]any{"body": "IN-HERE"}, nil)
	e.dir = there.Dir
	if got := reviewID(t, e.ok("open", "--no-browser", "--base", "main", "part-1")); got != slug {
		t.Fatalf("the second review is %s, want %s", got, slug)
	}
	there.Git("checkout", "-q", "part-1")
	there.Commit("c.txt", "c\n", "there moves on")
	e.ok("comments") // reading it records v2
	e.call(http.MethodPost, "/api/assets/"+slug+"/-/threads?project="+url.QueryEscape(there.Dir), map[string]any{"body": "IN-OTHER"}, nil)
	var asset api.AssetDetail
	e.call(http.MethodGet, "/api/assets/"+slug+"?project="+url.QueryEscape(there.Dir), nil, &asset)
	if asset.Handle == "" || asset.Handle == "repo" {
		t.Fatalf("the second project's handle is %q", asset.Handle)
	}
	qualified := asset.Handle + ":" + slug

	e.dir = here.Dir
	if out := e.ok("comments", qualified, "--all"); !strings.Contains(out, "IN-OTHER") || strings.Contains(out, "IN-HERE") {
		t.Errorf("comments %s from the other checkout:\n%s", qualified, out)
	}
	if out := e.ok("comments", "--review", qualified); !strings.Contains(out, "IN-OTHER") || strings.Contains(out, "IN-HERE") {
		t.Errorf("comments --review %s from the other checkout:\n%s", qualified, out)
	}
	if out := e.ok("heads", qualified); !strings.Contains(out, there.Git("rev-parse", "--short", "part-1")) {
		t.Errorf("heads %s from the other checkout:\n%s", qualified, out)
	}
}

// --repo names the checkout, and so the project, of every request: open
// and publish run in another checkout work in its project.
func TestRepoNamesTheProjectOfTheRequests(t *testing.T) {
	e := newEnv(t)
	here, there := stack(t), stack(t)
	e.dir = here.Dir
	reviewID(t, e.ok("open", "--no-browser", "--base", "main", "part-1")) // here is the project "repo"
	out, errOut, code := e.run("open", "--no-browser", "--base", "main", "part-1", "--repo", there.Dir)
	if code != 0 || errOut != "" || !strings.Contains(out, e.url()+"/p/repo-2/a/repo/part-1\n") {
		t.Errorf("open --repo of another checkout: exit %d\n%s%s", code, out, errOut)
	}
	writeTo(t, filepath.Join(there.Dir, "notes.md"), "# notes\n")
	out, errOut, code = e.with("CLAUDECODE=1").run("publish", "notes", "--kind", "text", "--file", "text="+filepath.Join(there.Dir, "notes.md"), "--repo", there.Dir)
	if code != 0 || errOut != "" || !strings.Contains(out, e.url()+"/p/repo-2/a/notes/v/1") {
		t.Errorf("publish --repo of another checkout: exit %d\n%s%s", code, out, errOut)
	}
}
