package service_test

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/assetsfile"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// seen is the project's assets.json in its main checkout as Spiffa sees it:
// the file on disk with the held changes laid on it.
func seen(t *testing.T, svc *service.Service, project string) *assetsfile.File {
	t.Helper()
	_, f, err := service.MainFile(svc, t.Context(), project)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// heldIn checks that the write w was held for a branch in the main
// checkout main, naming the entries.
func heldIn(t *testing.T, w *api.AssetsWrite, main string, names ...string) {
	t.Helper()
	if w == nil || !w.Held || w.Folder != main || w.Error != "" || len(w.Files) != 0 ||
		!strings.HasPrefix(w.Message, "assets.json change held for a branch, since Spiffa never writes the main checkout "+main+": ") ||
		!strings.Contains(w.Message, "spiffa assets pick "+strings.Join(names, " ")) {
		t.Fatalf("the write = %+v, want it held in %s for %v", w, main, names)
	}
}

// pendingOf lists the pending changes of the project of folder.
func pendingOf(t *testing.T, svc *service.Service, folder string) []api.PendingChange {
	t.Helper()
	list, err := svc.PendingChanges(t.Context(), folder)
	if err != nil {
		t.Fatal(err)
	}
	return list.Changes
}

// goneBranch is a project whose committed assets.json has char-06 wip at 0,
// char-06 published from a branch's worktree that is removed since, as
// after a merge, so that an approval would write the main checkout.
func goneBranch(t *testing.T, svc *service.Service) (*gittest.Repo, string) {
	t.Helper()
	r, project := committedAssets(t, svc, entry(idFig06, "char-06", "wip", 0))
	wt := worktree(t, r, "-b", "feat/hero")
	publishModel(t, svc, "char-06", wt, "glTF hero 1")
	publishModel(t, svc, "char-06", wt, "glTF hero 2")
	r.Git("worktree", "remove", "--force", wt)
	syncProject(t, svc, project)
	return r, project
}

// An approval whose branch is gone never writes the main checkout: its
// file stays byte for byte, git sees nothing, and the change waits as
// one pending change, which main's file as Spiffa sees it shows.
func TestApproveWithBranchGoneNeverWritesMain(t *testing.T) {
	svc, _ := newService(t)
	r, project := goneBranch(t, svc)
	mainFile := filepath.Join(r.Dir, "assets.json")
	before := readFile(t, mainFile)

	v := approve(t, svc, "char-06", 1)
	heldIn(t, v.AssetsFile, r.Dir, "char-06")
	if got := readFile(t, mainFile); got != before {
		t.Fatalf("main's assets.json changed:\n%s", got)
	}
	if got := gitOut(t, r.Dir, "status", "--porcelain"); got != "" {
		t.Errorf("git status in main = %q, want clean", got)
	}
	list := pendingOf(t, svc, r.Dir)
	if len(list) != 1 || list[0].EntryID != idFig06 || list[0].Name != "char-06" || !slices.Equal(list[0].Assets, []string{"char-06"}) ||
		list[0].Why != "approval" || list[0].Changes != "status accepted, version 1" || list[0].By != "owner" || list[0].Picked != "" {
		t.Fatalf("the pending changes = %+v", list)
	}
	if e, _ := seen(t, svc, project).ByID(idFig06); e.Status != "accepted" || e.Version != 1 {
		t.Errorf("main's entry as Spiffa sees it = %+v, want accepted v1", e)
	}
	d := getAsset(t, svc, "char-06")
	if d.Pending == nil || d.Pending.Changes != "status accepted, version 1" || d.Entry == nil || d.Entry.Status != "accepted" || d.Entry.Uncommitted {
		t.Errorf("the asset's pending change = %+v, entry %+v", d.Pending, d.Entry)
	}
	if d.Versions[0].Number != 2 || d.Versions[1].EntryVersion != 1 {
		t.Errorf("v1's entry version = %d, want 1", d.Versions[1].EntryVersion)
	}
}

// Newer changes of one entry merge into one pending change, the newest
// values winning, and the event log keeps each.
func TestPendingChangesMergeNewestWins(t *testing.T) {
	svc, st := newService(t)
	r, project := goneBranch(t, svc)
	approve(t, svc, "char-06", 1)
	if _, err := svc.SetCategory(t.Context(), owner, "", "char-06", "characters", r.Dir); err != nil {
		t.Fatal(err)
	}
	approve(t, svc, "char-06", 2)
	if _, err := svc.SetEntryUse(t.Context(), owner, "", "char-06", "marketing"); err != nil {
		t.Fatal(err)
	}

	list := pendingOf(t, svc, r.Dir)
	if len(list) != 1 || !slices.Equal(list[0].Fields, []string{"use", "status", "version", "category"}) || list[0].Why != "use" ||
		list[0].Changes != "use marketing, status accepted, version 2, category characters" {
		t.Fatalf("the pending changes = %+v", list)
	}
	e, _ := seen(t, svc, project).ByID(idFig06)
	if e.Use != "marketing" || e.Status != "accepted" || e.Version != 2 || e.Category != "characters" {
		t.Errorf("main's entry as Spiffa sees it = %+v", e)
	}
	events, err := st.EventsAfter(t.Context(), 0, store.Scope{}, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var whys []string
	for _, ev := range events {
		if ev.Type == "assets.held" {
			var p struct{ Why string }
			if err := json.Unmarshal(ev.Payload, &p); err != nil {
				t.Fatal(err)
			}
			whys = append(whys, p.Why)
		}
	}
	if !slices.Equal(whys, []string{"approval", "category", "approval", "use"}) {
		t.Errorf("the assets.held events = %v", whys)
	}
	// a category set back to main's own drops that field
	if _, err := svc.SetCategory(t.Context(), owner, "", "char-06", "", r.Dir); err != nil {
		t.Fatal(err)
	}
	if list := pendingOf(t, svc, r.Dir); len(list) != 1 || slices.Contains(list[0].Fields, "category") {
		t.Errorf("the pending change after the category went back = %+v", list)
	}
}

// pickInto picks the changes of names into the worktree folder as the
// agent, or fails the test.
func pickInto(t *testing.T, svc *service.Service, folder string, all bool, names ...string) api.PendingPick {
	t.Helper()
	pick, err := svc.PickPending(t.Context(), agent, folder, names, all)
	if err != nil {
		t.Fatalf("picking %v into %s: %v", names, folder, err)
	}
	return pick
}

// A pick writes the change into the agent's worktree, keeping the rest of
// its file, says to commit it, and records who picked it where; picking
// from the main checkout is refused.
func TestPickWritesTheWorktreeAndIsRefusedInMain(t *testing.T) {
	svc, _ := newService(t)
	r, project := goneBranch(t, svc)
	approve(t, svc, "char-06", 2)
	before := readFile(t, filepath.Join(r.Dir, "assets.json"))

	_, err := svc.PickPending(t.Context(), agent, r.Dir, []string{"char-06"}, false)
	if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), r.Dir+" is the project's main checkout") ||
		!strings.Contains(err.Error(), "pick from your own worktree") {
		t.Fatalf("a pick from main: %v, want refused", err)
	}
	wt := worktree(t, r, "-b", "feat/next")
	pick := pickInto(t, svc, wt, false, "char-06")
	if pick.Message != updated(wt) || pick.Folder != wt || len(pick.Picked) != 1 || pick.Picked[0].Name != "char-06" || len(pick.Picked[0].Overwritten) != 0 {
		t.Fatalf("the pick = %+v", pick)
	}
	if e, _ := parsed(t, wt).ByID(idFig06); e.Status != "accepted" || e.Version != 1 {
		t.Errorf("the worktree's entry = %+v, want accepted v1", e)
	}
	if words := service.PickWords(pick); !strings.HasPrefix(words, updated(wt)+"\n  char-06: status accepted, version 1") {
		t.Errorf("the pick's words = %q", words)
	}
	if got := readFile(t, filepath.Join(r.Dir, "assets.json")); got != before {
		t.Errorf("main's assets.json changed:\n%s", got)
	}
	list := pendingOf(t, svc, r.Dir)
	if len(list) != 1 || list[0].Picked == "" || list[0].PickedBy != "claude-code" || list[0].PickedFolder != wt {
		t.Fatalf("the change after the pick = %+v, want it picked into %s", list, wt)
	}
	if words := service.PendingLine(list[0]); !strings.Contains(words, "picked into "+wt+" by claude-code, waiting for its merge") {
		t.Errorf("the picked change's line = %q", words)
	}
	// still laid on main's file until the merge, so the next approval counts on
	if e, _ := seen(t, svc, project).ByID(idFig06); e.Version != 1 {
		t.Errorf("main's entry as Spiffa sees it after the pick = %+v, want v1", e)
	}
	if _, err := svc.PickPending(t.Context(), agent, wt, []string{"char-06"}, false); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("picking it again: %v, want nothing pending", err)
	}
	if _, err := svc.PickPending(t.Context(), agent, wt, nil, true); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("picking all with none pending: %v, want ErrNotFound", err)
	}
}

// In a bare project the main checkout is the worktree on the default
// branch, not the one git lists first: an approval of a version from the
// agent's feature worktree writes that worktree, and one from the
// default-branch worktree is held and never written there.
func TestBareProjectMainIsTheDefaultBranchWorktree(t *testing.T) {
	svc, _ := newService(t)
	r := gittest.New(t)
	r.Commit("assets.json", string(assetsfile.New("", []assetsfile.Entry{entry(idFig06, "char-06", "wip", 0), entry(idHero07, "hero-07", "wip", 0)})), "assets")
	bare := filepath.Join(t.TempDir(), "atlas.git")
	r.Git("clone", "-q", "--bare", r.Dir, bare)
	dir := resolvedTempDir(t)
	feature, main := filepath.Join(dir, "a-feature"), filepath.Join(dir, "b-main")
	r.Git("-C", bare, "worktree", "add", "-q", "-b", "feature", feature)
	r.Git("-C", bare, "worktree", "add", "-q", main, "main")
	p, err := svc.AddProject(t.Context(), agent, feature)
	if err != nil {
		t.Fatal(err)
	}
	if p.Main != main {
		t.Errorf("the project's main = %s, want the default branch's worktree %s", p.Main, main)
	}
	syncProject(t, svc, p.ID)
	publishModel(t, svc, "char-06", feature, "glTF a")
	publishModel(t, svc, "hero-07", main, "glTF b")
	syncProject(t, svc, p.ID)
	if v := approve(t, svc, "char-06", 1); v.AssetsFile == nil || v.AssetsFile.Held || v.AssetsFile.Folder != feature {
		t.Errorf("the approval from the feature worktree = %+v, want written there", v.AssetsFile)
	}
	before := readFile(t, filepath.Join(main, "assets.json"))
	if v := approve(t, svc, "hero-07", 1); v.AssetsFile == nil || !v.AssetsFile.Held {
		t.Errorf("the approval from the default branch's worktree = %+v, want held", v.AssetsFile)
	}
	if got := readFile(t, filepath.Join(main, "assets.json")); got != before {
		t.Errorf("the default branch's worktree's assets.json was written:\n%s", gitOut(t, main, "diff"))
	}
}

// A change held for a bare project's default-branch worktree and picked
// into a feature worktree that git lists first stays pending: the sync
// settles it against the default branch's file, and the asset's entry is
// that file's.
func TestBarePickedChangeStaysPendingUntilTheDefaultBranchHasIt(t *testing.T) {
	svc, _ := newService(t)
	r := gittest.New(t)
	r.Commit("assets.json", string(assetsfile.New("", []assetsfile.Entry{entry(idFig06, "char-06", "wip", 0), entry(idHero07, "hero-07", "wip", 0)})), "assets")
	bare := filepath.Join(t.TempDir(), "atlas.git")
	r.Git("clone", "-q", "--bare", r.Dir, bare)
	dir := resolvedTempDir(t)
	feature, main := filepath.Join(dir, "a-feature"), filepath.Join(dir, "b-main")
	r.Git("-C", bare, "worktree", "add", "-q", "-b", "feature", feature)
	r.Git("-C", bare, "worktree", "add", "-q", main, "main")
	p, err := svc.AddProject(t.Context(), agent, feature)
	if err != nil {
		t.Fatal(err)
	}
	syncProject(t, svc, p.ID)
	publishModel(t, svc, "hero-07", main, "glTF b")
	syncProject(t, svc, p.ID)
	if v := approve(t, svc, "hero-07", 1); v.AssetsFile == nil || !v.AssetsFile.Held {
		t.Fatalf("approval = %+v, want held", v.AssetsFile)
	}
	if list := pendingOf(t, svc, feature); len(list) != 1 {
		t.Fatalf("pending before the pick = %+v", list)
	}
	pickInto(t, svc, feature, false, "hero-07")
	syncProject(t, svc, p.ID)
	if list := pendingOf(t, svc, feature); len(list) != 1 {
		t.Errorf("after the pick into the feature worktree and a sync: pending = %+v; want it still pending", list)
	}
	d := getAsset(t, svc, "hero-07")
	if d.Entry == nil || d.Entry.Folder != main {
		t.Errorf("the entry = %+v, want the default branch's worktree %s", d.Entry, main)
	}
}

// A pick over a field the branch changed itself applies the pending
// value, newest wins, and names what it overwrote.
func TestPickOverwritesTheBranchesOwnChangeAndSaysSo(t *testing.T) {
	svc, _ := newService(t)
	r, project := goneBranch(t, svc)
	if _, err := svc.SetCategory(t.Context(), owner, "", "char-06", "characters", r.Dir); err != nil {
		t.Fatal(err)
	}
	wt := r.Checkout(worktree(t, r, "-b", "feat/props"))
	branch := entry(idFig06, "char-06", "wip", 0)
	branch.Category = "props"
	wt.Commit("assets.json", string(assetsfile.New("", []assetsfile.Entry{branch})), "char-06 is a prop")
	syncProject(t, svc, project)

	pick := pickInto(t, svc, wt.Dir, false, "char-06")
	if len(pick.Picked) != 1 || !slices.Equal(pick.Picked[0].Overwritten, []string{"category props → characters"}) {
		t.Fatalf("the pick = %+v, want the branch's category named", pick)
	}
	if e, _ := parsed(t, wt.Dir).ByID(idFig06); e.Category != "characters" {
		t.Errorf("the worktree's entry = %+v, want characters", e)
	}
	if words := service.PickWords(pick); !strings.Contains(words, "overwrote category props → characters (the branch's own change)") {
		t.Errorf("the words = %q", words)
	}
}

// Once the picked change's commit reaches main the pending change is done;
// one main's file has already, edited by hand, is dropped at the next sync.
func TestPendingIsDoneWhenMainHasIt(t *testing.T) {
	svc, _ := newService(t)
	r, project := goneBranch(t, svc)
	approve(t, svc, "char-06", 1)
	wt := r.Checkout(worktree(t, r, "-b", "feat/next"))
	pickInto(t, svc, wt.Dir, true)
	wt.Git("commit", "-q", "-am", "char-06 accepted")
	r.Git("merge", "-q", "--ff-only", "feat/next")
	syncProject(t, svc, project)
	if list := pendingOf(t, svc, r.Dir); len(list) != 0 {
		t.Fatalf("the pending changes after the merge = %+v, want none", list)
	}
	if e, _ := seen(t, svc, project).ByID(idFig06); e.Status != "accepted" || e.Version != 1 {
		t.Errorf("main's entry = %+v, want accepted v1", e)
	}

	approve(t, svc, "char-06", 2)
	if list := pendingOf(t, svc, r.Dir); len(list) != 1 || list[0].Changes != "version 2" {
		t.Fatalf("the pending changes = %+v, want version 2", list)
	}
	r.Commit("assets.json", string(assetsfile.New("", []assetsfile.Entry{entry(idFig06, "char-06", "accepted", 2)})), "by hand")
	syncProject(t, svc, project)
	if list := pendingOf(t, svc, r.Dir); len(list) != 0 {
		t.Errorf("the pending changes after the same edit by hand = %+v, want none", list)
	}
}

// A picked change whose worktree is removed before main has it is pending
// again.
func TestPickedChangeIsPendingAgainWhenItsWorktreeIsGone(t *testing.T) {
	svc, _ := newService(t)
	r, project := goneBranch(t, svc)
	approve(t, svc, "char-06", 1)
	wt := worktree(t, r, "-b", "feat/next")
	pickInto(t, svc, wt, false, "char-06")
	r.Git("worktree", "remove", "--force", wt)
	syncProject(t, svc, project)
	if list := pendingOf(t, svc, r.Dir); len(list) != 1 || list[0].Picked != "" || list[0].PickedFolder != "" {
		t.Errorf("the change after its worktree went = %+v, want it pending", list)
	}
}

// A category set from the main checkout is held too, and so is a decision
// written there.
func TestCategoryAndDecisionInMainAreHeld(t *testing.T) {
	svc, _ := newService(t)
	r, project := committedAssets(t, svc, entry(idFig06, "char-06", "wip", 0))
	publishModel(t, svc, "char-06", r.Dir, "glTF hero")
	syncProject(t, svc, project)
	before := readFile(t, filepath.Join(r.Dir, "assets.json"))

	set, err := svc.SetCategory(t.Context(), agent, "", "char-06", "characters", r.Dir)
	if err != nil || set.Category != "characters" {
		t.Fatalf("SetCategory = %+v, %v", set, err)
	}
	heldIn(t, set.AssetsFile, r.Dir, "char-06")
	th := askDecision(t, svc, "char-06", "the brim")
	d := writeDecision(t, svc, service.DecisionInput{Asset: "char-06", Text: "Brim 4 cm", From: []string{th.ID}})
	heldIn(t, &d.Write, r.Dir, "char-06")
	if got := readFile(t, filepath.Join(r.Dir, "assets.json")); got != before {
		t.Fatalf("main's assets.json changed:\n%s", got)
	}
	list := pendingOf(t, svc, r.Dir)
	if len(list) != 1 || list[0].Changes != "category characters, decisions (1)" || list[0].Why != "decision" {
		t.Errorf("the pending changes = %+v", list)
	}
	log, err := svc.Decisions(t.Context(), "", "char-06")
	if err != nil || len(log.Decisions) != 1 || log.Decisions[0].Text != "Brim 4 cm" {
		t.Errorf("Decisions = %+v, %v; want the held one", log, err)
	}
}

// The first fill into the main checkout is held, an entry a change, and a
// pick of all into a worktree with no file writes a new one.
func TestFirstFillInMainIsHeldAndPickedIntoANewFile(t *testing.T) {
	svc, _ := newService(t)
	r, project := assetsProject(t, svc)
	publishModel(t, svc, "char-06", r.Dir, "glTF hero")
	publishModel(t, svc, "char-07", r.Dir, "glTF hero 7")
	wt := worktree(t, r, "-b", "chore/assets")

	w, err := svc.InitAssetsFile(t.Context(), owner, r.Dir, nil)
	if err != nil || !w.Held || !strings.Contains(w.Message, "spiffa assets pick --all") {
		t.Fatalf("the first fill = %+v, %v; want it held", w, err)
	}
	if hasFile(filepath.Join(r.Dir, "assets.json")) {
		t.Fatal("the first fill wrote main's assets.json")
	}
	if list := pendingOf(t, svc, r.Dir); len(list) != 2 || list[0].Why != "init" || !strings.HasPrefix(list[0].Changes, "new entry: model, use game, wip v0") {
		t.Fatalf("the pending changes = %+v", list)
	}
	if _, err := svc.InitAssetsFile(t.Context(), owner, r.Dir, nil); !errors.Is(err, store.ErrConflict) {
		t.Errorf("a second fill while the first is held: %v, want a conflict", err)
	}
	if got := summaryOf(t, svc, project, "char-06"); got.NotInFile || got.EntryName != "char-06" {
		t.Errorf("char-06 in the list = %+v, want it in the file as Spiffa sees it", got)
	}

	pick := pickInto(t, svc, wt, true)
	if len(pick.Picked) != 2 {
		t.Fatalf("the pick = %+v", pick)
	}
	f := parsed(t, wt)
	if len(f.Assets) != 2 || f.ReferencePath != assetsfile.DefaultReferencePath {
		t.Errorf("the worktree's new file = %+v", f)
	}
}

// A picture marked as a reference in the main checkout is held with its
// entry, never saved there, and the pick writes both into the worktree.
func TestReferenceInMainIsHeldWithItsPicture(t *testing.T) {
	svc, _ := newService(t)
	r, project := committedAssets(t, svc, entry(idFig06, "char-06", "wip", 0))
	publishModel(t, svc, "char-06", r.Dir, "glTF hero")
	syncProject(t, svc, project)
	pic := writeFile(t, t.TempDir(), "hat.png", "png of the hat")
	th, err := svc.NewThread(t.Context(), owner, "", "char-06", service.NewThreadInput{Body: "like this",
		Attachments: []service.AttachmentInput{service.PathAttachment(pic, "", "")}})
	if err != nil {
		t.Fatal(err)
	}
	hash := th.Comments[0].Attachments[0].Hash

	m := mark(t, svc, th.ID, hash)
	heldIn(t, &m.Write, r.Dir, "char-06-ref-1")
	if hasFile(filepath.Join(r.Dir, refPath)) || hasFile(filepath.Join(r.Dir, "assets", "reference")) {
		t.Fatal("the mark saved into the main checkout")
	}
	if got := gitOut(t, r.Dir, "status", "--porcelain"); got != "" {
		t.Errorf("git status in main = %q, want clean", got)
	}
	list := pendingOf(t, svc, r.Dir)
	if len(list) != 1 || list[0].Picture != refPath || list[0].Why != "reference" {
		t.Fatalf("the pending changes = %+v", list)
	}
	wt := worktree(t, r, "-b", "feat/ref")
	pick := pickInto(t, svc, wt, false, "char-06-ref-1")
	if want := "assets.json and " + refPath + " updated in " + wt + ": commit them with your work"; pick.Message != want {
		t.Errorf("the pick's message = %q, want %q", pick.Message, want)
	}
	if got := readFile(t, filepath.Join(wt, refPath)); got != "png of the hat" {
		t.Errorf("the picture in the worktree = %q", got)
	}
	if e, ok := parsed(t, wt).ByName("char-06-ref-1"); !ok || e.Use != "reference" || !slices.Equal(e.Files, []string{refPath}) {
		t.Errorf("the worktree's entry = %+v (%t)", e, ok)
	}
}

// Unmarking a reference whose held add was never picked cancels it.
func TestUnmarkCancelsAnUnpickedHeldReference(t *testing.T) {
	svc, _ := newService(t)
	r, project := committedAssets(t, svc, entry(idFig06, "char-06", "wip", 0))
	publishModel(t, svc, "char-06", r.Dir, "glTF hero")
	syncProject(t, svc, project)
	pic := writeFile(t, t.TempDir(), "hat.png", "png of the hat")
	th, err := svc.NewThread(t.Context(), owner, "", "char-06", service.NewThreadInput{Body: "like this",
		Attachments: []service.AttachmentInput{service.PathAttachment(pic, "", "")}})
	if err != nil {
		t.Fatal(err)
	}
	hash := th.Comments[0].Attachments[0].Hash
	mark(t, svc, th.ID, hash)
	if _, err := svc.UnmarkReference(t.Context(), owner, th.ID, hash); err != nil {
		t.Fatal(err)
	}
	if list := pendingOf(t, svc, r.Dir); len(list) != 0 {
		t.Errorf("the pending changes after the unmark = %+v, want none", list)
	}
}

// dirtyMain is a project whose main checkout's assets.json has char-06
// accepted at 1 and char-07 added, uncommitted, over HEAD's char-06 wip.
func dirtyMain(t *testing.T, svc *service.Service) (*gittest.Repo, string, string) {
	t.Helper()
	r, project := committedAssets(t, svc, entry(idFig06, "char-06", "wip", 0))
	head := readFile(t, filepath.Join(r.Dir, "assets.json"))
	writeAssets(t, r.Dir, entry(idFig06, "char-06", "accepted", 1), entry(idHero07, "char-07", "wip", 0))
	syncProject(t, svc, project)
	return r, project, head
}

// checkAdopted checks that main's file is HEAD's again, and that the two
// differences wait as pending changes main's view still shows.
func checkAdopted(t *testing.T, svc *service.Service, r *gittest.Repo, project, head string) {
	t.Helper()
	if got := readFile(t, filepath.Join(r.Dir, "assets.json")); got != head {
		t.Errorf("main's assets.json after the adopt =\n%s\nwant HEAD's", got)
	}
	list := pendingOf(t, svc, r.Dir)
	if len(list) != 2 || list[0].Why != "adopt" || list[0].Name != "char-06" || list[0].Changes != "status accepted, version 1" ||
		list[1].Name != "char-07" || !strings.HasPrefix(list[1].Changes, "new entry") {
		t.Errorf("the pending changes = %+v", list)
	}
	f := seen(t, svc, project)
	if e, _ := f.ByID(idFig06); e.Status != "accepted" || e.Version != 1 {
		t.Errorf("char-06 as Spiffa sees it = %+v", e)
	}
	if _, ok := f.ByID(idHero07); !ok {
		t.Error("char-07 is gone from main's view")
	}
}

// The owner adopts main's uncommitted differences at once.
func TestOwnerAdoptsADirtyMainAtOnce(t *testing.T) {
	svc, _ := newService(t)
	r, project, head := dirtyMain(t, svc)
	if _, err := svc.AdoptAssets(t.Context(), agent, r.Dir); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("an agent adopting at once: %v, want forbidden", err)
	}
	res, err := svc.AdoptAssets(t.Context(), owner, r.Dir)
	if err != nil || !slices.Equal(res.Held, []string{"char-06", "char-07"}) || res.Folder != r.Dir {
		t.Fatalf("AdoptAssets = %+v, %v", res, err)
	}
	checkAdopted(t, svc, r, project, head)
	if _, err := svc.AdoptAssets(t.Context(), owner, r.Dir); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("adopting a clean main: %v, want nothing to adopt", err)
	}
}

// An agent's adopt is a request the owner allows.
func TestAgentAdoptIsARequestTheOwnerAllows(t *testing.T) {
	svc, _ := newService(t)
	r, project, head := dirtyMain(t, svc)
	req, err := svc.Ask(t.Context(), agent, "", service.RequestInput{Kind: "adopt", Folder: r.Dir, Reason: "main is dirty"})
	if err != nil || req.Kind != "adopt" || req.Adopt == nil || !slices.Equal(req.Adopt.Entries, []string{"char-06", "char-07"}) ||
		req.What != "hold the uncommitted assets.json changes of "+r.Dir+" for a branch, and restore its file" {
		t.Fatalf("the request = %+v, %v", req, err)
	}
	if got := readFile(t, filepath.Join(r.Dir, "assets.json")); got == head {
		t.Fatal("asking restored the file")
	}
	allowed, err := svc.Allow(t.Context(), owner, req.ID)
	if err != nil || allowed.Status != "allowed" {
		t.Fatalf("Allow = %+v, %v", allowed, err)
	}
	checkAdopted(t, svc, r, project, head)
}

// Adopt refuses a file that is not valid JSON and one with a merge
// conflict, leaving it as it is.
func TestAdoptRefusesConflictsAndBrokenJSON(t *testing.T) {
	t.Run("not JSON", func(t *testing.T) {
		svc, _ := newService(t)
		r, _ := committedAssets(t, svc, entry(idFig06, "char-06", "wip", 0))
		writeFile(t, r.Dir, "assets.json", "{\"schema\": 1,")
		if _, err := svc.AdoptAssets(t.Context(), owner, r.Dir); !errors.Is(err, store.ErrConflict) || !strings.Contains(err.Error(), "not valid JSON") {
			t.Errorf("adopting broken JSON: %v", err)
		}
		if got := readFile(t, filepath.Join(r.Dir, "assets.json")); got != "{\"schema\": 1," {
			t.Errorf("the file = %q", got)
		}
	})
	t.Run("a merge conflict", func(t *testing.T) {
		svc, _ := newService(t)
		r, _ := committedAssets(t, svc, entry(idFig06, "char-06", "wip", 0))
		r.Git("checkout", "-q", "-b", "other")
		r.Commit("assets.json", string(assetsfile.New("", []assetsfile.Entry{entry(idFig06, "char-06", "accepted", 2)})), "other")
		r.Git("checkout", "-q", "main")
		r.Commit("assets.json", string(assetsfile.New("", []assetsfile.Entry{entry(idFig06, "char-06", "accepted", 1)})), "main")
		if out, err := exec.Command("git", "-C", r.Dir, "merge", "-q", "other").CombinedOutput(); err == nil {
			t.Fatalf("the merge did not conflict: %s", out)
		}
		before := readFile(t, filepath.Join(r.Dir, "assets.json"))
		if _, err := svc.AdoptAssets(t.Context(), owner, r.Dir); !errors.Is(err, store.ErrConflict) || !strings.Contains(err.Error(), "merge conflict") {
			t.Errorf("adopting a conflict: %v", err)
		}
		if got := readFile(t, filepath.Join(r.Dir, "assets.json")); got != before {
			t.Error("the conflicted file changed")
		}
	})
}

// A project with no git is its one folder, which is written as before:
// nothing is held.
func TestNoGitProjectIsWrittenAsBefore(t *testing.T) {
	svc, _ := newService(t)
	folder := resolvedTempDir(t)
	writeAssets(t, folder, entry(idFig06, "char-06", "wip", 0))
	if _, err := svc.AddProject(t.Context(), agent, folder); err != nil {
		t.Fatal(err)
	}
	publishModel(t, svc, "char-06", folder, "glTF hero")
	syncProject(t, svc, folder)
	v := approve(t, svc, "char-06", 1)
	if v.AssetsFile == nil || v.AssetsFile.Held || v.AssetsFile.Message != updated(folder) {
		t.Fatalf("the write = %+v, want written", v.AssetsFile)
	}
	if _, err := os.Stat(filepath.Join(folder, "assets.json")); err != nil {
		t.Fatal(err)
	}
}
