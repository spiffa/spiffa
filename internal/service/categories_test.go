package service_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// Entry ids of the category tests.
const (
	idChar06 = "0193a4f0-0000-7000-8000-000000000201"
	idLamp   = "0193a4f0-0000-7000-8000-000000000202"
)

// partWords refuse a category of char-06/head's own.
const partWords = "char-06/head is a part: it shows char-06's category; set it on char-06"

func setCategory(t *testing.T, svc *service.Service, slug, category, folder string) api.CategorySet {
	t.Helper()
	set, err := svc.SetCategory(t.Context(), agent, "", slug, category, folder)
	if err != nil {
		t.Fatalf("setting the category of %s to %q: %v", slug, category, err)
	}
	return set
}

// assetEvents are the asset's events.
func assetEvents(t *testing.T, st *store.Store, slug string) []store.Event {
	t.Helper()
	events, err := st.EventsAfter(t.Context(), 0, store.Scope{AssetID: assetOf(t, st, slug).ID}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return events
}

// categoryEvents are the asset's asset.category events.
func categoryEvents(t *testing.T, st *store.Store, slug string) []store.Event {
	t.Helper()
	return slices.DeleteFunc(assetEvents(t, st, slug), func(e store.Event) bool { return e.Type != "asset.category" })
}

// A set from a worktree writes the category into the worktree's entry, and
// leaves the main folder's file as it was.
func TestSetCategoryWritesCallersCheckout(t *testing.T) {
	svc, st := newService(t)
	r, project := committedAssets(t, svc, entry(idChar06, "char-06", "wip", 0))
	wt := worktree(t, r, "-b", "feat/a")
	syncProject(t, svc, project)
	before := readFile(t, filepath.Join(r.Dir, "assets.json"))
	sub := filepath.Join(wt, "sub") // the caller's working directory
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	set := setCategory(t, svc, "char-06", "characters/heroes", sub)
	if set.Slug != "char-06" || set.Category != "characters/heroes" || set.AssetsFile == nil || set.AssetsFile.Message != updated(wt) {
		t.Fatalf("the set = %+v, write %+v; want %q", set, set.AssetsFile, updated(wt))
	}
	if e, _ := parsed(t, wt).ByID(idChar06); e.Category != "characters/heroes" {
		t.Errorf("the worktree's entry = %+v, want category characters/heroes", e)
	}
	if got := readFile(t, filepath.Join(r.Dir, "assets.json")); got != before {
		t.Errorf("main's assets.json changed:\n%s", got)
	}
	if got := summaryOf(t, svc, project, "char-06").Category; got != "characters/heroes" {
		t.Errorf("the list shows %q, want characters/heroes", got)
	}
	written := slices.DeleteFunc(assetEvents(t, st, "char-06"), func(e store.Event) bool { return e.Type != "assets.written" })
	if len(written) != 1 || !strings.Contains(string(written[0].Payload), `"why":"category"`) || written[0].ActorID != agent.Principal.ID {
		t.Errorf("the assets.written events = %+v, want one of the agent's, why category", written)
	}
	// the same category again writes nothing
	if again := setCategory(t, svc, "char-06", "characters/heroes", wt); again.AssetsFile != nil {
		t.Errorf("the same set again wrote %+v", again.AssetsFile)
	}
	// none takes the member away
	setCategory(t, svc, "char-06", "", wt)
	if e, _ := parsed(t, wt).ByID(idChar06); e.Category != "" {
		t.Errorf("the worktree's entry after a clear = %+v", e)
	}
}

// With no file or no entry in the caller's checkout, a set changes the
// asset only; a part and a category the rule refuses are refused.
func TestSetCategoryNoEntry(t *testing.T) {
	svc, _ := newService(t)
	r, project := assetsProject(t, svc)
	publishModel(t, svc, "char-06", r.Dir, "glTF char")
	publishModel(t, svc, "char-06/head", r.Dir, "glTF head")

	if set := setCategory(t, svc, "char-06", "characters/heroes", r.Dir); set.AssetsFile != nil {
		t.Errorf("a set with no assets.json wrote %+v", set.AssetsFile)
	}
	writeAssets(t, r.Dir, entry(idLamp, "lamp", "wip", 0))
	if set := setCategory(t, svc, "char-06", "characters/people", r.Dir); set.AssetsFile != nil {
		t.Errorf("a set with no entry wrote %+v", set.AssetsFile)
	}
	if e, _ := parsed(t, r.Dir).ByID(idLamp); e.Category != "" {
		t.Errorf("another entry was written: %+v", e)
	}
	if got := summaryOf(t, svc, project, "char-06/head").Category; got != "characters/people" {
		t.Errorf("the part shows %q, want its root's characters/people", got)
	}

	if _, err := svc.SetCategory(t.Context(), agent, "", "char-06/head", "characters/heads", r.Dir); !errors.Is(err, store.ErrInvalid) || err.Error() != partWords {
		t.Errorf("a part's set = %v, want %q", err, partWords)
	}
	if _, err := svc.SetCategory(t.Context(), agent, "", "char-06", "Characters", r.Dir); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("a set of Characters = %v, want ErrInvalid", err)
	}
	if got := summaryOf(t, svc, project, "char-06").Category; got != "characters/people" {
		t.Errorf("after the refusals the list shows %q", got)
	}
}

// A main entry with no category leaves a set from a worktree as it is,
// sync after sync; a main entry that names one gives it to the asset at
// the next sync, once.
func TestMainFileWinsOnlyWhenItNames(t *testing.T) {
	svc, st := newService(t)
	r, project := committedAssets(t, svc, entry(idChar06, "char-06", "wip", 0))
	wt := worktree(t, r, "-b", "feat/a")
	syncProject(t, svc, project)
	setCategory(t, svc, "char-06", "environment/props", wt)
	for range 2 {
		syncProject(t, svc, project)
		if got := summaryOf(t, svc, project, "char-06").Category; got != "environment/props" {
			t.Fatalf("after a sync the list shows %q, want the set's environment/props", got)
		}
	}

	named := entry(idChar06, "char-06", "wip", 0)
	named.Category = "environment/trees"
	writeAssets(t, r.Dir, named)
	for range 2 {
		syncProject(t, svc, project)
		if got := summaryOf(t, svc, project, "char-06").Category; got != "environment/trees" {
			t.Fatalf("after a sync the list shows %q, want main's environment/trees", got)
		}
	}
	fromFile := slices.DeleteFunc(categoryEvents(t, st, "char-06"), func(e store.Event) bool { return e.ActorID != "" })
	if len(fromFile) != 1 {
		t.Errorf("the file's asset.category events = %+v, want one", fromFile)
	}

	// a set from the branch, written there, keeps main's, answers it as
	// the list shows it, and its words say why; again, with nothing to
	// write, the same
	set := setCategory(t, svc, "char-06", "characters/heroes", wt)
	if set.Category != "environment/trees" {
		t.Errorf("a set from the branch answers %q, want main's environment/trees", set.Category)
	}
	want := "Category of char-06: environment/trees\n" +
		"main's assets.json entry names environment/trees: it wins over characters/heroes until your branch merges\n" + updated(wt)
	if got := service.CategoryWords(set, "characters/heroes"); got != want {
		t.Errorf("the set's words =\n%s\nwant\n%s", got, want)
	}
	if e, _ := parsed(t, wt).ByID(idChar06); e.Category != "characters/heroes" {
		t.Errorf("the branch's entry = %+v, want characters/heroes", e)
	}
	if again := setCategory(t, svc, "char-06", "characters/heroes", wt); again.Category != "environment/trees" || again.AssetsFile != nil {
		t.Errorf("the set again = %+v, write %+v; want main's environment/trees and no write", again, again.AssetsFile)
	}
	glb := writeFile(t, t.TempDir(), "m.glb", "glTF m")
	v := publish(t, svc, agent, "char-06", service.PublishInput{Kind: "model", Folder: wt, Files: []service.FileInput{{Path: glb, Role: "model"}},
		Category: "characters/heroes"})
	if v.CategoryWrite != nil {
		t.Errorf("a publish with the branch entry's category wrote %+v", v.CategoryWrite)
	}
	if got := summaryOf(t, svc, project, "char-06").Category; got != "environment/trees" {
		t.Errorf("after the sets and the publish the list shows %q, want main's environment/trees", got)
	}
	if got := service.CategoryWords(api.CategorySet{Slug: "char-06", Category: "characters/heroes"}, "characters/heroes"); got != "Category of char-06: characters/heroes" {
		t.Errorf("the words of a set that holds = %q", got)
	}
}

// An approval that adds an entry, or writes one, writes the asset's
// category into it.
func TestAcceptWritesCategory(t *testing.T) {
	svc, _ := newService(t)
	r, project := committedAssets(t, svc, entry(idLamp, "lamp", "wip", 0))
	syncProject(t, svc, project)
	publishModel(t, svc, "char-06", r.Dir, "glTF char")
	publishModel(t, svc, "lamp", r.Dir, "glTF lamp")
	setCategory(t, svc, "char-06", "characters/heroes", "")
	setCategory(t, svc, "lamp", "environment/props", "")

	approve(t, svc, "char-06", 1)
	approve(t, svc, "lamp", 1)
	f := seen(t, svc, project) // held for a branch: main is never written
	if e, ok := f.ByName("char-06"); !ok || e.Category != "characters/heroes" || e.Status != "accepted" {
		t.Errorf("char-06's new entry = %+v (%t), want accepted in characters/heroes", e, ok)
	}
	if e, _ := f.ByID(idLamp); e.Category != "environment/props" || e.Status != "accepted" {
		t.Errorf("lamp's entry = %+v, want accepted in environment/props", e)
	}
}

// The first fill writes each asset's category into its entry.
func TestInitWritesCategories(t *testing.T) {
	svc, _ := newService(t)
	r, project := assetsProject(t, svc)
	publishModel(t, svc, "char-06", r.Dir, "glTF char")
	publishModel(t, svc, "lamp", r.Dir, "glTF lamp")
	setCategory(t, svc, "char-06", "characters/heroes", r.Dir)

	if _, err := svc.InitAssetsFile(t.Context(), owner, r.Dir, nil); err != nil {
		t.Fatal(err)
	}
	f := seen(t, svc, project) // held for a branch: main is never written
	if e, _ := f.ByName("char-06"); e.Category != "characters/heroes" {
		t.Errorf("char-06's entry = %+v, want characters/heroes", e)
	}
	if e, ok := f.ByName("lamp"); !ok || e.Category != "" {
		t.Errorf("lamp's entry = %+v (%t), want no category", e, ok)
	}
}

// A publish with a category sets it, and writes it into the entry of the
// checkout it is published from; a category the rule refuses, or one of a
// part's own, refuses the publish, which makes no version.
func TestPublishCategory(t *testing.T) {
	svc, st := newService(t)
	r, project := committedAssets(t, svc, entry(idLamp, "lamp", "wip", 0))
	wt := worktree(t, r, "-b", "feat/a")
	syncProject(t, svc, project)
	glb := writeFile(t, t.TempDir(), "m.glb", "glTF m")
	files := []service.FileInput{{Path: glb, Role: "model"}}

	v := publish(t, svc, agent, "char-06", service.PublishInput{Kind: "model", Folder: r.Dir, Files: files, Category: "characters/heroes"})
	if v.CategoryWrite != nil {
		t.Errorf("a publish of an asset with no entry wrote %+v", v.CategoryWrite)
	}
	if got := summaryOf(t, svc, project, "char-06").Category; got != "characters/heroes" {
		t.Errorf("the list shows %q, want characters/heroes", got)
	}
	v = publish(t, svc, agent, "lamp", service.PublishInput{Kind: "model", Folder: wt, Files: files, Category: "environment/props"})
	if v.CategoryWrite == nil || v.CategoryWrite.Message != updated(wt) {
		t.Errorf("the publish's write = %+v, want %q", v.CategoryWrite, updated(wt))
	}
	if e, _ := parsed(t, wt).ByID(idLamp); e.Category != "environment/props" {
		t.Errorf("the worktree's entry = %+v", e)
	}

	if _, err := svc.Publish(t.Context(), agent, "", "old-lamp", service.PublishInput{Kind: "model", Folder: r.Dir, Files: files,
		Category: "Lamps"}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("a publish in Lamps = %v, want ErrInvalid", err)
	}
	if _, err := st.AssetBySlug(t.Context(), "", "old-lamp"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the refused publish made old-lamp: %v", err)
	}
	if _, err := svc.Publish(t.Context(), agent, "", "char-06/head", service.PublishInput{Kind: "model", Folder: r.Dir, Files: files,
		Category: "characters/heads"}); !errors.Is(err, store.ErrInvalid) || err.Error() != partWords {
		t.Errorf("a part's publish with a category = %v, want %q", err, partWords)
	}
	if _, err := st.AssetBySlug(t.Context(), "", "char-06/head"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the refused publish made char-06/head: %v", err)
	}

	_, plan, _ := planRepo(t)
	registerText := service.PublishInput{Git: &service.GitTextInput{Path: plan}, Category: "docs/plans"}
	publish(t, svc, agent, "plan", registerText)
	if d, err := svc.GetAsset(t.Context(), "", "plan"); err != nil || d.Category != "docs/plans" {
		t.Errorf("the text in git = %+v, %v; want category docs/plans", d.AssetSummary, err)
	}
}

// The list keeps the assets in a category and those under it, parts by
// their root's.
func TestListAssetsCategory(t *testing.T) {
	svc, _ := newService(t)
	r, project := assetsProject(t, svc)
	for _, slug := range []string{"char-06", "char-06/head", "lamp"} {
		publishModel(t, svc, slug, r.Dir, "glTF "+slug)
	}
	setCategory(t, svc, "char-06", "characters/heroes", "")
	setCategory(t, svc, "lamp", "environment/props", "")

	list, err := svc.ListAssets(t.Context(), service.AssetQuery{Project: r.Dir, Category: "characters"})
	if err != nil {
		t.Fatal(err)
	}
	var slugs []string
	for _, a := range list {
		slugs = append(slugs, a.Slug+" "+a.Category)
	}
	slices.Sort(slugs)
	if want := []string{"char-06 characters/heroes", "char-06/head characters/heroes"}; !slices.Equal(slugs, want) {
		t.Errorf("the list in characters = %q, want %q (project %s)", slugs, want, project)
	}
}

// An asset's entry carries its category to the API.
func TestEntryCategoryInDetail(t *testing.T) {
	svc, _ := newService(t)
	named := entry(idChar06, "char-06", "wip", 0)
	named.Category = "characters/heroes"
	_, project := committedAssets(t, svc, named)
	syncProject(t, svc, project)
	d, err := svc.GetAsset(t.Context(), "", "char-06")
	if err != nil {
		t.Fatal(err)
	}
	if d.Category != "characters/heroes" || d.Entry == nil || d.Entry.Category != "characters/heroes" {
		t.Errorf("the asset = %q, entry %+v; want characters/heroes in both", d.Category, d.Entry)
	}
}
