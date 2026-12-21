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
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// initProject is a known project with no assets.json, and the models
// prop-spruce-mature, kit-spruce-mature and char-06 published from its main
// folder, char-06's v1 approved.
func initProject(t *testing.T, svc *service.Service) *gittest.Repo {
	t.Helper()
	r, _ := assetsProject(t, svc)
	for _, slug := range []string{"prop-spruce-mature", "kit-spruce-mature", "char-06"} {
		publishModel(t, svc, slug, r.Dir, "glTF "+slug)
	}
	approve(t, svc, "char-06", 1)
	return r
}

// spruceStrip are the prefixes the tests' fills strip.
var spruceStrip = []string{"prop-", "kit-"}

func planInit(t *testing.T, svc *service.Service, folder string, strip ...string) api.AssetsInitPlan {
	t.Helper()
	plan, err := svc.PlanAssetsInit(t.Context(), folder, strip)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

// The prefixes asked for are stripped and one object's assets merged into
// one entry; an approved asset is accepted at v1, any other wip at v0.
func TestInitPlanStripsPrefixesAndMergesSameObject(t *testing.T) {
	svc, _ := newService(t)
	r := initProject(t, svc)

	plan := planInit(t, svc, r.Dir, spruceStrip...)
	if !reflect.DeepEqual(plan.Strip, spruceStrip) {
		t.Errorf("the plan strips %v, want %v", plan.Strip, spruceStrip)
	}
	spruce := []string{"kit-spruce-mature", "prop-spruce-mature"}
	want := []api.InitEntry{
		{Name: "char-06", Kind: "model", Use: "game", Status: "accepted", Version: 1, From: []string{"char-06"}},
		{Name: "spruce-mature", Kind: "model", Use: "game", Status: "wip", Version: 0, From: spruce},
	}
	if !reflect.DeepEqual(plan.Entries, want) {
		t.Errorf("the entries = %+v, want %+v", plan.Entries, want)
	}
	if want := []api.InitMerge{{Name: "spruce-mature", Slugs: spruce}}; !reflect.DeepEqual(plan.Merges, want) {
		t.Errorf("the merges = %+v, want %+v", plan.Merges, want)
	}
	if plan.Folder != r.Dir || plan.Project != filepath.Join(r.Dir, ".git") || plan.Path != filepath.Join(r.Dir, "assets.json") {
		t.Errorf("the plan is for %q, %q, %q", plan.Folder, plan.Project, plan.Path)
	}
}

// A stripped name that another kind's asset has keeps its full slug.
func TestInitPlanKeepsFullSlugOnKindClash(t *testing.T) {
	svc, _ := newService(t)
	r := initProject(t, svc)
	dir := t.TempDir()
	publish(t, svc, agent, "scene-char-06", service.PublishInput{Kind: "scene", Folder: r.Dir,
		Files: []service.FileInput{{Path: writeFile(t, dir, "scene.json", `{"objects": []}`), Role: "scene"}}})

	plan := planInit(t, svc, r.Dir, "prop-", "kit-", "scene-")
	names := []string{}
	for _, e := range plan.Entries {
		names = append(names, e.Name+" "+e.Kind)
	}
	if want := []string{"char-06 model", "scene-char-06 scene", "spruce-mature model"}; !reflect.DeepEqual(names, want) {
		t.Errorf("the entries = %v, want %v", names, want)
	}
	if want := []api.InitNote{{Slug: "scene-char-06", Why: "char-06 is a model too"}}; !reflect.DeepEqual(plan.Kept, want) {
		t.Errorf("kept = %+v, want %+v", plan.Kept, want)
	}
}

// With no prefix asked for, every name is its slug, and nothing merges; a
// prefix that is no slug's start is refused, and blank ones are dropped.
func TestInitPlanStripsNothingUnlessAsked(t *testing.T) {
	svc, _ := newService(t)
	r := initProject(t, svc)

	plan := planInit(t, svc, r.Dir)
	var names []string
	for _, e := range plan.Entries {
		names = append(names, e.Name)
	}
	if want := []string{"char-06", "kit-spruce-mature", "prop-spruce-mature"}; !reflect.DeepEqual(names, want) || len(plan.Merges) != 0 || len(plan.Strip) != 0 {
		t.Errorf("the entries = %v, merges %v, strip %v; want %v, none, none", names, plan.Merges, plan.Strip, want)
	}
	if plan := planInit(t, svc, r.Dir, " kit- ", ""); !reflect.DeepEqual(plan.Strip, []string{"kit-"}) {
		t.Errorf("the plan strips %q, want [kit-]", plan.Strip)
	}
	_, err := svc.PlanAssetsInit(t.Context(), r.Dir, []string{"Kit/"})
	if want := `strip: "Kit/" is not the start of a slug`; !errors.Is(err, store.ErrInvalid) || err.Error() != want {
		t.Errorf("planning with a bad prefix: %v, want %q", err, want)
	}
}

// Parts, code reviews and test assets are left out, each with why, and
// another project's assets are not the plan's at all.
func TestInitLeavesPartsCodeAndOtherProjectsOut(t *testing.T) {
	svc, _ := newService(t)
	r := initProject(t, svc)
	publishModel(t, svc, "char-06/head", r.Dir, "glTF head")
	draft := writeFile(t, t.TempDir(), "draft.glb", "glTF draft")
	publish(t, svc, agent, "prop-test-bale", service.PublishInput{Kind: "model", Folder: r.Dir, Draft: true,
		Files: []service.FileInput{{Path: draft, Role: "model"}}})
	r.Git("checkout", "-q", "-b", "feat")
	r.Commit("b.txt", "feat\n", "feat")
	r.Git("checkout", "-q", "main")
	code := openCode(t, svc, r.Dir, item("main", "feat"))
	other, _ := assetsProject(t, svc)
	publishModel(t, svc, "prop-barn", other.Dir, "glTF barn")

	plan := planInit(t, svc, r.Dir)
	for _, e := range plan.Entries {
		if e.Name == "barn" || e.Name == "char-06/head" || e.Name == "test-bale" || e.Kind == "code" {
			t.Errorf("the plan has the entry %+v", e)
		}
	}
	want := []api.InitNote{
		{Slug: "char-06/head", Why: "a part, which belongs to its parent's entry"},
		{Slug: "prop-test-bale", Why: "a test asset: it has no version but drafts"},
		{Slug: code.Slug, Why: "a code review"}, // repo/feat
	}
	if code.Slug != "repo/feat" || !reflect.DeepEqual(plan.Left, want) {
		t.Errorf("left out = %+v, want %+v", plan.Left, want)
	}
}

// A folder that has the file already, or that is no checkout of a known
// project, is refused.
func TestInitRefusesWhenFileExists(t *testing.T) {
	svc, _ := newService(t)
	r := initProject(t, svc)
	writeAssets(t, r.Dir)

	_, err := svc.PlanAssetsInit(t.Context(), r.Dir, nil)
	if want := "assets.json is in " + r.Dir + " already: the first fill is only for a project without one"; err == nil || err.Error() != want {
		t.Errorf("planning with the file there: %v, want %q", err, want)
	}
	unknown := gittest.New(t)
	if _, err := svc.PlanAssetsInit(t.Context(), unknown.Dir, nil); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("planning in an unknown project's checkout: %v, want invalid", err)
	}
}

// The file in another checkout of the project refuses the first fill in
// any of them: in a worktree when the main folder has it, and in the main
// folder when a worktree has it, uncommitted.
func TestInitRefusesWhenAnotherCheckoutHasFile(t *testing.T) {
	svc, _ := newService(t)
	r := initProject(t, svc)
	wt := worktree(t, r, "-b", "feat")
	want := func(folder string) string {
		return "assets.json is in " + folder + " already: the first fill is only for a project without one"
	}

	writeAssets(t, r.Dir)
	if _, err := svc.PlanAssetsInit(t.Context(), wt, nil); !errors.Is(err, store.ErrConflict) || err.Error() != want(r.Dir) {
		t.Errorf("planning in the worktree with the file in main: %v, want %q", err, want(r.Dir))
	}
	if err := os.Remove(filepath.Join(r.Dir, "assets.json")); err != nil {
		t.Fatal(err)
	}
	writeAssets(t, wt)
	if _, err := svc.PlanAssetsInit(t.Context(), r.Dir, nil); !errors.Is(err, store.ErrConflict) || err.Error() != want(wt) {
		t.Errorf("planning in main with the file in the worktree: %v, want %q", err, want(wt))
	}
}

// A fill allowed in one checkout, not yet committed, refuses a second ask
// from another checkout. Once no checkout has the file, a new fill clears
// the assets' old entry ids and their versions' entry versions and binds
// them afresh.
func TestInitRefusesSecondFillAndRebindsWhenFileIsGone(t *testing.T) {
	svc, st := newService(t)
	r := initProject(t, svc)
	wt := worktree(t, r, "-b", "feat")
	first, err := svc.Ask(t.Context(), agent, "", service.RequestInput{Kind: "assets", Folder: wt})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Allow(t.Context(), owner, first.ID); err != nil {
		t.Fatal(err)
	}
	hero, _ := st.AssetBySlug(t.Context(), "", "char-06")

	_, err = svc.Ask(t.Context(), agent, "", service.RequestInput{Kind: "assets", Folder: r.Dir})
	if want := "assets.json is in " + wt + " already: the first fill is only for a project without one"; !errors.Is(err, store.ErrConflict) || err.Error() != want {
		t.Errorf("asking for a second fill: %v, want %q", err, want)
	}
	if hasFile(filepath.Join(r.Dir, "assets.json")) {
		t.Error("the second ask wrote assets.json in main")
	}
	if err := os.Remove(filepath.Join(wt, "assets.json")); err != nil {
		t.Fatal(err)
	}
	kit, _ := st.AssetBySlug(t.Context(), "", "kit-spruce-mature")
	kitV1, _ := st.VersionByNumber(t.Context(), kit.ID, 1)
	if err := st.Write(t.Context(), func(tx *store.Tx) error { return tx.SetEntryVersion(kitV1.ID, 5) }); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.InitAssetsFile(t.Context(), owner, r.Dir, nil); err != nil {
		t.Fatalf("a fill once the file is gone: %v", err)
	}
	f := seen(t, svc, filepath.Join(r.Dir, ".git")) // held for a branch: main is never written
	e, _ := f.ByName("char-06")
	if a, _ := st.AssetBySlug(t.Context(), "", "char-06"); a.EntryID == hero.EntryID || a.EntryID != e.ID {
		t.Errorf("char-06 carries %q, was %q; want the new file's %q", a.EntryID, hero.EntryID, e.ID)
	}
	if v, _ := st.VersionByID(t.Context(), kitV1.ID); v.EntryVersion != 0 {
		t.Errorf("kit-spruce-mature v1 maps to %d; want 0, cleared", v.EntryVersion)
	}
	a, _ := st.AssetBySlug(t.Context(), "", "char-06")
	if v, _ := st.VersionByNumber(t.Context(), a.ID, 1); v.EntryVersion != 1 {
		t.Errorf("char-06 v1 maps to %d; want 1", v.EntryVersion)
	}
}

// An agent's init files a request whose input is the dry run, and writes
// nothing.
func TestAgentInitFilesARequest(t *testing.T) {
	svc, st := newService(t)
	r := initProject(t, svc)

	req, err := svc.Ask(t.Context(), agent, "", service.RequestInput{Kind: "assets", Folder: r.Dir, Strip: spruceStrip, Reason: "the first fill"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Kind != "assets" || req.Status != "pending" || req.Assets == nil || !reflect.DeepEqual(*req.Assets, planInit(t, svc, r.Dir, spruceStrip...)) {
		t.Errorf("the request = %+v, want a pending assets request of the dry run", req)
	}
	if req.What != "write assets.json in "+r.Dir {
		t.Errorf("what = %q", req.What)
	}
	stored, err := svc.Requests(t.Context(), "pending")
	if err != nil || len(stored) != 1 {
		t.Fatalf("the pending requests = %+v, %v", stored, err)
	}
	if got, err := st.Request(t.Context(), req.ID); err != nil || got.Target != "assets:"+filepath.Join(r.Dir, ".git") {
		t.Errorf("the target = %q, %v", got.Target, err)
	}
	if hasFile(filepath.Join(r.Dir, "assets.json")) {
		t.Error("the request wrote assets.json")
	}
}

// hasFile tells whether the file at path is there.
func hasFile(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Allowing the request writes the file, binds every asset of an entry to
// its id, and maps the approved version to the entry's v1, with the names
// the request's strip gave; git sees the one new file.
func TestAllowInitWritesFileAndBindsAssets(t *testing.T) {
	svc, st := newService(t)
	r := initProject(t, svc)
	r = r.Checkout(worktree(t, r, "-b", "chore/assets"))
	req, err := svc.Ask(t.Context(), agent, "", service.RequestInput{Kind: "assets", Folder: r.Dir, Strip: spruceStrip})
	if err != nil {
		t.Fatal(err)
	}

	allowed, err := svc.Allow(t.Context(), owner, req.ID)
	if err != nil || allowed.Status != "allowed" {
		t.Fatalf("allowing: %+v, %v", allowed, err)
	}
	data := readFile(t, filepath.Join(r.Dir, "assets.json"))
	if !strings.Contains(data, `"schema": 1`) || !strings.Contains(data, `"referencePath": "assets/reference"`) {
		t.Errorf("the file:\n%s", data)
	}
	f := parsed(t, r.Dir)
	if len(f.Assets) != 2 || len(f.Problems()) > 0 {
		t.Fatalf("the entries = %+v, problems %v", f.Assets, f.Problems())
	}
	for _, e := range f.Assets {
		if u, err := uuid.Parse(e.ID); err != nil || u[6]>>4 != 7 {
			t.Errorf("%s's id %s is no UUID v7", e.Name, e.ID)
		}
	}
	hero, _ := f.ByName("char-06")
	spruce, _ := f.ByName("spruce-mature")
	if hero.Status != "accepted" || hero.Version != 1 || spruce.Status != "wip" || spruce.Version != 0 {
		t.Errorf("char-06 = %+v, spruce-mature = %+v", hero, spruce)
	}
	for slug, id := range map[string]string{"char-06": hero.ID, "kit-spruce-mature": spruce.ID, "prop-spruce-mature": spruce.ID} {
		if a, err := st.AssetBySlug(t.Context(), "", slug); err != nil || a.EntryID != id {
			t.Errorf("%s carries %q, %v; want %s", slug, a.EntryID, err, id)
		}
	}
	a, _ := st.AssetBySlug(t.Context(), "", "char-06")
	if v, err := st.VersionByNumber(t.Context(), a.ID, 1); err != nil || v.EntryVersion != 1 {
		t.Errorf("char-06 v1 maps to %d, %v; want 1", v.EntryVersion, err)
	}
	out, err := exec.Command("git", "-C", r.Dir, "status", "--porcelain", "--untracked-files=all").Output()
	if err != nil || string(out) != "?? assets.json\n" {
		t.Errorf("git status = %q, %v", out, err)
	}
}

// An asset published after the request was filed changes the plan:
// allowing it is refused, and the request stays pending.
func TestAllowInitRefusesChangedPlan(t *testing.T) {
	svc, _ := newService(t)
	r := initProject(t, svc)
	req, err := svc.Ask(t.Context(), agent, "", service.RequestInput{Kind: "assets", Folder: r.Dir})
	if err != nil {
		t.Fatal(err)
	}
	publishModel(t, svc, "char-07", r.Dir, "glTF char-07")

	_, err = svc.Allow(t.Context(), owner, req.ID)
	want := "the project's assets changed since this request was filed: deny it, and the agent can ask again"
	if !errors.Is(err, store.ErrConflict) || err.Error() != want {
		t.Errorf("allowing: %v, want the conflict %q", err, want)
	}
	if list, _ := svc.Requests(t.Context(), "pending"); len(list) != 1 || list[0].ID != req.ID {
		t.Errorf("the pending requests = %+v, want the request still pending", list)
	}
	if hasFile(filepath.Join(r.Dir, "assets.json")) {
		t.Error("the refused request wrote assets.json")
	}
}

// The owner's own init writes at once; an agent's asks.
func TestOwnerInitWritesAtOnce(t *testing.T) {
	svc, _ := newService(t)
	r := initProject(t, svc)
	r = r.Checkout(worktree(t, r, "-b", "chore/assets"))
	if _, err := svc.InitAssetsFile(t.Context(), agent, r.Dir, nil); !errors.Is(err, service.ErrForbidden) {
		t.Errorf("an agent's init: %v, want forbidden", err)
	}
	w, err := svc.InitAssetsFile(t.Context(), owner, r.Dir, spruceStrip)
	if err != nil || w.Message != "assets.json written in "+r.Dir+": commit it with your work" {
		t.Fatalf("the owner's init: %+v, %v", w, err)
	}
	if f := parsed(t, r.Dir); len(f.Assets) != 2 {
		t.Errorf("the entries = %+v", f.Assets)
	}
	// its assets.written is on no asset
	f := api.Feedback{Event: api.Event{Type: "assets.written"}, AssetsFile: &w}
	if got, want := service.FeedbackWords("http://spiffa", f), "The owner wrote the project's first assets.json.\n"+w.Message; got != want {
		t.Errorf("the feedback's words = %q, want %q", got, want)
	}
}
