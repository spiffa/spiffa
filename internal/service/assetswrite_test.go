package service_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"uuid"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/assetsfile"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/hub"
	"github.com/spiffa/spiffa/internal/service"
)

// committedAssets is a known project whose main branch has an
// assets.json of entries committed.
func committedAssets(t *testing.T, svc *service.Service, entries ...assetsfile.Entry) (*gittest.Repo, string) {
	t.Helper()
	r, project := assetsProject(t, svc)
	r.Commit("assets.json", string(assetsfile.New("", entries)), "assets")
	return r, project
}

// worktree adds a checkout of r in a new folder: on a new branch from main
// with "-b", else on an existing branch.
func worktree(t *testing.T, r *gittest.Repo, args ...string) string {
	t.Helper()
	wt := filepath.Join(resolvedTempDir(t), "wt")
	r.Git(append([]string{"worktree", "add", "-q", wt}, args...)...)
	return wt
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// parsed is the assets.json in folder.
func parsed(t *testing.T, folder string) *assetsfile.File {
	t.Helper()
	f, err := assetsfile.Parse([]byte(readFile(t, filepath.Join(folder, "assets.json"))))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func approve(t *testing.T, svc *service.Service, slug string, n int) api.Verdict {
	t.Helper()
	v, err := svc.AddVerdict(t.Context(), owner, "", slug, n, service.VerdictInput{Value: "approved"})
	if err != nil {
		t.Fatalf("approving %s v%d: %v", slug, n, err)
	}
	return v
}

// updated is the message of a write of assets.json in folder.
func updated(folder string) string {
	return "assets.json updated in " + folder + ": commit it with your work"
}

// The accept writes the entry in the folder the version was published
// from, and no other.
func TestApproveWritesEntryInThePublishFolder(t *testing.T) {
	svc, _ := newService(t)
	r, project := committedAssets(t, svc, entry(idFig06, "char-06", "wip", 0))
	wt := worktree(t, r, "-b", "feat/a")
	publishModel(t, svc, "char-06", wt, "glTF hero")
	syncProject(t, svc, project)
	before := readFile(t, filepath.Join(r.Dir, "assets.json"))

	v := approve(t, svc, "char-06", 1)
	if v.AssetsFile == nil || v.AssetsFile.Message != updated(wt) || v.AssetsFile.Error != "" {
		t.Fatalf("the verdict's write = %+v, want %q", v.AssetsFile, updated(wt))
	}
	if got := readFile(t, filepath.Join(r.Dir, "assets.json")); got != before {
		t.Errorf("main's assets.json changed:\n%s", got)
	}
	if e, _ := parsed(t, wt).ByID(idFig06); e.Status != "accepted" || e.Version != 1 {
		t.Errorf("the worktree's entry = %+v, want accepted v1", e)
	}
}

// A publish folder that is gone, or on another branch, is not written:
// another checkout on the branch is, else the main folder.
func TestApproveFallsBackToCheckoutOnBranchThenMain(t *testing.T) {
	cases := []struct {
		name string
		// move changes the checkouts after the publish from wt, and gives
		// the folder that must be written, or "" for the main folder
		move func(r *gittest.Repo, wt string) string
	}{
		{"another checkout on the branch", func(r *gittest.Repo, wt string) string {
			r.Git("worktree", "remove", "--force", wt)
			return worktree(t, r, "feat/a")
		}},
		{"no checkout on the branch", func(r *gittest.Repo, wt string) string {
			r.Git("worktree", "remove", "--force", wt)
			return ""
		}},
		{"the folder switched branch", func(r *gittest.Repo, wt string) string {
			r.Git("-C", wt, "checkout", "-q", "-b", "feat/b")
			return ""
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc, _ := newService(t)
			r, project := committedAssets(t, svc, entry(idFig06, "char-06", "wip", 0))
			wt := worktree(t, r, "-b", "feat/a")
			publishModel(t, svc, "char-06", wt, "glTF hero")
			syncProject(t, svc, project)
			wtBefore := readFile(t, filepath.Join(wt, "assets.json"))
			mainBefore := readFile(t, filepath.Join(r.Dir, "assets.json"))
			want := c.move(r, wt)

			v := approve(t, svc, "char-06", 1)
			if want == "" { // the main checkout: held, never written
				heldIn(t, v.AssetsFile, r.Dir, "char-06")
				if got := readFile(t, filepath.Join(r.Dir, "assets.json")); got != mainBefore {
					t.Errorf("main's assets.json changed:\n%s", got)
				}
				if e, _ := seen(t, svc, project).ByID(idFig06); e.Status != "accepted" {
					t.Errorf("main's entry as Spiffa sees it = %+v, want accepted", e)
				}
				return
			}
			if v.AssetsFile == nil || v.AssetsFile.Message != updated(want) {
				t.Fatalf("the verdict's write = %+v, want %q", v.AssetsFile, updated(want))
			}
			if e, _ := parsed(t, want).ByID(idFig06); e.Status != "accepted" {
				t.Errorf("the entry in %s = %+v, want accepted", want, e)
			}
			if _, err := os.Stat(wt); err == nil && want != wt {
				if got := readFile(t, filepath.Join(wt, "assets.json")); got != wtBefore {
					t.Errorf("the publish folder, on another branch now, was written:\n%s", got)
				}
			}
		})
	}
}

// An accept raises the entry's version by one and maps Spiffa's version to
// it; accepting that version again writes nothing.
func TestApproveRaisesVersionOnceAndMapsSpiffaVersion(t *testing.T) {
	svc, _ := newService(t)
	r, project := committedAssets(t, svc, entry(idFig06, "char-06", "accepted", 4))
	for _, data := range []string{"glTF 1", "glTF 2", "glTF 3"} {
		publishModel(t, svc, "char-06", r.Dir, data)
	}
	syncProject(t, svc, project)

	approve(t, svc, "char-06", 3)
	if e, _ := seen(t, svc, project).ByID(idFig06); e.Status != "accepted" || e.Version != 5 {
		t.Errorf("the entry = %+v, want accepted v5", e)
	}
	d := getAsset(t, svc, "char-06")
	if d.Versions[0].Number != 3 || d.Versions[0].EntryVersion != 5 {
		t.Errorf("v%d's entry version = %d, want v3 at 5", d.Versions[0].Number, d.Versions[0].EntryVersion)
	}

	before := pendingOf(t, svc, r.Dir)
	if v := approve(t, svc, "char-06", 3); v.AssetsFile != nil {
		t.Errorf("approving v3 again wrote %+v", v.AssetsFile)
	}
	if got := pendingOf(t, svc, r.Dir); !reflect.DeepEqual(got, before) {
		t.Errorf("approving v3 again changed the pending changes:\n%+v", got)
	}
	// another version's approval before any merge raises it again
	approve(t, svc, "char-06", 2)
	if e, _ := seen(t, svc, project).ByID(idFig06); e.Version != 6 {
		t.Errorf("the entry after a second approval = %+v, want v6", e)
	}
	if got := readFile(t, filepath.Join(r.Dir, "assets.json")); got != string(assetsfile.New("", []assetsfile.Entry{entry(idFig06, "char-06", "accepted", 4)})) {
		t.Errorf("main's assets.json changed:\n%s", got)
	}
}

// An accepted asset with no entry gets one, its use from the project's
// rules, else game, under a new UUID v7 the asset then carries.
func TestApproveAddsEntryWithUseFromProjectRule(t *testing.T) {
	svc, st := newService(t)
	r, project := committedAssets(t, svc)
	r.Commit("spiffa.json", `{"useRules":[{"match":"char-*","use":"marketing"}]}`, "use rules")
	refresh(t, svc, project)
	allowPending(t, svc)
	publishModel(t, svc, "char-09", r.Dir, "glTF hero 9")
	publishModel(t, svc, "prop-x", r.Dir, "glTF x")
	syncProject(t, svc, project)

	for slug, use := range map[string]string{"char-09": "marketing", "prop-x": "game"} {
		approve(t, svc, slug, 1)
		e, ok := seen(t, svc, project).ByName(slug)
		if !ok || e.Use != use || e.Kind != "model" || e.Status != "accepted" || e.Version != 1 || len(e.Files) != 0 || len(e.Decisions) != 0 {
			t.Errorf("%s's entry = %+v (%t), want an accepted model v1 for %s", slug, e, ok, use)
		}
		if id, err := uuid.Parse(e.ID); err != nil || id[6]>>4 != 7 {
			t.Errorf("%s's id %q is not a UUID v7", slug, e.ID)
		}
		if a := assetOf(t, st, slug); a.EntryID != e.ID {
			t.Errorf("%s carries entry %q, want %s", slug, a.EntryID, e.ID)
		}
	}
}

// An accept keeps the file's newlines, indentation, unknown members and a
// teammate's uncommitted entry, and changes only the entry's status and
// version.
func TestWriteKeepsOthersEditsAndFormatting(t *testing.T) {
	svc, _ := newService(t)
	r, project := assetsProject(t, svc)
	char06 := `{"id": "` + idFig06 + `", "name": "char-06", "kind": "model", "use": "game", "status": "wip", "version": 0, "files": [], "decisions": [], "owner": "teammate"}`
	hero07 := `{"id": "` + idHero07 + `", "name": "char-07", "kind": "model", "use": "game", "status": "wip", "version": 0, "files": [], "decisions": []}`
	file := func(char06 string, more ...string) string {
		return "{\r\n\t\"schema\": 1,\r\n\t\"assets\": [\r\n\t\t" + strings.Join(append([]string{char06}, more...), ",\r\n\t\t") + "\r\n\t]\r\n}"
	}
	r.Commit("assets.json", file(char06), "assets")
	r = r.Checkout(worktree(t, r, "-b", "feat/hero"))
	writeFile(t, r.Dir, "assets.json", file(char06, hero07))
	publishModel(t, svc, "char-06", r.Dir, "glTF hero")
	syncProject(t, svc, project)

	approve(t, svc, "char-06", 1)
	accepted := strings.Replace(strings.Replace(char06, `"status": "wip"`, `"status": "accepted"`, 1), `"version": 0`, `"version": 1`, 1)
	if got, want := readFile(t, filepath.Join(r.Dir, "assets.json")), file(accepted, hero07); got != want {
		t.Errorf("the file =\n%q\nwant\n%q", got, want)
	}
}

// Parts, code reviews and assets of no project are never written.
func TestNeverWritesPartsCodeOrUnknownProjects(t *testing.T) {
	svc, _ := newService(t)
	r, project := committedAssets(t, svc, entry(idFig06, "char-06", "wip", 0))
	publishModel(t, svc, "char-06", r.Dir, "glTF hero")
	publishModel(t, svc, "char-06/head", r.Dir, "glTF head")
	r.Git("checkout", "-q", "-b", "feat")
	r.Commit("b.txt", "b\n", "b")
	r.Git("checkout", "-q", "main")
	code := openCode(t, svc, r.Dir, item("main", "feat"))
	publishImage(t, svc, "loose", "")
	syncProject(t, svc, project)
	before := readFile(t, filepath.Join(r.Dir, "assets.json"))

	for _, slug := range []string{"char-06/head", code.Slug, "loose"} {
		if v := approve(t, svc, slug, 1); v.AssetsFile != nil {
			t.Errorf("approving %s wrote %+v", slug, v.AssetsFile)
		}
	}
	if got := readFile(t, filepath.Join(r.Dir, "assets.json")); got != before {
		t.Errorf("the file changed:\n%s", got)
	}
}

// gitOut is git's output in dir, untrimmed.
func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		t.Fatalf("git %s: %v", strings.Join(args, " "), err)
	}
	return string(out)
}

// An accept changes the file in the working tree only: nothing is staged,
// committed, stashed or switched.
func TestSpiffaNeverRunsGitWrites(t *testing.T) {
	svc, _ := newService(t)
	r, project := committedAssets(t, svc, entry(idFig06, "char-06", "wip", 0))
	r = r.Checkout(worktree(t, r, "-b", "feat/hero"))
	publishModel(t, svc, "char-06", r.Dir, "glTF hero")
	syncProject(t, svc, project)
	state := func() string {
		return gitOut(t, r.Dir, "rev-parse", "HEAD") + gitOut(t, r.Dir, "branch", "--show-current") + gitOut(t, r.Dir, "stash", "list")
	}
	before := state()

	approve(t, svc, "char-06", 1)
	if got := gitOut(t, r.Dir, "status", "--porcelain"); got != " M assets.json\n" {
		t.Errorf("git status = %q, want only assets.json changed", got)
	}
	if got := gitOut(t, r.Dir, "diff", "--cached"); got != "" {
		t.Errorf("staged:\n%s", got)
	}
	if got := state(); got != before {
		t.Errorf("HEAD, branch and stashes = %q, want %q", got, before)
	}
}

// A file that does not read keeps the verdict, which tells why nothing was
// written; the file is left as it was.
func TestUnreadableFileKeepsTheVerdict(t *testing.T) {
	svc, _ := newService(t)
	r, project := committedAssets(t, svc, entry(idFig06, "char-06", "wip", 0))
	publishModel(t, svc, "char-06", r.Dir, "glTF hero")
	syncProject(t, svc, project)
	data := string(assetsfile.New("", []assetsfile.Entry{entry(idFig06, "char-06", "wip", 0)}))
	conflicted := "<<<<<<< HEAD\n" + data + "=======\n" + data + ">>>>>>> feat\n"
	writeFile(t, r.Dir, "assets.json", conflicted)

	v := approve(t, svc, "char-06", 1)
	if v.AssetsFile == nil || !strings.HasPrefix(v.AssetsFile.Error, "assets.json not updated: line ") || v.AssetsFile.Message != v.AssetsFile.Error {
		t.Errorf("the verdict's write = %+v, want the line that does not read", v.AssetsFile)
	}
	reviews, err := svc.Reviews(t.Context(), "", "char-06")
	if err != nil {
		t.Fatal(err)
	}
	if got := reviews[1].Verdicts; len(got) != 1 || got[0].Value != "approved" {
		t.Errorf("v1's verdicts = %+v, want the approval", got)
	}
	if got := readFile(t, filepath.Join(r.Dir, "assets.json")); got != conflicted {
		t.Errorf("the file changed:\n%s", got)
	}
}

// writesFeedback is a service whose agent waits, on a project with char-06
// bound and published from a branch's checkout, which it gives.
func writesFeedback(t *testing.T) (*service.Service, *gittest.Repo) {
	t.Helper()
	svc, st := newService(t)
	h := hub.New(st)
	t.Cleanup(h.Close)
	svc.UseHub(h)
	main, project := committedAssets(t, svc, entry(idFig06, "char-06", "wip", 0))
	r := main.Checkout(worktree(t, main, "-b", "feat/hero"))
	publishModel(t, svc, "char-06", r.Dir, "glTF hero")
	syncProject(t, svc, project)
	wait(t, svc, service.WaitInput{Session: "s"}, false)
	return svc, r
}

// The approval an agent waits for tells it to commit the file.
func TestVerdictFeedbackSaysCommitIt(t *testing.T) {
	svc, r := writesFeedback(t)
	approve(t, svc, "char-06", 1)

	f := wait(t, svc, service.WaitInput{Session: "s"}, true)
	if f.Event.Type != "verdict.added" || f.AssetsFile == nil || f.AssetsFile.Message != updated(r.Dir) {
		t.Fatalf("the feedback = %+v, write %+v, want %q", f, f.AssetsFile, updated(r.Dir))
	}
	if words := service.FeedbackWords("http://spiffa", f); !strings.Contains(words, "\n"+updated(r.Dir)) {
		t.Errorf("the words = %q, want the write's line", words)
	}
}

// Only the owner sets an entry's use; the write is feedback.
func TestSetEntryUseWritesAndIsFeedback(t *testing.T) {
	svc, r := writesFeedback(t)
	if _, err := svc.SetEntryUse(t.Context(), agent, "", "char-06", "marketing"); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("an agent setting the use: %v, want forbidden", err)
	}
	w, err := svc.SetEntryUse(t.Context(), owner, "", "char-06", "marketing")
	if err != nil || w.Message != updated(r.Dir) {
		t.Fatalf("SetEntryUse = %+v, %v, want %q", w, err, updated(r.Dir))
	}
	if e, _ := parsed(t, r.Dir).ByID(idFig06); e.Use != "marketing" {
		t.Errorf("the entry = %+v, want use marketing", e)
	}

	f := wait(t, svc, service.WaitInput{Session: "s"}, true)
	if f.Event.Type != "assets.written" || f.Event.Asset != "char-06" || f.AssetsFile == nil || f.AssetsFile.Message != updated(r.Dir) {
		t.Errorf("the feedback = %+v, write %+v, want assets.written with %q", f, f.AssetsFile, updated(r.Dir))
	}
}

// A version's checkout with no assets.json while another checkout has one
// writes the main folder's file, else the checkout's that has one, and the
// write says where it went and for which folder.
func TestApproveWritesAnotherCheckoutsFileWhenItsHasNone(t *testing.T) {
	t.Run("the main folder's", func(t *testing.T) {
		svc, _ := newService(t)
		r, project := assetsProject(t, svc)
		wt := worktree(t, r, "-b", "feat/old") // cut before the file came
		writeAssets(t, r.Dir, entry(idFig06, "char-06", "wip", 0))
		publishModel(t, svc, "char-06", wt, "glTF hero")
		syncProject(t, svc, project)

		v := approve(t, svc, "char-06", 1)
		heldIn(t, v.AssetsFile, r.Dir, "char-06")
		if v.AssetsFile.Target != wt {
			t.Errorf("the verdict's write = %+v, want it for %s", v.AssetsFile, wt)
		}
		if e, _ := seen(t, svc, project).ByID(idFig06); e.Status != "accepted" || e.Version != 1 {
			t.Errorf("main's entry = %+v, want accepted v1", e)
		}
		if hasFile(filepath.Join(wt, "assets.json")) {
			t.Error("the version's checkout got an assets.json")
		}
	})
	t.Run("a worktree's, with none in main", func(t *testing.T) {
		svc, _ := newService(t)
		r, project := assetsProject(t, svc)
		fill := worktree(t, r, "-b", "chore/assets-json")
		other := filepath.Join(resolvedTempDir(t), "other")
		r.Git("worktree", "add", "-q", "-b", "feat/other", other)
		publishModel(t, svc, "char-06", other, "glTF hero")
		if _, err := svc.InitAssetsFile(t.Context(), owner, fill, nil); err != nil { // the first fill, not merged yet
			t.Fatal(err)
		}
		syncProject(t, svc, project)

		v := approve(t, svc, "char-06", 1)
		want := "assets.json updated in " + fill + ", since " + other + " has none: commit it with your work"
		if v.AssetsFile == nil || v.AssetsFile.Message != want || v.AssetsFile.Target != other {
			t.Fatalf("the verdict's write = %+v, want %q", v.AssetsFile, want)
		}
		if e, _ := parsed(t, fill).ByName("char-06"); e.Status != "accepted" || e.Version != 1 {
			t.Errorf("the fill's entry = %+v, want accepted v1", e)
		}
	})
}

// With no assets.json in any checkout, an approve writes nothing and says
// so.
func TestApproveWithNoFileAnywhereSaysSo(t *testing.T) {
	svc, _ := newService(t)
	r, project := assetsProject(t, svc)
	publishModel(t, svc, "char-06", r.Dir, "glTF hero")
	syncProject(t, svc, project)

	v := approve(t, svc, "char-06", 1)
	want := "no checkout of the project has assets.json: nothing written"
	if v.AssetsFile == nil || v.AssetsFile.Message != want || v.AssetsFile.Error != "" || len(v.AssetsFile.Files) != 0 {
		t.Fatalf("the verdict's write = %+v, want %q", v.AssetsFile, want)
	}
	if hasFile(filepath.Join(r.Dir, "assets.json")) {
		t.Error("the approve made an assets.json")
	}
}

// strippedOnBranch is a project whose first fill, in the main folder,
// named old-chair's entry chair, and a branch checkout whose own file
// lacks that entry, from which old-chair's v2 is published; it gives the
// checkout and the entry's id.
func strippedOnBranch(t *testing.T, svc *service.Service) (string, string) {
	t.Helper()
	r, project := assetsProject(t, svc)
	publishModel(t, svc, "old-chair", r.Dir, "glTF chair")
	if _, err := svc.InitAssetsFile(t.Context(), owner, r.Dir, []string{"old-"}); err != nil {
		t.Fatal(err)
	}
	wt := worktree(t, r, "-b", "feat/chair")
	writeAssets(t, wt)
	publishModel(t, svc, "old-chair", wt, "glTF chair 2")
	syncProject(t, svc, project)
	e, ok := seen(t, svc, project).ByName("chair")
	if !ok {
		t.Fatal("the first fill has no entry chair")
	}
	return wt, e.ID
}

// An entry added to a branch's file for an asset that carries an id takes
// the name the main folder's file gives that id, not the asset's slug.
func TestApproveAddsTheMainFilesNameOnABranch(t *testing.T) {
	svc, _ := newService(t)
	wt, id := strippedOnBranch(t, svc)

	approve(t, svc, "old-chair", 2)
	if e, ok := parsed(t, wt).ByID(id); !ok || e.Name != "chair" || e.Status != "accepted" {
		t.Errorf("the branch's entry = %+v (%t), want chair, accepted", e, ok)
	}
}

// A decline writes nothing to assets.json, is the feedback a waiting agent
// gets, with its reason, and owes the agent nothing: the asset awaits no
// one after it. Nor do its reviews, which list it with the other verdicts.
func TestDeclineWritesNothingAndIsFeedback(t *testing.T) {
	svc, r := writesFeedback(t)
	before := readFile(t, filepath.Join(r.Dir, "assets.json"))
	v, err := svc.AddVerdict(t.Context(), owner, "", "char-06", 1, service.VerdictInput{Value: "declined", Body: "Not this direction"})
	if err != nil || v.Value != "declined" || v.Body != "Not this direction" || v.AssetsFile != nil {
		t.Fatalf("AddVerdict(declined) = %+v, %v; want a decline that wrote nothing", v, err)
	}
	if got := readFile(t, filepath.Join(r.Dir, "assets.json")); got != before {
		t.Errorf("a decline changed assets.json:\n%s", got)
	}

	f := wait(t, svc, service.WaitInput{Session: "s"}, true)
	if f.Event.Type != "verdict.added" || f.Verdict == nil || f.Verdict.Value != "declined" || f.AssetsFile != nil {
		t.Fatalf("the feedback = %+v", f)
	}
	want := "The owner declined char-06 v1: http://spiffa/p/repo/a/char-06/v/1\nNot this direction"
	if words := service.FeedbackWords("http://spiffa", f); words != want {
		t.Errorf("the words = %q, want %q", words, want)
	}
	// it stays news only until seen: nothing is owed
	wait(t, svc, service.WaitInput{Session: "s"}, false)
	d, err := svc.GetAsset(t.Context(), "", "char-06")
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != "declined" || d.Awaiting != 0 || d.AwaitingOwner != 0 || d.Versions[0].Status != "declined" || d.Approved != nil {
		t.Errorf("the asset after a decline = status %s, awaiting %d, awaiting the owner %d, v1 %s, approved %v",
			d.Status, d.Awaiting, d.AwaitingOwner, d.Versions[0].Status, d.Approved)
	}
	reviews, err := svc.Reviews(t.Context(), "", "char-06")
	if err != nil || len(reviews[1].Verdicts) != 1 || reviews[1].Verdicts[0].Value != "declined" {
		t.Errorf("the reviews = %+v, %v; want the decline on v1", reviews, err)
	}
}
