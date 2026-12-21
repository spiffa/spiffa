package service_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/logtest"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

func TestMain(m *testing.M) {
	gittest.Isolate()
	os.Exit(derivetest.Run(m))
}

var (
	owner = service.Who{Principal: store.Principal{ID: "owner", Kind: "owner", Name: "You"}, Local: true}
	agent = service.Who{Principal: store.Principal{ID: "claude-code", Kind: "agent", Name: "Claude Code"}, Local: true}
)

var testConfig = config.Config{Version: "1.2.3", Host: "127.0.0.1", Port: 7720}

// newService is a service on a store and a file store in a new home. Agents
// may publish files from the test's temporary folders.
func newService(t *testing.T) (*service.Service, *store.Store) {
	t.Helper()
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	fs, err := files.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig
	cfg.Home = home
	cfg.Roots = []string{filepath.Dir(home)}
	return service.New(cfg, st, fs), st
}

// featRepo is a repository with branch feat one commit ahead of main.
func featRepo(t *testing.T) *gittest.Repo {
	r := gittest.New(t)
	r.Git("checkout", "-q", "-b", "feat")
	r.Commit("a.txt", "one\ntwo\n", "two")
	return r
}

func item(base, head string) store.CodeItem {
	return store.CodeItem{Base: base, Head: head}
}

func openCode(t *testing.T, svc *service.Service, repo string, items ...store.CodeItem) api.AssetSummary {
	t.Helper()
	sum, err := svc.OpenCode(t.Context(), agent, service.OpenCodeInput{Repo: repo, Items: items})
	if err != nil {
		t.Fatal(err)
	}
	return sum
}

func assetOf(t *testing.T, st *store.Store, slug string) store.Asset {
	t.Helper()
	a, err := st.AssetBySlug(t.Context(), "", slug)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func noteHeads(t *testing.T, svc *service.Service, st *store.Store, slug string) *store.Version {
	t.Helper()
	v, err := svc.NoteHeads(t.Context(), assetOf(t, st, slug))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func versionCommits(t *testing.T, st *store.Store, assetID string, n int) []store.VersionCommit {
	t.Helper()
	v, err := st.VersionByNumber(t.Context(), assetID, n)
	if err != nil {
		t.Fatal(err)
	}
	commits, err := st.VersionCommits(t.Context(), v.ID)
	if err != nil {
		t.Fatal(err)
	}
	return commits
}

// spiffaRefs are the repository's refs under refs/spiffa/, one per line.
func spiffaRefs(r *gittest.Repo) string {
	return r.Git("for-each-ref", "--format=%(refname)", "refs/spiffa/")
}

func TestOpenCodeSameKeySameAsset(t *testing.T) {
	svc, st := newService(t)
	r := featRepo(t)
	ctx := t.Context()
	sum := openCode(t, svc, r.Dir, item("main", "feat"))
	if sum.Slug != "repo/feat" || sum.Kind != "code" || sum.Name != "feat" || sum.Project != filepath.Join(r.Dir, ".git") ||
		sum.Latest == nil || sum.Latest.Number != 1 || sum.Status != "in_review" || sum.Handle != "repo" || sum.URL != "http://127.0.0.1:7720/p/repo/a/repo/feat" {
		t.Fatalf("OpenCode = %+v (latest %+v)", sum, sum.Latest)
	}
	a := assetOf(t, st, sum.Slug)
	key := sha256.Sum256([]byte(r.Dir + "\x00main\x00feat"))
	if a.CodeKey != hex.EncodeToString(key[:]) {
		t.Errorf("code_key = %s, want sha256 of the repo, bases and heads", a.CodeKey)
	}
	var meta store.CodeMeta
	if err := json.Unmarshal(a.Meta, &meta); err != nil {
		t.Fatal(err)
	}
	if meta.Repo != r.Dir || meta.GitDir != filepath.Join(r.Dir, ".git") || !slices.Equal(meta.Items, []store.CodeItem{{Name: "feat", Base: "main", Head: "feat"}}) {
		t.Errorf("meta = %+v", meta)
	}

	// the same branches from a folder inside the checkout, and with another
	// title: the same asset, renamed by whoever opened it, and no new version
	sub := filepath.Join(r.Dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	again, err := svc.OpenCode(ctx, owner, service.OpenCodeInput{Repo: sub, Items: []store.CodeItem{{Name: "other", Base: "main", Head: "feat"}}, Title: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	if again.Slug != sum.Slug || again.Name != "Other" || again.Latest == nil || again.Latest.Number != 1 {
		t.Errorf("reopening = %+v, want %s named Other at v1", again, sum.Slug)
	}
	renames := func() []string {
		t.Helper()
		events, err := st.EventsAfter(ctx, 0, store.Scope{AssetID: a.ID}, 0)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range events {
			if e.Type == "asset.renamed" {
				out = append(out, e.ActorID)
			}
		}
		return out
	}
	if got := renames(); !slices.Equal(got, []string{"owner"}) {
		t.Errorf("asset.renamed by %v, want by the owner once", got)
	}
	// without a title, or with the same one, the name stays
	for _, title := range []string{"", "Other"} {
		again, err = svc.OpenCode(ctx, agent, service.OpenCodeInput{Repo: r.Dir, Items: []store.CodeItem{item("main", "feat")}, Title: title})
		if err != nil || again.Name != "Other" {
			t.Errorf("reopening with title %q: %+v, %v; want the name Other", title, again, err)
		}
	}
	if got := renames(); len(got) != 1 {
		t.Errorf("asset.renamed by %v, want one rename", got)
	}

	// other bases or heads are another asset; its slug takes the next free suffix
	main := r.Git("rev-parse", "main")
	if s := openCode(t, svc, r.Dir, item(main, "feat")); s.Slug != "repo/feat-2" {
		t.Errorf("a second review of feat is %s, want repo/feat-2", s.Slug)
	}
	// opened by many at once, a new review is made once
	var wg sync.WaitGroup
	got := make([]string, 8)
	for i := range got {
		wg.Go(func() {
			s, err := svc.OpenCode(ctx, agent, service.OpenCodeInput{Repo: r.Dir, Items: []store.CodeItem{item("main", main)}, Title: "Main"})
			if err != nil {
				t.Error(err)
			}
			got[i] = s.Slug
		})
	}
	wg.Wait()
	if got[0] != "repo/"+main || slices.ContainsFunc(got, func(s string) bool { return s != got[0] }) {
		t.Errorf("concurrent opens = %v, want one slug", got)
	}
	rows, err := st.ListAssets(ctx, store.AssetFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Errorf("%d assets, want 3", len(rows))
	}
	for _, row := range rows {
		if row.Latest == nil || row.Latest.Number != 1 {
			t.Errorf("%s: latest %+v, want v1", row.Slug, row.Latest)
		}
	}
}

func TestOpenCodeSlugs(t *testing.T) {
	svc, _ := newService(t)
	r := gittest.New(t)
	r.Git("branch", "Feat/Ääkkönen_x.1")
	r.Git("branch", "x")
	for _, c := range []struct {
		item store.CodeItem
		want string
	}{
		{store.CodeItem{Name: "Feat/Ääkkönen_x.1", Base: "main", Head: "Feat/Ääkkönen_x.1"}, "repo/feat---kk-nen_x.1"},
		{store.CodeItem{Name: "..hidden", Base: "main", Head: "x"}, "repo/hidden"},
		{store.CodeItem{Name: "/", Base: "main", Head: "main"}, "repo/code"},
		{store.CodeItem{Name: strings.Repeat("long", 40), Base: "x", Head: "main"}, "repo/" + strings.Repeat("long", 40)[:105]},
	} {
		sum, err := svc.OpenCode(t.Context(), agent, service.OpenCodeInput{Repo: r.Dir, Items: []store.CodeItem{c.item}})
		if err != nil {
			t.Fatalf("%+v: %v", c.item, err)
		}
		if sum.Slug != c.want {
			t.Errorf("%q: slug %q, want %q", c.item.Name, sum.Slug, c.want)
		}
	}
	// a repository v and a branch that is a number would make the slug v/2,
	// which reads as a version in the page's address: its parts join
	v := gittest.New(t)
	dir := filepath.Join(filepath.Dir(v.Dir), "v")
	if err := os.Rename(v.Dir, dir); err != nil {
		t.Fatal(err)
	}
	sum, err := svc.OpenCode(t.Context(), agent, service.OpenCodeInput{Repo: dir, Items: []store.CodeItem{{Name: "2", Base: "main", Head: "main"}}})
	if err != nil || sum.Slug != "v-2" {
		t.Errorf("a review of branch 2 in repository v: %q, %v; want v-2", sum.Slug, err)
	}
}

func TestOpenCodeRefusesWhatGitCannotRead(t *testing.T) {
	svc, _ := newService(t)
	r := featRepo(t)
	for _, c := range []struct {
		in   service.OpenCodeInput
		want string
	}{
		{service.OpenCodeInput{Repo: r.Dir}, "repo and items required"},
		{service.OpenCodeInput{Items: []store.CodeItem{item("main", "feat")}}, "repo and items required"},
		{service.OpenCodeInput{Repo: r.Dir, Items: []store.CodeItem{{Base: "main"}}}, "each item needs base and head"},
		{service.OpenCodeInput{Repo: r.Dir, Items: []store.CodeItem{item("main", "nope")}}, "unknown ref in " + r.Dir + ": nope"},
		{service.OpenCodeInput{Repo: r.Dir, Items: []store.CodeItem{item("-x", "feat")}}, "not a ref: -x"},
		{service.OpenCodeInput{Repo: t.TempDir(), Items: []store.CodeItem{item("main", "feat")}}, "not a git repository"},
	} {
		_, err := svc.OpenCode(t.Context(), agent, c.in)
		if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("OpenCode(%+v) = %v, want ErrInvalid %q", c.in, err, c.want)
		}
	}
	// a folder is named locally, never remotely
	paired := service.Who{Principal: owner.Principal, DeviceID: "paired"}
	_, err := svc.OpenCode(t.Context(), paired, service.OpenCodeInput{Repo: r.Dir, Items: []store.CodeItem{item("main", "feat")}})
	if !errors.Is(err, service.ErrForbidden) {
		t.Errorf("OpenCode from a paired device = %v, want ErrForbidden", err)
	}
}

func TestNewCommitMakesNewVersionWithSubjects(t *testing.T) {
	svc, st := newService(t)
	r := featRepo(t)
	ctx := t.Context()
	sum := openCode(t, svc, r.Dir, item("main", "feat"))
	a := assetOf(t, st, sum.Slug)
	v1, err := st.VersionByNumber(ctx, a.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if v1.Note != "two" {
		t.Errorf("v1 note = %q, want the branch's commits", v1.Note)
	}
	if v := noteHeads(t, svc, st, sum.Slug); v != nil {
		t.Errorf("an unmoved branch made v%d", v.Number)
	}

	r.Commit("b.txt", "b\n", "add b")
	head := r.Commit("c.txt", "c\n", "add c")
	v2 := noteHeads(t, svc, st, sum.Slug)
	if v2 == nil || v2.Number != 2 || v2.Note != "add c\nadd b" {
		t.Fatalf("after two commits: %+v, want v2 with their subjects", v2)
	}
	commits := versionCommits(t, st, a.ID, 2)
	want := store.VersionCommit{VersionID: v2.ID, Item: 0, Name: "feat", Base: "main", Head: "feat", BaseSHA: r.Git("rev-parse", "main"), HeadSHA: head}
	if len(commits) != 1 || commits[0].Seen == "" {
		t.Fatalf("v2 commits = %+v", commits)
	}
	if commits[0].Seen = ""; commits[0] != want {
		t.Errorf("v2 commit = %+v, want %+v", commits[0], want)
	}
	if got := r.Git("rev-parse", "refs/spiffa/"+a.ID+"/v2"); got != head {
		t.Errorf("refs/spiffa/%s/v2 = %s, want %s", a.ID, got, head)
	}
	if v := noteHeads(t, svc, st, sum.Slug); v != nil {
		t.Errorf("reading again made v%d", v.Number)
	}

	// the note has at most 20 lines, the newest commits
	for i := range 25 {
		r.Git("commit", "-q", "--allow-empty", "-m", fmt.Sprintf("commit %d", i+1))
	}
	v3 := noteHeads(t, svc, st, sum.Slug)
	if lines := strings.Split(v3.Note, "\n"); len(lines) != 20 || lines[0] != "commit 25" || lines[19] != "commit 6" {
		t.Errorf("v3 note = %q", v3.Note)
	}
	if sum, _ := svc.OpenCode(ctx, agent, service.OpenCodeInput{Repo: r.Dir, Items: []store.CodeItem{item("main", "feat")}}); sum.Latest == nil || sum.Latest.Number != 3 {
		t.Errorf("reopening after v3: latest %+v", sum.Latest)
	}
}

func TestNoteHeadsKeepsARefThatWentMissing(t *testing.T) {
	svc, st := newService(t)
	r := featRepo(t)
	sum := openCode(t, svc, r.Dir, item("main", "feat"))
	a := assetOf(t, st, sum.Slug)
	ref := "refs/spiffa/" + a.ID + "/v1"
	r.Git("update-ref", "-d", ref)
	if v := noteHeads(t, svc, st, sum.Slug); v != nil {
		t.Errorf("an unmoved branch made v%d", v.Number)
	}
	if got := r.Git("rev-parse", ref); got != r.Git("rev-parse", "feat") {
		t.Errorf("%s = %s after NoteHeads, want feat's head", ref, got)
	}
}

// failGit makes git fail, with an error of its own, to look up the commit
// sha, as a broken repository or a git that runs out of time does, until
// the returned stop is called.
func failGit(t *testing.T, sha string) (stop func()) {
	t.Helper()
	testenv.SkipOnWindows(t, "fakes git with a POSIX shell script")
	gitPath := testenv.Tool(t, "git")
	dir := t.TempDir()
	failing := filepath.Join(dir, "failing")
	if err := os.WriteFile(failing, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ncase \"$*\" in *\"--verify --quiet " + sha + "^{commit}\"*)\n" +
		"  if [ -e '" + failing + "' ]; then echo 'fatal: the object database cannot be read' >&2; exit 128; fi;;\nesac\n" +
		"exec '" + gitPath + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() {
		if err := os.Remove(failing); err != nil {
			t.Fatal(err)
		}
	}
}

// Only a commit git says it does not have is gone for good: a lookup that
// fails otherwise is made again next time, and the ref is written then.
func TestNoteHeadsLooksAgainAfterAFailedLookup(t *testing.T) {
	svc, st := newService(t)
	r := featRepo(t)
	sum := openCode(t, svc, r.Dir, item("main", "feat"))
	a := assetOf(t, st, sum.Slug)
	ref := "refs/spiffa/" + a.ID + "/v1"
	head := r.Git("rev-parse", "feat")
	r.Git("update-ref", "-d", ref)
	stop := failGit(t, head)
	logged := logtest.Capture(t)
	noteHeads(t, svc, st, sum.Slug)
	if refs := spiffaRefs(r); refs != "" {
		t.Fatalf("refs while git failed: %q", refs)
	}
	if !strings.Contains(logged.String(), "looking for "+head+" in "+r.Dir+": fatal: the object database cannot be read") {
		t.Errorf("the log: %q", logged)
	}
	stop()
	noteHeads(t, svc, st, sum.Slug)
	if got := r.Git("rev-parse", ref); got != head {
		t.Errorf("%s = %s once git works again, want feat's head %s", ref, got, head)
	}
}

func TestNoteHeadsRecordsTheLastHeadOfAGoneBranch(t *testing.T) {
	svc, st := newService(t)
	r := featRepo(t)
	r.Git("branch", "top", "feat")
	sum := openCode(t, svc, r.Dir, item("main", "feat"), item("feat", "top"))
	a := assetOf(t, st, sum.Slug)
	top := r.Git("rev-parse", "top")
	r.Git("branch", "-D", "top")
	head := r.Commit("b.txt", "b\n", "add b")
	v2 := noteHeads(t, svc, st, sum.Slug)
	if v2 == nil || v2.Note != "add b" {
		t.Fatalf("after a commit on feat: %+v", v2)
	}
	commits := versionCommits(t, st, a.ID, 2)
	v1 := versionCommits(t, st, a.ID, 1)
	if len(commits) != 2 || commits[0].HeadSHA != head || commits[1].HeadSHA != top || commits[1].Seen != v1[1].Seen || commits[1].BaseSHA != head {
		t.Errorf("v2 commits = %+v, want feat's new head, and top's last head as first seen", commits)
	}
	if refs := spiffaRefs(r); refs != strings.Join([]string{
		"refs/spiffa/" + a.ID + "/v1-1", "refs/spiffa/" + a.ID + "/v1-2", "refs/spiffa/" + a.ID + "/v2-1", "refs/spiffa/" + a.ID + "/v2-2",
	}, "\n") {
		t.Errorf("refs:\n%s", refs)
	}
}

func TestOldVersionDiffSurvivesRebase(t *testing.T) {
	svc, st := newService(t)
	r := featRepo(t)
	ctx := t.Context()
	sum := openCode(t, svc, r.Dir, item("main", "feat"))
	a := assetOf(t, st, sum.Slug)
	old := r.Git("rev-parse", "feat")

	r.Git("checkout", "-q", "main")
	r.Commit("m.txt", "m\n", "main moves on")
	r.Git("checkout", "-q", "feat")
	r.Git("rebase", "-q", "main")
	if v2 := noteHeads(t, svc, st, sum.Slug); v2 == nil || v2.Number != 2 {
		t.Fatalf("the rebase made %+v, want v2", v2)
	}
	r.Git("reflog", "expire", "--expire=now", "--all")
	r.Git("gc", "-q", "--prune=now")
	if refs := r.Git("for-each-ref", "--contains", old, "--format=%(refname)"); refs != "refs/spiffa/"+a.ID+"/v1" {
		t.Fatalf("refs that keep v1's head: %q, want only its refs/spiffa ref", refs)
	}

	c, err := svc.CodeDiff(ctx, "", sum.Slug, 1, 0, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if c.SHA != old[:len(c.SHA)] || !strings.Contains(c.Diff, "+two") || strings.Contains(c.Diff, "m.txt") {
		t.Errorf("v1's diff after the rebase: %+v", c)
	}
	if c, err = svc.CodeDiff(ctx, "", sum.Slug, 2, 0, "v1", ""); err != nil {
		t.Fatal(err)
	}
	if c.From != old || c.Ancestor || !strings.Contains(c.Diff, "m.txt") {
		t.Errorf("v1 to v2 after the rebase: %+v", c)
	}
}

func TestArchiveDeletesRefs(t *testing.T) {
	svc, st := newService(t)
	r := featRepo(t)
	ctx := t.Context()
	r.Git("checkout", "-q", "-b", "top")
	r.Commit("d.txt", "d\n", "stacked")
	stack, err := svc.OpenCode(ctx, owner, service.OpenCodeInput{Repo: r.Dir, Items: []store.CodeItem{item("main", "feat"), item("feat", "top")}})
	if err != nil {
		t.Fatal(err)
	}
	other := openCode(t, svc, r.Dir, item("main", "top"))
	a, o := assetOf(t, st, stack.Slug), assetOf(t, st, other.Slug)
	stackRefs := "refs/spiffa/" + a.ID + "/v1-1\nrefs/spiffa/" + a.ID + "/v1-2"
	otherRefs := "refs/spiffa/" + o.ID + "/v1"
	both := strings.Join(slices.Sorted(slices.Values([]string{stackRefs, otherRefs})), "\n")
	if got := spiffaRefs(r); got != both {
		t.Fatalf("refs:\n%s\nwant\n%s", got, both)
	}
	r.Git("pack-refs", "--all")

	// the agent's archive of the owner's review asks, and keeps the refs
	if asked, err := svc.Archive(ctx, agent, "", stack.Slug, service.ArchiveInput{}); err != nil || asked.Archived || asked.Request == nil {
		t.Errorf("an agent archiving the owner's review = %+v, %v, want a request", asked, err)
	}
	if got := spiffaRefs(r); got != both {
		t.Errorf("refs after the agent's request:\n%s\nwant\n%s", got, both)
	}
	if _, err := svc.Archive(ctx, owner, "", stack.Slug, service.ArchiveInput{}); err != nil {
		t.Fatal(err)
	}
	if got := spiffaRefs(r); got != otherRefs {
		t.Errorf("refs after archiving %s:\n%s\nwant %s", stack.Slug, got, otherRefs)
	}
	archived := assetOf(t, st, stack.Slug)
	if archived.Archived == "" {
		t.Error("the asset is not archived")
	}
	// an archived review records no heads and keeps no refs
	r.Commit("e.txt", "e\n", "more")
	if v, err := svc.NoteHeads(ctx, archived); v != nil || err != nil {
		t.Errorf("NoteHeads of an archived review = %+v, %v", v, err)
	}
	if v, err := svc.NoteHeads(ctx, a); v != nil || err != nil {
		t.Errorf("NoteHeads of a review read before it was archived = %+v, %v", v, err)
	}
	if got := spiffaRefs(r); got != otherRefs {
		t.Errorf("refs after NoteHeads of the archived review:\n%s", got)
	}
	if _, err := svc.Archive(ctx, owner, "", "nope", service.ArchiveInput{}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("archiving an unknown slug: %v", err)
	}
}

func TestReopeningAnArchivedReviewBringsItBack(t *testing.T) {
	svc, st := newService(t)
	r := featRepo(t)
	ctx := t.Context()
	sum := openCode(t, svc, r.Dir, item("main", "feat"))
	a := assetOf(t, st, sum.Slug)
	heads := []string{r.Git("rev-parse", "feat")}
	heads = append(heads, r.Commit("b.txt", "b\n", "add b"))
	if v2 := noteHeads(t, svc, st, sum.Slug); v2 == nil || v2.Number != 2 {
		t.Fatalf("after a commit: %+v, want v2", v2)
	}
	// keptRefs checks that refs/spiffa keeps the head of every version
	keptRefs := func(when string) {
		t.Helper()
		var want []string
		for i, head := range heads {
			want = append(want, fmt.Sprintf("%s refs/spiffa/%s/v%d", head, a.ID, i+1))
		}
		if got := r.Git("for-each-ref", "--format=%(objectname) %(refname)", "refs/spiffa/"); got != strings.Join(want, "\n") {
			t.Errorf("refs %s:\n%s\nwant\n%s", when, got, strings.Join(want, "\n"))
		}
	}
	// back is the review as opening it again gives it: the same asset, out
	// of the archive and in the asset list, at version n
	back := func(n int, note string) {
		t.Helper()
		again := openCode(t, svc, r.Dir, item("main", "feat"))
		if again.Slug != sum.Slug || again.Latest == nil || again.Latest.Number != n || again.Latest.Note != note || again.Status != "in_review" {
			t.Errorf("reopening the archived review = %+v (latest %+v), want %s at v%d %q", again, again.Latest, sum.Slug, n, note)
		}
		if got := assetOf(t, st, sum.Slug); got.ID != a.ID || got.Archived != "" {
			t.Errorf("after reopening: %+v, want %s not archived", got, a.ID)
		}
		rows, err := st.ListAssets(ctx, store.AssetFilter{})
		if err != nil {
			t.Fatal(err)
		}
		if got := slugs(rows); !slices.Equal(got, []string{sum.Slug}) {
			t.Errorf("asset list after reopening: %v", got)
		}
		events, err := st.EventsAfter(ctx, 0, store.Scope{AssetID: a.ID}, 0)
		if err != nil {
			t.Fatal(err)
		}
		if i := slices.IndexFunc(events, func(e store.Event) bool { return e.Type == "asset.archived" }); i < 0 ||
			!slices.ContainsFunc(events[i:], func(e store.Event) bool { return e.Type == "asset.unarchived" && e.ActorID == agent.Principal.ID }) {
			t.Errorf("events %+v, want asset.unarchived by the agent that reopened it", events)
		}
	}

	// archived, then feat moves on: opening it again brings it back with a
	// version of the new commit, and the refs of all its versions
	if _, err := svc.Archive(ctx, owner, "", sum.Slug, service.ArchiveInput{}); err != nil {
		t.Fatal(err)
	}
	if refs := spiffaRefs(r); refs != "" {
		t.Fatalf("refs after archiving:\n%s", refs)
	}
	heads = append(heads, r.Commit("c.txt", "c\n", "add c"))
	back(3, "add c")
	keptRefs("after reopening with a new commit")
	// it records heads again
	heads = append(heads, r.Commit("d.txt", "d\n", "add d"))
	if v4 := noteHeads(t, svc, st, sum.Slug); v4 == nil || v4.Number != 4 || v4.Note != "add d" {
		t.Errorf("a commit after reopening: %+v, want v4", v4)
	}

	// archived again with no new commit: it comes back at v4 with every ref
	if _, err := svc.Archive(ctx, owner, "", sum.Slug, service.ArchiveInput{}); err != nil {
		t.Fatal(err)
	}
	back(4, "add d")
	keptRefs("after reopening with no new commit")

	// archived again between coming back and writing its refs: the refs stay
	// deleted
	reopened := assetOf(t, st, sum.Slug)
	if _, err := svc.Archive(ctx, owner, "", sum.Slug, service.ArchiveInput{}); err != nil {
		t.Fatal(err)
	}
	if err := service.RestoreRefs(svc, ctx, reopened); err != nil {
		t.Fatal(err)
	}
	if refs := spiffaRefs(r); refs != "" {
		t.Errorf("refs written for a review archived again:\n%s", refs)
	}
}

func slugs(rows []store.AssetRow) []string {
	var out []string
	for _, row := range rows {
		out = append(out, row.Slug)
	}
	return out
}

func TestDiffUsesNoTextconv(t *testing.T) {
	testenv.SkipOnWindows(t, "fakes a textconv driver with a POSIX shell script")
	svc, st := newService(t)
	r := gittest.New(t)
	ctx := t.Context()
	shout := filepath.Join(t.TempDir(), "shout.sh")
	if err := os.WriteFile(shout, []byte("#!/bin/sh\ntr a-z A-Z < \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.Git("config", "diff.shout.textconv", shout)
	r.Commit(".gitattributes", "*.txt diff=shout\n", "shout")
	r.Git("checkout", "-q", "-b", "feat")
	r.Commit("a.txt", "two\n", "two")
	sum := openCode(t, svc, r.Dir, item("main", "feat"))
	r.Commit("a.txt", "three\n", "three")
	noteHeads(t, svc, st, sum.Slug)

	plain, err := svc.CodeDiff(ctx, "", sum.Slug, 1, 0, "", "")
	if err != nil {
		t.Fatal(err)
	}
	compared, err := svc.CodeDiff(ctx, "", sum.Slug, 2, 0, "v1", "")
	if err != nil {
		t.Fatal(err)
	}
	for want, d := range map[string]string{"+two": plain.Diff, "+three": compared.Diff} {
		if !strings.Contains(d, want) || strings.Contains(d, strings.ToUpper(want)) {
			t.Errorf("the diff went through the textconv driver:\n%s", d)
		}
	}
}

func TestCodeDiffFromVersionAlias(t *testing.T) {
	svc, st := newService(t)
	r := featRepo(t)
	ctx := t.Context()
	sum := openCode(t, svc, r.Dir, item("main", "feat"))
	first := r.Git("rev-parse", "feat")
	second := r.Commit("b.txt", "b\n", "second")
	noteHeads(t, svc, st, sum.Slug)

	c, err := svc.CodeDiff(ctx, "", sum.Slug, 2, 0, "v1", "")
	if err != nil {
		t.Fatal(err)
	}
	if c.From != first || c.SHA != r.Git("rev-parse", "--short", second) || !c.Ancestor ||
		len(c.Commits) != 1 || c.Commits[0].Subject != "second" || !strings.Contains(c.Diff, "+b") || strings.Contains(c.Diff, "+two") {
		t.Errorf("v2 from v1: %+v", c)
	}
	// to= takes an alias too, and a commit or ref works as in Spiffa
	if c, err = svc.CodeDiff(ctx, "", sum.Slug, 1, 0, "v2", "v1"); err != nil {
		t.Fatal(err)
	}
	if c.From != second || c.SHA != r.Git("rev-parse", "--short", first) || c.Ancestor || len(c.Commits) != 0 || !strings.Contains(c.Diff, "-b") {
		t.Errorf("v2 to v1: %+v", c)
	}
	if c, err = svc.CodeDiff(ctx, "", sum.Slug, 2, 0, first[:7], "main"); err != nil {
		t.Fatal(err)
	}
	if c.From != first || c.SHA != r.Git("rev-parse", "--short", "main") || c.Ancestor || !strings.Contains(c.Diff, "-two") {
		t.Errorf("from %s to main: %+v", first[:7], c)
	}
	// without from it is the version's change since its base
	if c, err = svc.CodeDiff(ctx, "", sum.Slug, 2, 0, "", ""); err != nil {
		t.Fatal(err)
	}
	if c.From != "" || c.SHA != r.Git("rev-parse", "--short", second) || !strings.Contains(c.Diff, "+two") || !strings.Contains(c.Diff, "+b") ||
		len(c.Commits) != 2 || c.Commits[0].Subject != "two" || c.Commits[1].Subject != "second" {
		t.Errorf("v2's diff: %+v", c)
	}

	for _, from := range []string{"v3", "v0", "v01"} {
		if _, err := svc.CodeDiff(ctx, "", sum.Slug, 2, 0, from, ""); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("from %s: %v, want ErrInvalid", from, err)
		}
	}
}

func TestCodeDiffRefusesRevisionSyntax(t *testing.T) {
	svc, _ := newService(t)
	r := featRepo(t)
	ctx := t.Context()
	sum := openCode(t, svc, r.Dir, item("main", "feat"))
	for _, c := range []struct{ from, to, want string }{
		{"feat~1", "", "no commit feat~1 in this repository"},
		{"feat^", "", "no commit feat^ in this repository"},
		{"feat@{1}", "", "no commit feat@{1} in this repository"},
		{"@{-1}", "", "no commit @{-1} in this repository"},
		{":/second", "", "no commit :/second in this repository"},
		{"main..feat", "", "no commit main..feat in this repository"},
		{"main:a.txt", "", "no commit main:a.txt in this repository"},
		{"main", "feat~1", "no commit feat~1 in this repository"},
		{"nope", "", "no commit nope in this repository"},
		{"-x", "", "no commit -x in this repository"},
		{"main", "--all", "no commit --all in this repository"},
		{"main", "deadbeef1", "no commit deadbeef1 in this repository"},
		{"v2", "", "no version v2 of repo/feat"},
	} {
		_, err := svc.CodeDiff(ctx, "", sum.Slug, 1, 0, c.from, c.to)
		if !errors.Is(err, store.ErrInvalid) || err.Error() != c.want {
			t.Errorf("from %q to %q: %v, want %q", c.from, c.to, err, c.want)
		}
	}
	for _, c := range []struct {
		slug    string
		n, item int
		want    error
	}{
		{sum.Slug, 2, 0, store.ErrNotFound},
		{sum.Slug, 1, 1, store.ErrNotFound},
		{sum.Slug, 1, -1, store.ErrNotFound},
		{"nope", 1, 0, store.ErrNotFound},
	} {
		if _, err := svc.CodeDiff(ctx, "", c.slug, c.n, c.item, "", ""); !errors.Is(err, c.want) {
			t.Errorf("CodeDiff(%s, v%d, item %d) = %v, want %v", c.slug, c.n, c.item, err, c.want)
		}
	}
}

func TestCodeDiffOfAnAssetThatIsNotCode(t *testing.T) {
	svc, st := newService(t)
	err := st.Write(t.Context(), func(tx *store.Tx) error {
		_, err := tx.CreateAsset(store.Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CodeDiff(t.Context(), "", "char-06", 1, 0, "", ""); !errors.Is(err, store.ErrInvalid) || err.Error() != "char-06 is not a code review" {
		t.Errorf("CodeDiff of a model: %v", err)
	}
	if _, err := svc.NoteHeads(t.Context(), assetOf(t, st, "char-06")); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("NoteHeads of a model: %v", err)
	}
	if _, err := svc.CodeVersions(t.Context(), "", "char-06"); !errors.Is(err, store.ErrInvalid) || err.Error() != "char-06 is not a code review" {
		t.Errorf("CodeVersions of a model: %v", err)
	}
}

func TestNoteHeadsKeepsTheRefsOfEveryVersion(t *testing.T) {
	svc, st := newService(t)
	r := featRepo(t)
	sum := openCode(t, svc, r.Dir, item("main", "feat"))
	a := assetOf(t, st, sum.Slug)
	r.Commit("b.txt", "b\n", "add b")
	noteHeads(t, svc, st, sum.Slug)
	r.Commit("c.txt", "c\n", "add c")
	noteHeads(t, svc, st, sum.Slug)
	want := spiffaRefs(r)
	// v1's ref goes, and v2's points elsewhere; the latest, v3, is as it was
	v1, v2 := "refs/spiffa/"+a.ID+"/v1", "refs/spiffa/"+a.ID+"/v2"
	r.Git("update-ref", "-d", v1)
	r.Git("update-ref", v2, r.Git("rev-parse", "main"))
	if v := noteHeads(t, svc, st, sum.Slug); v != nil {
		t.Fatalf("an unmoved branch made v%d", v.Number)
	}
	if got := spiffaRefs(r); got != want {
		t.Fatalf("refs after NoteHeads:\n%s\nwant:\n%s", got, want)
	}
	for n, ref := range []string{v1, v2} {
		if got := r.Git("rev-parse", ref); got != versionCommits(t, st, a.ID, n+1)[0].HeadSHA {
			t.Errorf("%s = %s, want v%d's head", ref, got, n+1)
		}
	}

	// every version's commits come in one call, newest first, and the call
	// records no new head
	r.Commit("d.txt", "d\n", "add d")
	versions, err := svc.CodeVersions(t.Context(), "", sum.Slug)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, v := range versions {
		got = append(got, fmt.Sprintf("v%d %s", v.Version, v.Commits[0].HeadSHA))
	}
	var want3 []string
	for n := 3; n >= 1; n-- {
		want3 = append(want3, fmt.Sprintf("v%d %s", n, versionCommits(t, st, a.ID, n)[0].HeadSHA))
	}
	if !slices.Equal(got, want3) {
		t.Errorf("CodeVersions = %v, want %v", got, want3)
	}
	if _, err := svc.CodeVersions(t.Context(), "", "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("CodeVersions of an unknown asset: %v", err)
	}
}

// collect drops every reference to commits only refs/spiffa keep, and has git
// delete them.
func collect(r *gittest.Repo) {
	for _, ref := range strings.Fields(spiffaRefs(r)) {
		r.Git("update-ref", "-d", ref)
	}
	r.Git("reflog", "expire", "--expire=now", "--all")
	r.Git("gc", "-q", "--prune=now")
}

func TestCodeDiffOfCommitsGitCollected(t *testing.T) {
	svc, st := newService(t)
	r := featRepo(t)
	ctx := t.Context()
	sum := openCode(t, svc, r.Dir, item("main", "feat"))
	old := r.Git("rev-parse", "feat")
	r.Git("commit", "-q", "--amend", "-m", "two, amended")
	noteHeads(t, svc, st, sum.Slug)
	collect(r)
	if out, err := exec.Command("git", "-C", r.Dir, "cat-file", "-e", old).CombinedOutput(); err == nil {
		t.Fatalf("git still has v1's head %s: %s", old, out)
	}

	for _, c := range []struct {
		n          int
		from, to   string
		wantGoneIn int
	}{
		{1, "", "", 1},
		{2, "v1", "", 1},
		{1, "main", "", 1},
		{2, "main", "v1", 1},
	} {
		_, err := svc.CodeDiff(ctx, "", sum.Slug, c.n, 0, c.from, c.to)
		want := fmt.Sprintf("the commits of v%d are gone from the repository", c.wantGoneIn)
		if !errors.Is(err, store.ErrNotFound) || err == nil || err.Error() != want {
			t.Errorf("CodeDiff(v%d, from %q, to %q) = %v, want ErrNotFound %q", c.n, c.from, c.to, err, want)
		}
	}
	if _, err := svc.CodeDiff(ctx, "", sum.Slug, 2, 0, "", ""); err != nil {
		t.Errorf("v2, whose commits git has: %v", err)
	}
	// NoteHeads makes no ref for a commit that is gone.
	noteHeads(t, svc, st, sum.Slug)
	a := assetOf(t, st, sum.Slug)
	if got := spiffaRefs(r); got != "refs/spiffa/"+a.ID+"/v2" {
		t.Errorf("refs after NoteHeads: %q, want v2's only", got)
	}
	// and once it found the commit gone, it does not look for it again
	calls := logGit(t)
	noteHeads(t, svc, st, sum.Slug)
	if ran := calls(); !strings.Contains(ran, "for-each-ref") || strings.Contains(ran, old) {
		t.Errorf("NoteHeads ran git as\n%s\nlooking for v1's head %s, which it found gone before", ran, old)
	}
}

// logGit logs the arguments of each git command the test runs from now on,
// one command a line, and returns what the log holds when called.
func logGit(t *testing.T) func() string {
	t.Helper()
	testenv.SkipOnWindows(t, "fakes git with a POSIX shell script")
	gitPath := testenv.Tool(t, "git")
	dir := t.TempDir()
	logPath := filepath.Join(dir, "git.log")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + logPath + "'\nexec '" + gitPath + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() string {
		data, _ := os.ReadFile(logPath)
		return string(data)
	}
}

func TestReadingACodeAssetRecordsItsHeads(t *testing.T) {
	svc, st := newService(t)
	r := featRepo(t)
	ctx := t.Context()
	sum := openCode(t, svc, r.Dir, item("main", "feat"))
	r.Commit("b.txt", "b\n", "add b")
	a, err := svc.GetAsset(ctx, "", sum.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if a.Latest == nil || a.Latest.Number != 2 || a.Latest.Note != "add b" || a.Latest.Author != "" || len(a.Versions) != 2 {
		t.Fatalf("GET after a commit: latest %+v, versions %+v", a.Latest, a.Versions)
	}
	var meta store.CodeMeta
	if err := json.Unmarshal(a.Meta, &meta); err != nil || meta.Repo != r.Dir || len(meta.Items) != 1 {
		t.Fatalf("meta %s: %v", a.Meta, err)
	}
	v, err := svc.GetVersion(ctx, "", sum.Slug, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Commits) != 1 || v.Commits[0].HeadSHA != r.Git("rev-parse", "feat") || v.Commits[0].Name != "feat" || v.Files == nil {
		t.Fatalf("v2 = %+v", v)
	}

	r.Commit("c.txt", "c\n", "add c")
	// reading a version records nothing: only reading the asset and a new
	// thread do
	if _, err := svc.GetVersion(ctx, "", sum.Slug, 2); err != nil {
		t.Fatal(err)
	}
	if latest, err := st.LatestCodeVersion(ctx, assetOf(t, st, sum.Slug).ID); err != nil || latest.Number != 2 {
		t.Fatalf("after reading v2 the latest version is %+v, %v; want v2", latest, err)
	}
	th, err := svc.NewThread(ctx, owner, "", sum.Slug, service.NewThreadInput{Anchor: json.RawMessage(`{"kind":"code","item":0,"file":"c.txt","side":"new","line":1,"code":"c"}`), Body: "why c?"})
	if err != nil {
		t.Fatal(err)
	}
	if th.Version != 3 || th.Comments[0].Author != "You" || !th.AwaitingAgent {
		t.Fatalf("a thread written after a commit: %+v, want it on v3", th)
	}
	// a thread on the version on screen stays there
	if th, err = svc.NewThread(ctx, owner, "", sum.Slug, service.NewThreadInput{Version: 1, Body: "and this?"}); err != nil || th.Version != 1 {
		t.Fatalf("a thread on v1: %+v, %v", th, err)
	}
	if _, err := svc.NewThread(ctx, owner, "", sum.Slug, service.NewThreadInput{Version: 9, Body: "x"}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a thread on v9: %v, want ErrNotFound", err)
	}
}

// A thread on a code review is on an item the version it is written on
// has: in general, or on a line of a file, in the shape the page sends; or
// on the spot of another medium, such as a passage of a rendered markdown
// file.
func TestACodeThreadIsOnAnItemOfTheReview(t *testing.T) {
	svc, _ := newService(t)
	r := featRepo(t)
	ctx := t.Context()
	r.Git("branch", "top", "feat")
	sum := openCode(t, svc, r.Dir, item("main", "feat"), item("feat", "top"))
	accepted := []string{
		``,
		`null`,
		`{"kind":"code","item":1}`,
		`{"kind":"code","item":0,"file":"a.txt","side":"new","line":2,"code":"two"}`,
		`{"kind":"code","item":1,"file":"a.txt","side":"old","line":1}`,
		`{"kind":"code","item":0,"path":"a.txt","side":"new","line":2,"code":"two","sha":"abc1234"}`,
		`{"kind":"code","item":1,"sha":"abc1234"}`,
		`{"kind":"text","item":0,"path":"a.txt","side":"new","quote":"two","start":4,"end":7}`,
		`{"kind":"image","name":"a.png","point":[0.5,0.5]}`,
	}
	for _, anchor := range accepted {
		if _, err := svc.NewThread(ctx, owner, "", sum.Slug, service.NewThreadInput{Anchor: json.RawMessage(anchor), Body: "x"}); err != nil {
			t.Errorf("a thread at %s: %v", anchor, err)
		}
	}
	shape := `anchor: give {"kind": "code", "item": n}, and for a line also "file" (or "path"), "side" ("old" or "new"), "line" (from 1) and, optionally, its "code" and "sha"; or another medium's anchor, such as {"kind": "text", …}`
	for anchor, want := range map[string]string{
		`{"kind":"code","item":2}`:                       "unknown item",
		`{"kind":"code","item":5}`:                       "unknown item",
		`{"kind":"code","item":-1}`:                      "unknown item",
		`{"kind":"code"}`:                                "unknown item",
		`{"kind":"pottery","x":0.5}`:                     shape,
		`{"item":0}`:                                     shape,
		`[0]`:                                            shape,
		`"item 0"`:                                       shape,
		`{"kind":"code","item":"0"}`:                     shape,
		`{"kind":"code","item":0.5}`:                     shape,
		`{"kind":"code","item":0,"colour":"red"}`:        shape,
		`{"kind":"code","item":0,"sha":7}`:               shape,
		`{"kind":"code","item":0,"file":"a.txt"}`:        shape,
		`{"kind":"code","item":0,"side":"new","line":2}`: shape,
		`{"kind":"code","item":0,"file":"a.txt","side":"up","line":2}`:                 shape,
		`{"kind":"code","item":0,"file":"a.txt","side":"new","line":0}`:                shape,
		`{"kind":"code","item":0,"file":"","side":"new","line":2}`:                     shape,
		`{"kind":"code","item":0,"path":"","side":"new","line":2}`:                     shape,
		`{"kind":"code","item":0,"file":"a.txt","path":"a.txt","side":"new","line":2}`: shape,
		`{"kind":"code","item":0,"code":"two"}`:                                        shape,
	} {
		_, err := svc.NewThread(ctx, owner, "", sum.Slug, service.NewThreadInput{Anchor: json.RawMessage(anchor), Body: "x"})
		if !errors.Is(err, store.ErrInvalid) || err.Error() != want {
			t.Errorf("a thread at %s: %v, want ErrInvalid %q", anchor, err, want)
		}
	}
	if got := threadsOf(t, svc, sum.Slug); len(got) != len(accepted) {
		t.Errorf("%d threads stored, want the %d accepted", len(got), len(accepted))
	}
}

// tick waits until store.Now moves on, so the next write gets a later time.
func tick() {
	for start := store.Now(); store.Now() == start; {
	}
}

// A checkout reads the code review someone opened or wrote on last: opening
// one again puts it first, a version recorded on a read does not, and a
// review opened in another worktree of the repository is not the
// checkout's.
func TestOpeningAReviewAgainPutsItFirstInItsCheckout(t *testing.T) {
	svc, _ := newService(t)
	r := featRepo(t)
	ctx := t.Context()
	wt := filepath.Join(filepath.Dir(r.Dir), "wt")
	r.Git("worktree", "add", "-q", wt, "-b", "other", "feat")
	main := r.Git("rev-parse", "main")
	feat := openCode(t, svc, r.Dir, item("main", "feat"))
	tick()
	second := openCode(t, svc, r.Dir, item(main, "feat"))
	tick()
	other := openCode(t, svc, wt, item("main", "other"))
	reviews := func(repo string) []string {
		t.Helper()
		list, err := svc.ListAssets(ctx, service.AssetQuery{Kind: "code", Repo: repo, ByActivity: true})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, a := range list {
			out = append(out, a.Slug)
		}
		return out
	}
	if got := reviews(r.Dir); !slices.Equal(got, []string{second.Slug, feat.Slug}) {
		t.Fatalf("the reviews of the checkout = %v, want the one opened last first", got)
	}
	if got := reviews(wt); !slices.Equal(got, []string{other.Slug}) {
		t.Errorf("the reviews of the worktree = %v", got)
	}

	tick()
	openCode(t, svc, r.Dir, item("main", "feat"))
	if got := reviews(r.Dir); !slices.Equal(got, []string{feat.Slug, second.Slug}) {
		t.Errorf("after opening %s again: %v", feat.Slug, got)
	}
	tick()
	r.Commit("b.txt", "b\n", "add b")
	if a, err := svc.GetAsset(ctx, "", second.Slug); err != nil || a.Latest.Number != 2 {
		t.Fatalf("reading %s after a commit: %+v, %v", second.Slug, a.Latest, err)
	}
	if got := reviews(r.Dir); !slices.Equal(got, []string{feat.Slug, second.Slug}) {
		t.Errorf("after a read recorded v2 of %s: %v", second.Slug, got)
	}
	tick()
	if _, err := svc.NewThread(ctx, owner, "", second.Slug, service.NewThreadInput{Body: "why b?"}); err != nil {
		t.Fatal(err)
	}
	if got := reviews(r.Dir); !slices.Equal(got, []string{second.Slug, feat.Slug}) {
		t.Errorf("after a thread on %s: %v", second.Slug, got)
	}
}

// HEAD and @ are read by git in each worktree as its own checkout, so a
// review keeps the branch they name when it is opened, or on a detached
// HEAD the commit, in a range and in an item as in a bare open: a later
// switch of that checkout, or the removal of its worktree, records no
// version of another branch.
func TestASymbolicHeadIsPinnedWhenTheReviewOpens(t *testing.T) {
	svc, st := newService(t)
	r := featRepo(t)
	ctx := t.Context()
	wt := filepath.Join(filepath.Dir(r.Dir), "wt")
	r.Git("worktree", "add", "-q", wt, "-b", "wt-branch", "feat")
	wtHead := r.Git("-C", wt, "rev-parse", "HEAD")

	cases := []struct {
		name string
		refs []string
	}{
		{"a range main..HEAD", []string{"main..HEAD"}},
		{"a range main...@", []string{"main...@"}},
		{"a bare HEAD", []string{"HEAD"}},
	}
	var slugs []string
	for _, c := range cases {
		items, err := service.CodeItems(ctx, wt, c.refs, "main")
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		sum, err := svc.OpenCode(ctx, agent, service.OpenCodeInput{Repo: wt, Items: items})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		meta := codeMeta(t, assetOf(t, st, sum.Slug))
		if it := meta.Items[0]; it.Head != "wt-branch" || it.Name != "wt-branch" || it.Base != "main" {
			t.Errorf("%s: the item is %+v, want wt-branch against main", c.name, it)
		}
		slugs = append(slugs, sum.Slug)
	}
	// an item named HEAD, as the HTTP API takes it
	sum := openCode(t, svc, wt, item("HEAD", "HEAD"))
	if it := codeMeta(t, assetOf(t, st, sum.Slug)).Items[0]; it.Base != "wt-branch" || it.Head != "wt-branch" || it.Name != "wt-branch" {
		t.Errorf("an item HEAD..HEAD is %+v, want wt-branch", it)
	}

	r.Git("-C", wt, "checkout", "-q", "--detach")
	r.Git("worktree", "remove", wt)
	r.Git("checkout", "-q", "main")
	r.Commit("c.txt", "c\n", "main moves on")
	for _, slug := range slugs {
		if v := noteHeads(t, svc, st, slug); v != nil {
			t.Errorf("%s: a version at main after the worktree went: v%d", slug, v.Number)
		}
		if c := versionCommits(t, st, assetOf(t, st, slug).ID, 1); c[0].HeadSHA != wtHead {
			t.Errorf("%s: v1's head is %s, want %s", slug, c[0].HeadSHA, wtHead)
		}
	}

	// a detached HEAD is its commit, in full, named by its short id
	r.Git("checkout", "-q", "--detach", "feat")
	featSHA, short := r.Git("rev-parse", "feat"), r.Git("rev-parse", "--short", "feat")
	items, err := service.CodeItems(ctx, r.Dir, []string{"main..HEAD"}, "")
	if err != nil {
		t.Fatal(err)
	}
	sum = openCode(t, svc, r.Dir, items...)
	if it := codeMeta(t, assetOf(t, st, sum.Slug)).Items[0]; it.Head != featSHA || it.Name != short {
		t.Errorf("a detached HEAD's item is %+v, want head %s named %s", it, featSHA, short)
	}
	r.Git("checkout", "-q", "main")
	if v := noteHeads(t, svc, st, sum.Slug); v != nil {
		t.Errorf("a checkout of main recorded v%d of the detached review", v.Number)
	}
}

func codeMeta(t *testing.T, a store.Asset) store.CodeMeta {
	t.Helper()
	var meta store.CodeMeta
	if err := json.Unmarshal(a.Meta, &meta); err != nil {
		t.Fatal(err)
	}
	return meta
}

// Branches that share no history have no change of one since it left the
// other: opening such a review is refused, and a head that moves to
// unrelated history answers its diff with that, never a failure of the
// server.
func TestBranchesThatShareNoHistory(t *testing.T) {
	svc, st := newService(t)
	r := featRepo(t)
	r.Git("checkout", "-q", "--orphan", "docs")
	r.Commit("index.md", "docs\n", "docs")
	_, err := svc.OpenCode(t.Context(), agent, service.OpenCodeInput{Repo: r.Dir, Items: []store.CodeItem{item("main", "docs")}})
	if !errors.Is(err, store.ErrInvalid) || err.Error() != "docs shares no history with main" {
		t.Errorf("opening main..docs: %v, want ErrInvalid \"docs shares no history with main\"", err)
	}

	sum := openCode(t, svc, r.Dir, item("main", "feat"))
	r.Git("branch", "-f", "feat", "docs")
	if v := noteHeads(t, svc, st, sum.Slug); v == nil || v.Number != 2 {
		t.Fatalf("feat moved to unrelated history: %+v", v)
	}
	_, err = svc.CodeDiff(t.Context(), "", sum.Slug, 2, 0, "", "")
	if kind, msg := service.Failure(err); kind != service.Conflict || msg != "feat shares no history with main" {
		t.Errorf("the diff of v2: %v (kind %v), want a Conflict \"feat shares no history with main\"", err, kind)
	}
	if _, err := svc.CodeDiff(t.Context(), "", sum.Slug, 2, 0, "v1", ""); err != nil {
		t.Errorf("comparing v1 with v2: %v", err)
	}
}

// A code review's versions come from git, never from publish: publishing on
// a code review, or a new asset of kind code, is refused with where they
// come from, and nothing is stored. open_code_review takes a note instead:
// the version it records when the heads moved has it, and otherwise the
// newest version gets it, unless that version has a note already.
func TestACodeReviewGetsItsVersionsFromOpenCode(t *testing.T) {
	svc, st := newService(t)
	r := featRepo(t)
	ctx := t.Context()
	sum := openCode(t, svc, r.Dir, item("main", "feat"))
	shot := writeFile(t, t.TempDir(), "shot.png", "a screenshot of the review")
	want := "a code review gets its versions from open_code_review (spiffa open)"
	for _, c := range []struct {
		slug, kind string
	}{{sum.Slug, ""}, {sum.Slug, "code"}, {"made/by-publish", "code"}} {
		_, err := svc.Publish(ctx, agent, "", c.slug, service.PublishInput{Kind: c.kind, Files: []service.FileInput{{Path: shot, Role: "image"}}})
		if !errors.Is(err, store.ErrInvalid) || err.Error() != want {
			t.Errorf("publishing %s with kind %q: %v, want ErrInvalid %q", c.slug, c.kind, err, want)
		}
	}
	if _, err := svc.GetAsset(ctx, "", "made/by-publish"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a refused publish made made/by-publish: %v", err)
	}
	if a := getAsset(t, svc, sum.Slug); len(a.Versions) != 1 {
		t.Errorf("the review has %d versions after refused publishes", len(a.Versions))
	}
	err := svc.ServeBlob(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), sha("a screenshot of the review"), "")
	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a refused publish stored its file: %v", err)
	}

	note := func(in service.OpenCodeInput) string {
		t.Helper()
		if _, err := svc.OpenCode(ctx, agent, in); err != nil {
			t.Fatal(err)
		}
		return getAsset(t, svc, sum.Slug).Versions[0].Note
	}
	again := service.OpenCodeInput{Repo: r.Dir, Items: []store.CodeItem{item("main", "feat")}}
	// v1 has its commits' subjects: the note does not replace them
	again.Note = "look at the parser"
	if got := note(again); got != "two" {
		t.Errorf("v1's note after opening again with a note = %q, want its subjects", got)
	}
	r.Commit("a.txt", "one\ntwo\nthree\n", "three")
	if got := note(again); got != "look at the parser" {
		t.Errorf("the note of the version opening records = %q", got)
	}
	if a := getAsset(t, svc, sum.Slug); len(a.Versions) != 2 {
		t.Fatalf("versions after a commit: %d", len(a.Versions))
	}
	// a version recorded without a note gets the next note given
	r.Git("commit", "-q", "--allow-empty", "--allow-empty-message", "-m", "")
	noteHeads(t, svc, st, sum.Slug)
	if got := getAsset(t, svc, sum.Slug).Versions[0].Note; got != "" {
		t.Fatalf("a commit with no subject gave the note %q", got)
	}
	again.Note = "the empty commit is on purpose"
	if got := note(again); got != again.Note {
		t.Errorf("the newest version without a note got %q", got)
	}
	again.Note = "a second note"
	if got := note(again); got != "the empty commit is on purpose" {
		t.Errorf("a note replaced the newest version's: %q", got)
	}
	list, err := svc.ListAssets(ctx, service.AssetQuery{Query: "purpose"})
	if err != nil || len(list) != 1 || list[0].Slug != sum.Slug {
		t.Errorf("a search for the added note = %+v, %v", list, err)
	}
}

// A file whose patch is over 1 MiB comes without it, marked too big with
// its line counts, and so does every file past 16 MiB of diff in all; the
// diff keeps each such file's header, so the page lists it where it is.
func TestADiffLeavesOutPatchesTooBigToShow(t *testing.T) {
	svc, _ := newService(t)
	r := featRepo(t)
	var big strings.Builder
	for i := range 40000 {
		fmt.Fprintf(&big, "{\"line\": %d, \"text\": \"generated\"},\n", i)
	}
	r.Commit("assets/voice-pack.json", big.String(), "a generated file")
	r.Commit("a.txt", "one\nTWO\n", "small")
	sum := openCode(t, svc, r.Dir, item("main", "feat"))

	d, err := svc.CodeDiff(t.Context(), "", sum.Slug, 1, 0, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(d.TooBig, []api.TooBigFile{{Index: 1, Added: 40000}}) {
		t.Errorf("too big: %+v, want the file at 1 with 40000 lines added", d.TooBig)
	}
	if !strings.Contains(d.Diff, "diff --git a/assets/voice-pack.json b/assets/voice-pack.json\nnew file mode 100644\n") ||
		!strings.Contains(d.Diff, "+++ b/assets/voice-pack.json\n") || strings.Contains(d.Diff, "generated") {
		t.Errorf("the too big file's part of the diff:\n%.300s", d.Diff)
	}
	if !strings.Contains(d.Diff, "+TWO") || len(d.Diff) > 2000 {
		t.Errorf("the rest of the diff (%d bytes):\n%.300s", len(d.Diff), d.Diff)
	}
	c, err := svc.CodeDiff(t.Context(), "", sum.Slug, 1, 0, "main", "")
	if err != nil || !slices.Equal(c.TooBig, d.TooBig) || strings.Contains(c.Diff, "generated") {
		t.Errorf("a comparison: %+v, %v", c.TooBig, err)
	}

	// past the cap on the whole answer, the next files are too big as well
	service.SetDiffLimits(svc, 1<<20, 50)
	d, err = svc.CodeDiff(t.Context(), "", sum.Slug, 1, 0, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(d.TooBig, []api.TooBigFile{{Index: 0, Added: 1}, {Index: 1, Added: 40000}}) {
		t.Errorf("too big past the cap: %+v", d.TooBig)
	}
	if strings.Contains(d.Diff, "+TWO") {
		t.Errorf("a file past the cap kept its patch:\n%.300s", d.Diff)
	}
}
