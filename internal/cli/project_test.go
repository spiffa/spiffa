package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/testenv"
)

// publish run in a subfolder of a checkout sends the checkout's root,
// which the version records with its branch.
func TestPublishSendsTheCheckoutFolder(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := gittest.New(t)
	r.Git("checkout", "-q", "-b", "feat/x")
	e.dir = filepath.Join(r.Dir, "sub")
	if err := os.Mkdir(e.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := e.writeFiles("front.png")
	e.with("CLAUDECODE=1").ok("publish", "char-06", "--kind", "image", "--file", "image="+filepath.Join(files, "front.png"))

	st := e.homeStore()
	a, err := st.AssetBySlug(t.Context(), "", "char-06")
	if err != nil {
		t.Fatal(err)
	}
	v, err := st.VersionByNumber(t.Context(), a.ID, 1)
	if err != nil || v.Folder != r.Dir || v.Branch != "feat/x" {
		t.Errorf("v1 came from %q on %q, %v; want %q on feat/x", v.Folder, v.Branch, err, r.Dir)
	}
}

// project add makes a folder's project known, and project shows it with
// its checkouts.
func TestProjectAddAndShow(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := gittest.New(t)
	wt := filepath.Join(filepath.Dir(r.Dir), "wt")
	r.Git("worktree", "add", "-q", "-b", "feat/x", wt)
	claude := e.with("CLAUDECODE=1")

	shown := "Project " + filepath.Join(r.Dir, ".git") + "\n" +
		"  main folder: " + r.Dir + "\n" +
		"  assets.json: assets.json\n" +
		"  use: game\n" +
		"  checkouts:\n" +
		"    " + r.Dir + " (main)\n" +
		"    " + wt + " (feat/x)\n"
	if out := claude.ok("project", "add", wt); out != shown {
		t.Errorf("project add:\n%s\nwant:\n%s", out, shown)
	}
	e.dir = wt
	if out := e.ok("project"); out != shown {
		t.Errorf("project:\n%s\nwant:\n%s", out, shown)
	}
	if got := e.fails("project", "set", "--assets-path", "data/assets.json"); !strings.Contains(got, "usage: spiffa project | spiffa project add FOLDER | spiffa project check [FOLDER]") {
		t.Errorf("project set: %q", got)
	}
	e.dir = t.TempDir()
	if got := e.fails("project"); !strings.Contains(got, "Spiffa knows no project of ") {
		t.Errorf("project in an unknown folder: %q", got)
	}
}

// project check sends the folder, the working directory's checkout when
// none is given, and prints whether the settings are as allowed, wait for
// the owner, or cannot be read; a refused folder fails.
func TestProjectCheckPrints(t *testing.T) {
	e := newEnv(t)
	var mu sync.Mutex
	var sent []string
	answers := map[string]string{
		testenv.Abs("/w/allowed"): `{"handle":"demo"}`,
		testenv.Abs("/w/waits"):   `{"handle":"demo","settingsRequest":"0123456789abcdef"}`,
		testenv.Abs("/w/broken"):  `{"handle":"demo","settingsError":"spiffa.json: invalid character '}'","settingsRequest":"0123456789abcdef"}`,
		testenv.Abs("/w/missing"): `{"handle":"demo","settingsError":"guide G.md: not committed at HEAD of /w/missing"}`,
	}
	ln := e.listen()
	fake := &httptest.Server{Listener: ln, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/health" {
			_, _ = w.Write([]byte(`{"ok":true,"version":"1.0.0","pid":4242,"home":` + strconv.Quote(e.home) + `}`))
			return
		}
		var in struct{ Folder string }
		if r.Method != http.MethodPost || r.URL.Path != "/api/projects/check" || json.NewDecoder(r.Body).Decode(&in) != nil {
			http.Error(w, `{"error":"unexpected"}`, http.StatusTeapot)
			return
		}
		mu.Lock()
		sent = append(sent, in.Folder)
		mu.Unlock()
		answer, ok := answers[in.Folder]
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(api.Error{Error: in.Folder + " is no checkout of a project: give your working directory"})
			return
		}
		_, _ = w.Write([]byte(answer))
	})}}
	fake.Start()
	defer fake.Close()

	for folder, want := range map[string]string{
		testenv.Abs("/w/allowed"): "demo: settings as allowed\n",
		testenv.Abs("/w/waits"):   "demo: settings changed: request 01234567 waits for the owner\n",
		testenv.Abs("/w/broken"):  "demo: spiffa.json: invalid character '}'\n",
		testenv.Abs("/w/missing"): "demo: spiffa.json: guide G.md: not committed at HEAD of /w/missing\n",
	} {
		if out := e.ok("project", "check", folder); out != want {
			t.Errorf("project check %s: %q, want %q", folder, out, want)
		}
	}
	if got := e.fails("project", "check", testenv.Abs("/w/elsewhere")); !strings.Contains(got, testenv.Abs("/w/elsewhere")+" is no checkout of a project") {
		t.Errorf("project check of a refused folder: %q", got)
	}
	r := gittest.New(t)
	e.dir = r.Dir
	e.fails("project", "check")
	mu.Lock()
	defer mu.Unlock()
	if last := sent[len(sent)-1]; last != r.Dir {
		t.Errorf("project check with no folder sent %q, want the checkout %s", last, r.Dir)
	}
}

// publish --git registers a text file of the checkout as a text in git,
// whose v1 is the newest commit that changed it, and says when the file
// has changes not committed.
func TestCLIPublishGit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := gittest.New(t)
	r.Commit("docs/plan.md", "# Plan\n", "plan one")
	e.dir = r.Dir
	e.publishFrom(r.Dir)
	claude := e.with("CLAUDECODE=1")
	if out := claude.ok("publish", "plan", "--git", "docs/plan.md"); out != "Published plan v1: "+e.in()+"/a/plan/v/1\n" {
		t.Errorf("publish --git: %q", out)
	}
	writeTo(t, filepath.Join(r.Dir, "docs", "plan.md"), "# Plan\n\nmore\n")
	if out := claude.ok("publish", "plan", "--git", "docs/plan.md", "--branch", "main"); out !=
		"Published plan v1: "+e.in()+"/a/plan/v/1\nUncommitted changes are not in Spiffa until committed\n" {
		t.Errorf("publish --git of a changed file: %q", out)
	}
	if got := claude.fails("publish", "plan", "--git", "docs/plan.md", "--file", "text=docs/plan.md"); !strings.Contains(got, "usage: spiffa publish") {
		t.Errorf("publish --git with --file: %q", got)
	}
	// the flags a text in git takes from its commits are refused, never dropped
	for _, extra := range [][]string{{"--draft"}, {"--note", "test only"}, {"--label", "x"}, {"--answers", "abcd1234"}, {"--link", "uses=plan"},
		{"--source-json", "{}"}, {"--profile", "p"}, {"--file-meta", "plan.md={}"}} {
		args := append([]string{"publish", "plan", "--git", "docs/plan.md"}, extra...)
		if got := claude.fails(args...); !strings.Contains(got, "--git takes no "+extra[0]+": usage: spiffa publish") {
			t.Errorf("publish --git %v: %q", extra, got)
		}
	}
	st := e.homeStore()
	a, err := st.AssetBySlug(t.Context(), "", "plan")
	if err != nil || a.Kind != "text" || a.Project != filepath.Join(r.Dir, ".git") {
		t.Errorf("plan is %+v, %v", a, err)
	}
}

func writeTo(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A name with a . or .. segment, or a '?' or '#', never reaches another
// asset: the server's router would clean the path and redirect the write
// to the asset it then names.
func TestADotSegmentNeverWritesAnotherAsset(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := gittest.New(t)
	e.dir = r.Dir
	claude := e.with("CLAUDECODE=1")
	writeTo(t, filepath.Join(r.Dir, "u.md"), "# u\n")
	for _, slug := range []string{"a", "b", "m2"} {
		claude.ok("publish", slug, "--kind", "text", "--file", "text=u.md")
	}
	for _, args := range [][]string{
		{"publish", "a/../b", "--kind", "text", "--file", "text=u.md"},
		{"publish", "./b", "--kind", "text", "--file", "text=u.md"},
		{"publish", "b?x=1", "--kind", "text", "--file", "text=u.md"},
		{"archive", "zz/../m2"},
		{"archive", "m2#x"},
	} {
		if _, errOut, code := claude.run(args...); code == 0 {
			t.Errorf("spiffa %s succeeded: %s", strings.Join(args, " "), errOut)
		}
	}
	st := e.homeStore()
	for _, slug := range []string{"b", "m2"} {
		a, err := st.AssetBySlug(t.Context(), "", slug)
		if err != nil {
			t.Fatal(err)
		}
		if a.Archived != "" {
			t.Errorf("%s was archived", slug)
		}
		if _, err := st.VersionByNumber(t.Context(), a.ID, 2); err == nil {
			t.Errorf("%s got a v2", slug)
		}
	}
}
