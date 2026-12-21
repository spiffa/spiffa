package service_test

import (
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// registerText registers the file at path, in a checkout, as the git text
// slug, on branch ("" for the checkout's own).
func registerText(t *testing.T, svc *service.Service, slug, path, branch string) api.VersionDetail {
	t.Helper()
	return publish(t, svc, agent, slug, service.PublishInput{Git: &service.GitTextInput{Path: path, Branch: branch}})
}

// planRepo is a repository whose main branch has docs/plan.md, written
// twice, and a commit after that leaves it alone.
func planRepo(t *testing.T) (r *gittest.Repo, plan string, second string) {
	t.Helper()
	r = gittest.New(t)
	r.Commit("docs/plan.md", "# Plan\n\none\n", "plan one")
	r.Commit("b.txt", "b\n", "not the plan")
	second = r.Commit("docs/plan.md", "# Plan\n\ntwo\n", "plan two")
	r.Commit("c.txt", "c\n", "not the plan either")
	return r, filepath.Join(r.Dir, "docs", "plan.md"), second
}

// gitTextMeta is a git text asset's meta as the store keeps it.
type gitTextMeta struct {
	Git struct {
		Repo   string `json:"repo"`
		Branch string `json:"branch"`
		Path   string `json:"path"`
	} `json:"git"`
	GitGone string `json:"gitGone"`
}

func metaOf(t *testing.T, raw json.RawMessage) gitTextMeta {
	t.Helper()
	var m gitTextMeta
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// textOf is version n's text file plan.md as Spiffa reads it.
func textOf(t *testing.T, svc *service.Service, slug string, n int) string {
	t.Helper()
	f, err := svc.Text(t.Context(), "", slug, n, service.TextSel{Name: "plan.md"})
	if err != nil {
		t.Fatalf("reading %s v%d: %v", slug, n, err)
	}
	return f.Source
}

// versionsOf are an asset's versions, oldest first, as "v<n> <note>".
func versionsOf(t *testing.T, svc *service.Service, slug string) []string {
	t.Helper()
	d, err := svc.GetAsset(t.Context(), "", slug)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, v := range slices.Backward(d.Versions) {
		out = append(out, "v"+strconv.Itoa(v.Number)+" "+v.Note)
	}
	return out
}

// A text in git is registered from a file of a checkout: v1 is the newest
// commit of the branch that changed the file, read from git. Registering it
// again answers the same asset; another branch is another asset.
func TestRegisterGitText(t *testing.T) {
	svc, st := newService(t)
	ctx := t.Context()
	r, plan, second := planRepo(t)

	v := registerText(t, svc, "plan", plan, "")
	commitTime, err := time.Parse(time.RFC3339, r.Git("log", "-1", "--format=%cI", second))
	if err != nil {
		t.Fatal(err)
	}
	blob := r.Git("rev-parse", second+":docs/plan.md")
	if v.Number != 1 || v.Note != "plan two" || v.Author != "" || v.Notice != "" || v.Created != commitTime.UTC().Format("2006-01-02T15:04:05.000Z") ||
		!jsonSameAs(t, v.Source, `{"branch": "main", "commit": "`+second+`"}`) {
		t.Errorf("register = v%d %q by %q, notice %q, created %s, source %s", v.Number, v.Note, v.Author, v.Notice, v.Created, v.Source)
	}
	if len(v.Files) != 1 || v.Files[0].Role != "text" || v.Files[0].Name != "plan.md" || v.Files[0].Hash != "" || v.Files[0].MIME != "text/markdown" ||
		!jsonSameAs(t, v.Files[0].Meta, `{"path": "docs/plan.md", "blob": "`+blob+`"}`) {
		t.Errorf("v1's files = %+v", v.Files)
	}
	a := assetOf(t, st, "plan")
	m := metaOf(t, a.Meta)
	if a.Kind != "text" || a.Project != filepath.Join(r.Dir, ".git") || m.Git.Repo != filepath.Join(r.Dir, ".git") || m.Git.Branch != "main" ||
		m.Git.Path != "docs/plan.md" {
		t.Errorf("the asset is a %s in %s with meta %s", a.Kind, a.Project, a.Meta)
	}
	if got := textOf(t, svc, "plan", 1); got != "# Plan\n\ntwo\n" {
		t.Errorf("v1 reads %q", got)
	}

	again := registerText(t, svc, "plan", plan, "")
	if again.Number != 1 || assetOf(t, st, "plan").ID != a.ID {
		t.Errorf("registering again = v%d", again.Number)
	}
	if _, err := svc.Publish(ctx, agent, "", "plan-copy", service.PublishInput{Git: &service.GitTextInput{Path: plan}}); !errors.Is(err, store.ErrConflict) ||
		!strings.Contains(err.Error(), "plan") {
		t.Errorf("registering it as another slug: %v, want a conflict naming plan", err)
	}

	r.Git("branch", "other")
	other := registerText(t, svc, "plan-other", plan, "other")
	if o := assetOf(t, st, "plan-other"); o.ID == a.ID || other.Number != 1 || metaOf(t, o.Meta).Git.Branch != "other" {
		t.Errorf("another branch's text = %s, v%d", o.Meta, other.Number)
	}
	if _, err := svc.Publish(ctx, agent, "", "plan", service.PublishInput{Git: &service.GitTextInput{Path: plan, Branch: "nope"}}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("a branch that is not there: %v, want invalid", err)
	}

	writeFile(t, filepath.Dir(plan), "plan.md", "# Plan\n\nnot committed\n")
	if dirty := registerText(t, svc, "plan", plan, ""); dirty.Notice != "Uncommitted changes are not in Spiffa until committed" || dirty.Number != 1 {
		t.Errorf("a changed file: v%d, notice %q", dirty.Number, dirty.Notice)
	}
	if notice := registerText(t, svc, "plan-other", plan, "other").Notice; notice != "" {
		t.Errorf("the text of a branch not checked out says %q", notice)
	}

	for name, in := range map[string]service.PublishInput{
		"with files":   {Git: &service.GitTextInput{Path: plan}, Files: []service.FileInput{{Path: plan, Role: "text"}}},
		"a draft":      {Git: &service.GitTextInput{Path: plan}, Draft: true},
		"another kind": {Git: &service.GitTextInput{Path: plan}, Kind: "image"},
		"not a file":   {Git: &service.GitTextInput{Path: filepath.Join(r.Dir, "docs")}},
		"a relative":   {Git: &service.GitTextInput{Path: "docs/plan.md"}},
		"uncommitted":  {Git: &service.GitTextInput{Path: writeFile(t, r.Dir, "new.md", "new\n")}},
	} {
		if _, err := svc.Publish(ctx, agent, "", "plan-x", in); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("registering %s: %v, want invalid", name, err)
		}
	}
	if _, err := svc.Publish(ctx, agent, "", "plan", service.PublishInput{Files: []service.FileInput{{Path: plan, Role: "text"}}}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("publishing files on a text in git: %v, want invalid", err)
	}

	outside := folderOutsideRoots(t)
	if out, err := exec.Command("git", "-C", outside, "init", "-q", "-b", "main").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	far := writeFile(t, outside, "far.md", "far\n")
	for _, args := range [][]string{{"add", "far.md"}, {"commit", "-q", "-m", "far"}} {
		if out, err := exec.Command("git", append([]string{"-C", outside}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	if _, err := svc.Publish(ctx, agent, "", "far", service.PublishInput{Git: &service.GitTextInput{Path: far}}); !errors.Is(err, service.ErrForbidden) {
		t.Errorf("a file outside the allowed folders: %v, want forbidden", err)
	}
	if _, err := svc.Publish(ctx, service.Who{Principal: agent.Principal}, "", "plan", service.PublishInput{Git: &service.GitTextInput{Path: plan}}); !errors.Is(err, service.ErrForbidden) {
		t.Errorf("registering from a paired device: %v, want forbidden", err)
	}
}

// Each later commit of the branch that changes the file is the next
// version, made on a read; Spiffa writes only refs/spiffa, which the archive
// deletes and registering again writes back. The common git directory
// keeps the text going once the worktree it was registered from is gone.
func TestTextVersionsFromCommits(t *testing.T) {
	svc, st := newService(t)
	ctx := t.Context()
	r, plan, second := planRepo(t)
	registerText(t, svc, "plan", plan, "")
	id := assetOf(t, st, "plan").ID

	r.Commit("d.txt", "d\n", "not the plan")
	third := r.Commit("docs/plan.md", "# Plan\n\nthree\n", "plan three")
	status, heads := r.Git("status", "--porcelain"), r.Git("for-each-ref", "refs/heads")
	if got := versionsOf(t, svc, "plan"); !slices.Equal(got, []string{"v1 plan two", "v2 plan three"}) {
		t.Errorf("versions after a read = %q", got)
	}
	if got := r.Git("for-each-ref", "--format=%(refname) %(objectname)", "refs/spiffa/"+id+"/"); got != "refs/spiffa/"+id+"/v1 "+second+"\nrefs/spiffa/"+id+"/v2 "+third {
		t.Errorf("refs = %q", got)
	}
	if s, h := r.Git("status", "--porcelain"), r.Git("for-each-ref", "refs/heads"); s != status || h != heads {
		t.Errorf("git status %q and branches %q changed to %q and %q", status, heads, s, h)
	}
	if got := versionsOf(t, svc, "plan"); len(got) != 2 {
		t.Errorf("a second read with the head unchanged made %q", got)
	}
	if got := textOf(t, svc, "plan", 2); got != "# Plan\n\nthree\n" {
		t.Errorf("v2 reads %q", got)
	}

	if _, err := svc.Archive(ctx, owner, "", "plan", service.ArchiveInput{}); err != nil {
		t.Fatal(err)
	}
	if got := r.Git("for-each-ref", "refs/spiffa/"+id+"/"); got != "" {
		t.Errorf("refs after the archive: %q", got)
	}
	registerText(t, svc, "plan", plan, "")
	listed, err := svc.ListAssets(ctx, service.AssetQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(listed, func(a api.AssetSummary) bool { return a.Slug == "plan" }) {
		t.Errorf("registering again leaves plan archived: %+v", listed)
	}
	if got := r.Git("for-each-ref", "--format=%(refname) %(objectname)", "refs/spiffa/"+id+"/"); got != "refs/spiffa/"+id+"/v1 "+second+"\nrefs/spiffa/"+id+"/v2 "+third {
		t.Errorf("refs after registering again = %q", got)
	}

	// a text registered in a worktree that is then removed
	wt := filepath.Join(resolvedTempDir(t), "wt")
	r.Git("worktree", "add", "-q", "-b", "feat", wt)
	registerText(t, svc, "plan-feat", filepath.Join(wt, "docs", "plan.md"), "")
	featID := assetOf(t, st, "plan-feat").ID
	r.Git("worktree", "remove", wt)
	r.Git("checkout", "-q", "feat")
	four := r.Commit("docs/plan.md", "# Plan\n\nfour\n", "plan four")
	if got := versionsOf(t, svc, "plan-feat"); !slices.Equal(got, []string{"v1 plan three", "v2 plan four"}) {
		t.Errorf("versions once the worktree is gone = %q", got)
	}
	if got := textOf(t, svc, "plan-feat", 2); got != "# Plan\n\nfour\n" {
		t.Errorf("v2 reads %q", got)
	}
	if got := r.Git("for-each-ref", "--format=%(objectname)", "refs/spiffa/"+featID+"/v2"); got != four {
		t.Errorf("refs/spiffa/<id>/v2 = %q, want %s", got, four)
	}
}

// A rewritten branch keeps its old versions through refs/spiffa; the next
// read makes the next version from the new head.
func TestGitTextSurvivesRebase(t *testing.T) {
	svc, _ := newService(t)
	r, plan, _ := planRepo(t)
	registerText(t, svc, "plan", plan, "")
	r.Commit("docs/plan.md", "# Plan\n\nthree\n", "plan three")
	versionsOf(t, svc, "plan")

	r.Git("reset", "-q", "--hard", "HEAD~3")
	rewritten := r.Commit("docs/plan.md", "# Plan\n\nrewritten\n", "plan rewritten")
	r.Git("reflog", "expire", "--expire=now", "--all")
	r.Git("gc", "-q", "--prune=now")
	if got := versionsOf(t, svc, "plan"); !slices.Equal(got, []string{"v1 plan two", "v2 plan three", "v3 plan rewritten"}) {
		t.Errorf("versions after the rewrite = %q", got)
	}
	for n, want := range []string{"# Plan\n\ntwo\n", "# Plan\n\nthree\n", "# Plan\n\nrewritten\n"} {
		if got := textOf(t, svc, "plan", n+1); got != want {
			t.Errorf("v%d reads %q, want %q", n+1, got, want)
		}
	}
	d, err := svc.GetVersion(t.Context(), "", "plan", 3)
	if err != nil || !jsonSameAs(t, d.Source, `{"branch": "main", "commit": "`+rewritten+`"}`) {
		t.Errorf("v3's source = %s, %v", d.Source, err)
	}
}

// A commit that deletes or renames the file makes no version and marks
// the asset gone at that head; the file back at its path clears the mark
// and makes the next version.
func TestGitTextGone(t *testing.T) {
	for name, remove := range map[string][]string{
		"deleted": {"rm", "-q", "docs/plan.md"},
		"renamed": {"mv", "docs/plan.md", "docs/old-plan.md"},
	} {
		t.Run(name, func(t *testing.T) {
			svc, _ := newService(t)
			r, plan, _ := planRepo(t)
			registerText(t, svc, "plan", plan, "")
			r.Commit("docs/plan.md", "# Plan\n\nthree\n", "plan three")
			versionsOf(t, svc, "plan")

			r.Git(remove...)
			r.Git("commit", "-q", "-m", "plan "+name)
			head := r.Git("rev-parse", "HEAD")
			d, err := svc.GetAsset(t.Context(), "", "plan")
			if err != nil {
				t.Fatal(err)
			}
			if len(d.Versions) != 2 || metaOf(t, d.Meta).GitGone != head {
				t.Errorf("%s: %d versions, meta %s; want 2 and gitGone %s", name, len(d.Versions), d.Meta, head)
			}
			for n, want := range []string{"# Plan\n\ntwo\n", "# Plan\n\nthree\n"} {
				if got := textOf(t, svc, "plan", n+1); got != want {
					t.Errorf("v%d reads %q, want %q", n+1, got, want)
				}
			}

			r.Commit("docs/plan.md", "# Plan\n\nback\n", "plan back")
			d, err = svc.GetAsset(t.Context(), "", "plan")
			if err != nil {
				t.Fatal(err)
			}
			if len(d.Versions) != 3 || d.Versions[0].Note != "plan back" || metaOf(t, d.Meta).GitGone != "" {
				t.Errorf("back: %d versions, newest %q, meta %s", len(d.Versions), d.Versions[0].Note, d.Meta)
			}
		})
	}
}

// A version made on a read, and meta.gitGone set or cleared, leave the
// meta's other keys alone: the look and the saved views the owner chose.
func TestGitTextKeepsOtherMeta(t *testing.T) {
	svc, st := newService(t)
	r, plan, _ := planRepo(t)
	registerText(t, svc, "plan", plan, "")
	id := assetOf(t, st, "plan").ID
	look := "paper"
	if err := st.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SetAssetProfile(id, &look); err != nil {
			return err
		}
		return tx.SetAssetView(id, "a", json.RawMessage(`{"zoom": 2}`))
	}); err != nil {
		t.Fatal(err)
	}
	kept := func(step string, versions int) {
		t.Helper()
		d, err := svc.GetAsset(t.Context(), "", "plan")
		if err != nil {
			t.Fatal(err)
		}
		var m struct {
			Profile string                     `json:"profile"`
			Views   map[string]json.RawMessage `json:"views"`
		}
		if err := json.Unmarshal(d.Meta, &m); err != nil {
			t.Fatal(err)
		}
		if len(d.Versions) != versions || m.Profile != look || !jsonSameAs(t, m.Views["a"], `{"zoom": 2}`) || metaOf(t, d.Meta).Git.Path != "docs/plan.md" {
			t.Errorf("%s: %d versions, meta %s", step, len(d.Versions), d.Meta)
		}
	}
	r.Commit("docs/plan.md", "# Plan\n\nthree\n", "plan three")
	kept("after a commit", 2)
	r.Git("rm", "-q", "docs/plan.md")
	r.Git("commit", "-q", "-m", "plan deleted")
	kept("once the file is gone", 2)
	r.Commit("docs/plan.md", "# Plan\n\nback\n", "plan back")
	kept("once the file is back", 3)
}

// A text in git gets no assets.json entry: its record is its history.
func TestNeverWritesGitText(t *testing.T) {
	svc, _ := newService(t)
	r, project := committedAssets(t, svc)
	r.Commit("docs/plan.md", "# Plan\n", "plan")
	registerText(t, svc, "plan", filepath.Join(r.Dir, "docs", "plan.md"), "")
	syncProject(t, svc, project)
	before := readFile(t, filepath.Join(r.Dir, "assets.json"))
	if v := approve(t, svc, "plan", 1); v.AssetsFile != nil {
		t.Errorf("approving the text wrote %+v", v.AssetsFile)
	}
	if got := readFile(t, filepath.Join(r.Dir, "assets.json")); got != before {
		t.Errorf("the file changed:\n%s", got)
	}
	d, err := svc.GetAsset(t.Context(), "", "plan")
	if err != nil || d.NotInFile {
		t.Errorf("the text is said to be missing from assets.json: %+v, %v", d.AssetSummary, err)
	}
}

// A version of a text in git that a later commit makes opens by its number
// before the asset is read: GetVersion records the new commits when the
// number is not there yet, as the page links to it. A number past them is
// still not found, and a recorded version is read as it is.
func TestGitTextVersionOpensBeforeTheAssetIsRead(t *testing.T) {
	svc, _ := newService(t)
	r, plan, _ := planRepo(t)
	registerText(t, svc, "plan", plan, "")
	r.Commit("docs/plan.md", "# Plan\n\nthree\n", "plan three")

	v, err := svc.GetVersion(t.Context(), "", "plan", 2)
	if err != nil || v.Number != 2 || v.Note != "plan three" {
		t.Fatalf("v2 before the asset is read = v%d %q, %v", v.Number, v.Note, err)
	}
	if got := textOf(t, svc, "plan", 2); got != "# Plan\n\nthree\n" {
		t.Errorf("v2 reads %q", got)
	}
	if _, err := svc.GetVersion(t.Context(), "", "plan", 3); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("v3, which no commit made: %v, want not found", err)
	}
}
