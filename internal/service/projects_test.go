package service_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/logtest"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// resolvedTempDir is a temporary folder with its symlinks resolved, as git
// names folders.
func resolvedTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// publishFrom publishes a version of the image asset slug from folder, as
// the CLI does, and returns it as the store has it.
func publishFrom(t *testing.T, svc *service.Service, st *store.Store, slug string, in service.PublishInput) store.Version {
	t.Helper()
	in.Kind = "image"
	in.Files = []service.FileInput{{Path: writeFile(t, t.TempDir(), "image.png", "png of "+slug), Role: "image"}}
	v := publish(t, svc, agent, slug, in)
	a, err := st.AssetBySlug(t.Context(), "", slug)
	if err != nil {
		t.Fatal(err)
	}
	got, err := st.VersionByNumber(t.Context(), a.ID, v.Number)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// A version records the checkout it was published from, its symlinks
// resolved, and the branch it was on; a folder in no repository, as it is
// given, with no branch, as a detached checkout has none. With no folder,
// the project's folder is the one; a project named by its git directory
// names no checkout.
func TestPublishRecordsFolderAndBranch(t *testing.T) {
	svc, st := newService(t)
	r := gittest.New(t)
	dir := resolvedTempDir(t)
	wt, link, detached := filepath.Join(dir, "wt"), filepath.Join(dir, "link"), filepath.Join(dir, "detached")
	r.Git("worktree", "add", "-q", "-b", "feat/x", wt)
	r.Git("worktree", "add", "-q", "--detach", detached)
	if err := links.Dir(wt, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(wt, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	plain := resolvedTempDir(t)
	for _, c := range []struct {
		name           string
		in             service.PublishInput
		folder, branch string
	}{
		{"a worktree by a symlink", service.PublishInput{Folder: link}, wt, "feat/x"},
		{"a subfolder of a worktree", service.PublishInput{Folder: filepath.Join(wt, "sub")}, wt, "feat/x"},
		{"the project alone", service.PublishInput{Project: wt}, wt, "feat/x"},
		{"the main folder", service.PublishInput{Folder: r.Dir, Project: wt}, r.Dir, "main"},
		{"a detached worktree", service.PublishInput{Folder: detached}, detached, ""},
		{"a folder in no repository", service.PublishInput{Folder: plain}, plain, ""},
		{"the project by its git directory", service.PublishInput{Project: filepath.Join(r.Dir, ".git")}, "", ""},
	} {
		slug := "char-06"
		if c.in.Folder == plain { // a project of its own, which has no char-06 yet
			slug = "char-09"
		}
		v := publishFrom(t, svc, st, slug, c.in)
		if v.Folder != c.folder || v.Branch != c.branch {
			t.Errorf("%s: the version's folder %q and branch %q, want %q and %q", c.name, v.Folder, v.Branch, c.folder, c.branch)
		}
	}
	if v := publishFrom(t, svc, st, "char-07", service.PublishInput{}); v.Folder != "" || v.Branch != "" {
		t.Errorf("a publish from nowhere: folder %q and branch %q, want none", v.Folder, v.Branch)
	}
}

// A publish teaches Spiffa the project of its folder: the git directory its
// worktrees share, with the main worktree as its main folder; a folder in
// no repository is a project of its own.
func TestPublishLearnsTheProject(t *testing.T) {
	svc, st := newService(t)
	r := gittest.New(t)
	wt := filepath.Join(resolvedTempDir(t), "wt")
	r.Git("worktree", "add", "-q", "-b", "feat/x", wt)
	publishFrom(t, svc, st, "char-06", service.PublishInput{Folder: wt})
	plain := resolvedTempDir(t)
	publishFrom(t, svc, st, "char-07", service.PublishInput{Folder: plain})
	// a project named by its git directory is the same project
	publishFrom(t, svc, st, "char-08", service.PublishInput{Project: filepath.Join(r.Dir, ".git")})

	got, err := st.Projects(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	common := filepath.Join(r.Dir, ".git")
	want := map[string]string{common: r.Dir, plain: plain}
	if len(got) != len(want) {
		t.Fatalf("the projects = %+v, want %v", got, want)
	}
	for _, p := range got {
		if want[p.ID] != p.Main || p.AssetsPath != "assets.json" || len(p.UseRules) != 0 {
			t.Errorf("project %+v, want main %q and assets.json", p, want[p.ID])
		}
	}
}

// The first rule whose glob matches a name gives its use; with none, game.
func TestUseForFirstMatchElseGame(t *testing.T) {
	rules := []store.UseRule{{Match: "char-*", Use: "game"}, {Match: "ref-*", Use: "reference"}, {Match: "*", Use: "marketing"}}
	got := map[string]string{}
	for _, name := range []string{"char-06", "ref-1", "prop-x"} {
		got[name] = service.UseFor(rules[:2], name)
	}
	if want := map[string]string{"char-06": "game", "ref-1": "reference", "prop-x": "game"}; !reflect.DeepEqual(got, want) {
		t.Errorf("useFor = %v, want %v", got, want)
	}
	if got := service.UseFor(rules, "prop-x"); got != "marketing" {
		t.Errorf("useFor with a catch-all = %q, want marketing", got)
	}
}

// twoProjectsWithA publishes the image a into two repositories' projects
// and returns them with the two assets, the first's first.
func twoProjectsWithA(t *testing.T, svc *service.Service, st *store.Store) (one, two *gittest.Repo, a1, a2 store.Asset) {
	t.Helper()
	one, two = gittest.New(t), gittest.New(t)
	for _, r := range []*gittest.Repo{one, two} {
		publish(t, svc, agent, "a", service.PublishInput{Kind: "image", Project: r.Dir,
			Files: []service.FileInput{{Path: writeFile(t, t.TempDir(), "a.png", "png of "+r.Dir), Role: "image"}}})
	}
	var err error
	if a1, err = st.AssetBySlug(t.Context(), filepath.Join(one.Dir, ".git"), "a"); err != nil {
		t.Fatal(err)
	}
	if a2, err = st.AssetBySlug(t.Context(), filepath.Join(two.Dir, ".git"), "a"); err != nil {
		t.Fatal(err)
	}
	return one, two, a1, a2
}

// The links of a page of an asset carry its project's handle, the remote
// one too; a project's Assets page is /p/<handle>/, and with no project the
// project list.
func TestLinksCarryTheHandle(t *testing.T) {
	logtest.Capture(t) // the pictures are no pictures Spiffa reads
	svc, st := newService(t)
	_, two, _, a2 := twoProjectsWithA(t, svc, st)
	if a2.Handle == "" {
		t.Fatalf("P2's asset has no handle: %+v", a2)
	}
	remoteHost := func(context.Context) (string, error) { return "remote.example", nil }
	th, err := svc.NewThread(t.Context(), agent, two.Dir, "a", service.NewThreadInput{Body: "the sky"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		project string
		in      service.PageInput
		path    string
	}{
		{two.Dir, service.PageInput{Asset: "a", Version: 1}, "/p/" + a2.Handle + "/a/a/v/1"},
		{two.Dir, service.PageInput{Asset: "a"}, "/p/" + a2.Handle + "/a/a"},
		{"", service.PageInput{Thread: th.ID}, "/p/" + a2.Handle + "/a/a/v/1#t-" + th.ID[:8]},
		{two.Dir, service.PageInput{}, "/p/" + a2.Handle + "/"},
		{"", service.PageInput{}, "/projects"},
	} {
		l, err := svc.Links(t.Context(), c.project, c.in, remoteHost)
		if err != nil || !strings.HasSuffix(l.Local, c.path) || !strings.HasPrefix(l.Local, "http://") || l.Remote != "https://remote.example"+c.path || l.State != "up" {
			t.Errorf("Links(%q, %+v) = %+v, %v; want %s on both", c.project, c.in, l, err, c.path)
		}
	}
}

// The project list counts what waits in each project: P1's version with
// no verdict, its two threads awaiting the owner and its pending request. P2, with only an archived
// asset, is left out of the listed projects, but a slug both have lists
// both, the project changed last first.
func TestProjectListCountsAndOrder(t *testing.T) {
	logtest.Capture(t) // the pictures are no pictures Spiffa reads
	svc, st := newService(t)
	one, two, a1, a2 := twoProjectsWithA(t, svc, st)
	for _, body := range []string{"the sky", "the trees"} {
		if _, err := svc.NewThread(t.Context(), agent, two.Dir, "a", service.NewThreadInput{Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	err := st.Write(t.Context(), func(tx *store.Tx) error {
		// P2's threads are on an asset archived since, and P1's are new
		if err := tx.ArchiveAsset(a2.ID, owner.Principal.ID); err != nil {
			return err
		}
		if err := tx.MarkActive(a1.ID, store.Now()); err != nil {
			return err
		}
		_, err := tx.FileRequest(store.Request{Kind: "archive", Target: "archive:" + a1.ID, Project: a1.Project, AssetID: a1.ID,
			RequestedBy: agent.Principal.ID, Reason: "done"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := svc.NewThread(t.Context(), agent, one.Dir, "a", service.NewThreadInput{Body: "look"}); err != nil {
			t.Fatal(err)
		}
	}

	list, err := svc.Projects(t.Context(), service.ProjectQuery{Listed: true})
	if err != nil || len(list) != 1 || list[0].ID != a1.Project || list[0].AwaitingOwner != 3 || list[0].PendingRequests != 1 || list[0].Changed == "" {
		t.Fatalf("the listed projects = %+v, %v; want P1 alone, a version and 2 threads awaiting the owner, 1 pending request", list, err)
	}
	list, err = svc.Projects(t.Context(), service.ProjectQuery{Listed: true, Slug: "a"})
	if err != nil || len(list) != 2 || list[0].ID != a1.Project || list[1].ID != a2.Project || list[1].AwaitingOwner != 0 || list[1].PendingRequests != 0 {
		t.Errorf("the projects with a = %+v, %v; want P1 then P2, which has nothing waiting", list, err)
	}
	if list, err := svc.Projects(t.Context(), service.ProjectQuery{Slug: "nope"}); err != nil || len(list) != 0 {
		t.Errorf("the projects with nope = %+v, %v; want none", list, err)
	}
	if list, err := svc.Projects(t.Context(), service.ProjectQuery{}); err != nil || len(list) != 2 {
		t.Errorf("every project = %+v, %v; want both", list, err)
	}
}

// A request an agent files about an asset is its project's: it has the
// project's handle and address, and counts in that project alone.
func TestAgentRequestsAreTheirAssetsProject(t *testing.T) {
	svc, st := newService(t)
	one, _, a1, a2 := twoProjectsWithA(t, svc, st)
	for _, in := range []service.RequestInput{
		{Kind: "purge", Asset: "a", Version: 1, Reason: "gone"},
		{Kind: "rename", Asset: "a", To: "b", Reason: "better"},
	} {
		r, err := svc.Ask(t.Context(), agent, one.Dir, in)
		if err != nil {
			t.Fatal(err)
		}
		if r.Project != a1.Handle || !strings.Contains(r.URL, "/p/"+a1.Handle+"/") {
			t.Errorf("the %s request: project %q, url %q; want %s's", in.Kind, r.Project, r.URL, a1.Handle)
		}
	}
	if _, err := svc.NewThread(t.Context(), owner, one.Dir, "a", service.NewThreadInput{Body: "keep it"}); err != nil {
		t.Fatal(err) // the owner touched it, so archiving it is a request
	}
	archived, err := svc.Archive(t.Context(), agent, one.Dir, "a", service.ArchiveInput{Reason: "done"})
	if err != nil || archived.Request == nil || archived.Request.Project != a1.Handle {
		t.Errorf("the archive = %+v, %v; want a request of %s", archived, err, a1.Handle)
	}
	list, err := svc.Projects(t.Context(), service.ProjectQuery{Slug: "a"})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list {
		if want := map[string]int{a1.Project: 3, a2.Project: 0}[p.ID]; p.PendingRequests != want {
			t.Errorf("project %s: %d pending requests, want %d", p.Handle, p.PendingRequests, want)
		}
	}
}

// The name the owner allows takes its handle from a project never listed,
// such as a throwaway folder an agent named first; that one gets atlas-2.
func TestAllowedNameTakesTheHandleOfAThrowaway(t *testing.T) {
	svc, st, _, r, id := settingsProject(t)
	throwaway := filepath.Join(t.TempDir(), "atlas")
	if err := os.Mkdir(throwaway, 0o755); err != nil {
		t.Fatal(err)
	}
	sc, err := svc.ScopeOf(t.Context(), throwaway)
	if err != nil || sc.Handle != "atlas" {
		t.Fatalf("the throwaway folder's scope = %+v, %v; want the handle atlas", sc, err)
	}
	r.Commit("spiffa.json", `{"name":"atlas"}`, "settings")
	refresh(t, svc, id)
	allowPending(t, svc)
	if p := projectNow(t, svc, id); p.Handle != "atlas" {
		t.Errorf("the allowed project's handle %q, want atlas", p.Handle)
	}
	if p, err := st.Project(t.Context(), sc.ID); err != nil || p.Handle != "atlas-2" {
		t.Errorf("the throwaway's handle %q, %v; want atlas-2", p.Handle, err)
	}
}

// A read names a folder Spiffa knows no project of: it creates no project
// and takes no handle.
func TestReadsLearnNoProject(t *testing.T) {
	svc, st := newService(t)
	paired := service.Who{Principal: owner.Principal}
	plain := filepath.Join(t.TempDir(), "atlas")
	if err := os.Mkdir(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{plain, gittest.New(t).Dir} {
		if _, err := svc.SceneStyle(t.Context(), folder, ""); err != nil {
			t.Errorf("SceneStyle(%s): %v", folder, err)
		}
		if _, err := svc.Links(t.Context(), folder, service.PageInput{}, func(context.Context) (string, error) { return "", nil }); err != nil {
			t.Errorf("Links(%s): %v", folder, err)
		}
		if _, err := svc.Links(t.Context(), folder, service.PageInput{Asset: "hero"}, func(context.Context) (string, error) { return "", nil }); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("Links(%s, hero): %v, want ErrNotFound", folder, err)
		}
		if _, err := svc.ProjectView(t.Context(), paired, folder); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("ProjectView(%s) from a paired device: %v, want ErrNotFound", folder, err)
		}
		if _, err := svc.Profiles(t.Context(), folder, ""); err != nil {
			t.Errorf("Profiles(%s): %v", folder, err)
		}
		if _, err := svc.Link(t.Context(), paired, folder, service.LinkInput{From: "hero", To: "prop", Type: "related"}); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("Link(%s) from a paired device: %v, want ErrNotFound", folder, err)
		}
	}
	if list, err := st.Projects(t.Context()); err != nil || len(list) != 0 {
		t.Errorf("projects after reads = %+v, %v; want none", list, err)
	}
}

// The project list runs no git while nothing moved, for a repository or a
// folder in none (whose checkouts git lists none of, so it asks whether
// the folder is bare): a checkout added, or another branch checked out,
// lists the checkouts again.
func TestProjectListCachesCheckouts(t *testing.T) {
	svc, _ := newService(t)
	lists := countWorktreeLists(t)
	r, id := knownProject(t, svc)
	plain, err := svc.ScopeOf(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	projectNow(t, svc, id)
	projectNow(t, svc, plain.ID)
	before := lists()
	for range 3 {
		projectNow(t, svc, id)
		projectNow(t, svc, plain.ID)
	}
	if got := lists() - before; got != 0 {
		t.Errorf("three lists with nothing moved ran git worktree list or rev-parse --is-bare-repository %d times, want none", got)
	}
	tree := filepath.Join(testenv.TempDir(t), "tree")
	r.Git("worktree", "add", "-q", "-b", "tree", tree)
	if p := projectNow(t, svc, id); len(p.Checkouts) != 2 || p.Checkouts[1].Folder != tree || p.Checkouts[1].Branch != "tree" {
		t.Errorf("checkouts after a worktree add = %+v", p.Checkouts)
	}
	if out, err := exec.Command("git", "-C", tree, "checkout", "-q", "-b", "other").CombinedOutput(); err != nil {
		t.Fatalf("checkout: %v %s", err, out)
	}
	if p := projectNow(t, svc, id); len(p.Checkouts) != 2 || p.Checkouts[1].Branch != "other" {
		t.Errorf("checkouts after another branch = %+v", p.Checkouts)
	}
}

// countWorktreeLists puts a git first on the PATH that counts each git
// worktree list and rev-parse --is-bare-repository it runs, and returns the
// count so far.
func countWorktreeLists(t *testing.T) func() int {
	t.Helper()
	testenv.SkipOnWindows(t, "fakes git with a POSIX shell script")
	real := testenv.Tool(t, "git")
	dir := t.TempDir()
	log := filepath.Join(dir, "lists")
	script := "#!/bin/sh\ncase \"$*\" in *\"worktree list\"*|*--is-bare-repository*) echo >> '" + log + "';; esac\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() int {
		data, _ := os.ReadFile(log)
		return strings.Count(string(data), "\n")
	}
}

// An agent's list of the threads on one asset, scoped to its checkout's
// project as MCP list_threads asks, lists the threads on an asset with no
// project and on another project's asset named <handle>:<slug>, as the
// asset lookup reaches both.
func TestThreadsOnAnAssetOutsideTheCallersProject(t *testing.T) {
	logtest.Capture(t) // the pictures are no pictures Spiffa reads
	svc, st := newService(t)
	one, two, _, a2 := twoProjectsWithA(t, svc, st)
	publishImage(t, svc, "up", "") // no project
	newThread(t, svc, owner, "up", "fix this")
	if _, err := svc.NewThread(t.Context(), owner, two.Dir, "a", service.NewThreadInput{Body: "the sky"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.NewThread(t.Context(), owner, one.Dir, "a", service.NewThreadInput{Body: "mine"}); err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"up", a2.Handle + ":a", "a"} {
		for _, awaiting := range []bool{false, true} {
			q := service.ThreadQuery{Status: "open", AwaitingAgent: awaiting, Project: one.Dir, OnLatest: true}
			ths, err := svc.Threads(t.Context(), one.Dir, slug, q)
			if err != nil || len(ths) != 1 {
				t.Errorf("Threads(%s, awaiting %v) = %d threads, %v; want 1", slug, awaiting, len(ths), err)
			}
			news, total, err := svc.NewThreads(t.Context(), agent, one.Dir, fmt.Sprintf("s-%s-%v", slug, awaiting), slug, q, 0)
			if err != nil || len(news) != 1 || total != 1 {
				t.Errorf("NewThreads(%s, awaiting %v) = %d of %d threads, %v; want 1", slug, awaiting, len(news), total, err)
			}
		}
	}
	// with no asset, the project still keeps only its own threads
	ths, err := svc.Threads(t.Context(), one.Dir, "", service.ThreadQuery{Status: "open", Project: one.Dir})
	if err != nil || len(ths) != 1 || ths[0].Comments[0].Body != "mine" {
		t.Errorf("Threads(project one) = %+v, %v; want only its own thread", ths, err)
	}
}

// An inbox across every project keeps apart the assets that share a slug,
// each named with its project (<handle>:<slug>, -:<slug> for no project)
// so that it can be looked up as named; an asset whose slug no other has
// keeps its bare slug.
func TestInboxOfAllProjectsKeepsSharedSlugsApart(t *testing.T) {
	logtest.Capture(t) // the pictures are no pictures Spiffa reads
	svc, st := newService(t)
	one, two, a1, a2 := twoProjectsWithA(t, svc, st)
	if _, err := svc.Publish(t.Context(), agent, service.NoProjectRef, "a", service.PublishInput{Kind: "image",
		Files: []service.FileInput{{Path: writeFile(t, t.TempDir(), "a.png", "png of none"), Role: "image"}}}); err != nil {
		t.Fatal(err)
	}
	publishImage(t, svc, "solo", one.Dir)
	for _, dir := range []string{one.Dir, two.Dir, "-"} {
		if _, err := svc.NewThread(t.Context(), owner, dir, "a", service.NewThreadInput{Body: "fix"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.AddVerdict(t.Context(), owner, two.Dir, "a", 1, service.VerdictInput{Value: "changes_requested", Body: "redo"}); err != nil {
		t.Fatal(err)
	}
	newThread(t, svc, owner, a1.Handle+":solo", "and this")
	in, err := svc.Inbox(t.Context(), agent, "", "s")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]api.InboxAsset{
		"-:a":            {Asset: "-:a", Threads: 1, New: 1},
		a1.Handle + ":a": {Asset: a1.Handle + ":a", Threads: 1, New: 1},
		a2.Handle + ":a": {Asset: a2.Handle + ":a", Threads: 1, Verdicts: 1, New: 2},
		"solo":           {Asset: "solo", Threads: 1, New: 1},
	}
	got := map[string]api.InboxAsset{}
	for _, a := range in.Awaiting {
		got[a.Asset] = a
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("inbox of all projects = %+v, want %+v", in.Awaiting, want)
	}
	for _, a := range in.Awaiting {
		if ths, err := svc.Threads(t.Context(), "", a.Asset, service.ThreadQuery{AwaitingAgent: true}); err != nil || len(ths) != 1 {
			t.Errorf("Threads(%s) = %d, %v; want its one thread", a.Asset, len(ths), err)
		}
	}
	// a project's inbox names its assets by their bare slugs
	in, err = svc.Inbox(t.Context(), agent, one.Dir, "s2")
	if err != nil || len(in.Awaiting) != 2 || in.Awaiting[0].Asset != "a" || in.Awaiting[1].Asset != "solo" {
		t.Errorf("inbox of one project = %+v, %v", in.Awaiting, err)
	}
}
