package service_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/assetsfile"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// Entry ids of the tests.
const (
	idFig06  = "0193a4f0-0000-7000-8000-000000000006"
	idHero07 = "0193a4f0-0000-7000-8000-000000000007"
	idSpruce = "0193a4f0-0000-7000-8000-000000000101"
	idHead   = "0193a4f0-0000-7000-8000-000000000102"
	idCode   = "0193a4f0-0000-7000-8000-000000000103"
)

// entry is a model entry with no files or decisions.
func entry(id, name, status string, version int) assetsfile.Entry {
	return assetsfile.Entry{ID: id, Name: name, Kind: "model", Use: "game", Status: status, Version: version}
}

// writeAssets writes an assets.json of entries into folder.
func writeAssets(t *testing.T, folder string, entries ...assetsfile.Entry) {
	t.Helper()
	writeFile(t, folder, "assets.json", string(assetsfile.New("", entries)))
}

// assetsProject is a repository Spiffa knows as a project, and its id.
func assetsProject(t *testing.T, svc *service.Service) (*gittest.Repo, string) {
	t.Helper()
	r := gittest.New(t)
	if _, err := svc.AddProject(t.Context(), agent, r.Dir); err != nil {
		t.Fatal(err)
	}
	return r, filepath.Join(r.Dir, ".git")
}

func syncProject(t *testing.T, svc *service.Service, project string) {
	t.Helper()
	if err := svc.SyncProject(t.Context(), project); err != nil {
		t.Fatal(err)
	}
}

// publishModel publishes a version of the model slug from folder, its
// model file hero.glb holding data.
func publishModel(t *testing.T, svc *service.Service, slug, folder, data string) api.VersionDetail {
	t.Helper()
	glb := writeFile(t, t.TempDir(), "hero.glb", data)
	return publish(t, svc, agent, slug, service.PublishInput{Kind: "model", Folder: folder, Files: []service.FileInput{{Path: glb, Role: "model"}}})
}

func summaryOf(t *testing.T, svc *service.Service, project, slug string) api.AssetSummary {
	t.Helper()
	list, err := svc.ListAssets(t.Context(), service.AssetQuery{Project: project})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		if a.Slug == slug {
			return a
		}
	}
	t.Fatalf("no %s in the list of %s", slug, project)
	return api.AssetSummary{}
}

// An entry with no Spiffa asset becomes one, with no versions, named by its
// entry.
func TestEntryWithoutAssetAppearsWithNoVersions(t *testing.T) {
	svc, st := newService(t)
	r, project := assetsProject(t, svc)
	writeAssets(t, r.Dir, entry(idSpruce, "spruce-mature", "wip", 0))
	syncProject(t, svc, project)

	got := summaryOf(t, svc, project, "spruce-mature")
	if got.Latest != nil || got.EntryName != "spruce-mature" || got.EntryID != idSpruce || got.Kind != "model" || got.NotInFile {
		t.Errorf("the entry's asset = %+v, want a model with no versions named by its entry, with its id", got)
	}
	a := assetOf(t, st, "spruce-mature")
	if a.EntryID != idSpruce || a.CreatedBy != "" || a.Project != project {
		t.Errorf("the asset = %+v, want entry %s, made by no one, in %s", a, idSpruce, project)
	}
}

// An unbound asset with the entry's name and kind is bound, not doubled.
func TestEntryBindsTheSameSlugAndKind(t *testing.T) {
	svc, st := newService(t)
	r, project := assetsProject(t, svc)
	publishModel(t, svc, "char-06", r.Dir, "glTF hero")
	writeAssets(t, r.Dir, entry(idFig06, "char-06", "wip", 0))
	syncProject(t, svc, project)

	if a := assetOf(t, st, "char-06"); a.EntryID != idFig06 {
		t.Errorf("char-06's entry = %q, want %s", a.EntryID, idFig06)
	}
	list, err := svc.ListAssets(t.Context(), service.AssetQuery{Project: project})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Latest == nil {
		t.Errorf("the list = %+v, want char-06 alone, with its version", list)
	}
}

// A rename in the file keeps the asset's slug and shows the new name.
func TestRenameInFileKeepsBinding(t *testing.T) {
	svc, st := newService(t)
	r, project := assetsProject(t, svc)
	publishModel(t, svc, "char-06", r.Dir, "glTF hero")
	writeAssets(t, r.Dir, entry(idFig06, "char-06", "wip", 0))
	syncProject(t, svc, project)
	writeAssets(t, r.Dir, entry(idFig06, "char-06-final", "wip", 0))
	syncProject(t, svc, project)

	if got := summaryOf(t, svc, project, "char-06"); got.EntryName != "char-06-final" {
		t.Errorf("char-06's entry name = %q, want char-06-final", got.EntryName)
	}
	if _, err := st.AssetBySlug(t.Context(), "", "char-06-final"); err == nil {
		t.Error("the rename made an asset char-06-final")
	}
}

// Parts and code reviews are never bound to an entry.
func TestPartsAndCodeNeverBind(t *testing.T) {
	svc, st := newService(t)
	r, project := assetsProject(t, svc)
	publishModel(t, svc, "char-06", r.Dir, "glTF hero")
	publishModel(t, svc, "char-06/head", r.Dir, "glTF head")
	r.Git("checkout", "-q", "-b", "feat")
	r.Commit("b.txt", "b\n", "b")
	r.Git("checkout", "-q", "main")
	code := openCode(t, svc, r.Dir, item("main", "feat"))
	code06 := entry(idCode, code.Slug, "wip", 0)
	writeAssets(t, r.Dir, entry(idHead, "char-06/head", "wip", 0), code06)
	syncProject(t, svc, project)

	if a := assetOf(t, st, "char-06/head"); a.EntryID != "" {
		t.Errorf("the part got entry %s", a.EntryID)
	}
	if a := assetOf(t, st, code.Slug); a.EntryID != "" {
		t.Errorf("the code review got entry %s", a.EntryID)
	}
}

// An entry the file's own problems reject, a kind outside the file's kinds
// (code among them) or an id that is not a UUID, is never bound: no asset
// is made of it, and the file's problem names it.
func TestEntryTheFileRejectsNeverBinds(t *testing.T) {
	svc, st := newService(t)
	r, project := assetsProject(t, svc)
	code := entry(idCode, "x", "wip", 0)
	code.Kind = "code"
	writeAssets(t, r.Dir, entry(idSpruce, "spruce-mature", "wip", 0), code,
		entry("", "no-id", "wip", 0), entry("char-08", "bad-id", "wip", 0))
	syncProject(t, svc, project)

	for _, slug := range []string{"x", "no-id", "bad-id"} {
		if a, err := st.AssetBySlug(t.Context(), "", slug); err == nil {
			t.Errorf("the rejected entry %s made the asset %+v", slug, a)
		}
	}
	problem := getAsset(t, svc, "spruce-mature").FileProblem
	for _, want := range []string{`x: kind "code"`, "no-id: id is not a UUID", "bad-id: id is not a UUID"} {
		if !strings.Contains(problem, want) {
			t.Errorf("the file's problem = %q, want it to name %q", problem, want)
		}
	}
}

// With the main folder's file, a published asset it lacks is marked; test
// assets (drafts only, archived) are not. With no file nothing is.
func TestAssetNotInFileIsMarkedButTestAssetsAreNot(t *testing.T) {
	svc, _ := newService(t)
	r, project := assetsProject(t, svc)
	publishModel(t, svc, "char-07", r.Dir, "glTF hero 7")
	png := writeFile(t, t.TempDir(), "image.png", "png")
	publish(t, svc, agent, "tmp-1", service.PublishInput{Kind: "image", Folder: r.Dir, Draft: true, Files: []service.FileInput{{Path: png, Role: "image"}}})
	publishModel(t, svc, "old-hero", r.Dir, "glTF old")
	if _, err := svc.Archive(t.Context(), owner, "", "old-hero", service.ArchiveInput{}); err != nil {
		t.Fatal(err)
	}
	syncProject(t, svc, project)
	if summaryOf(t, svc, project, "char-07").NotInFile {
		t.Error("with no file, char-07 is marked not in assets.json")
	}

	writeAssets(t, r.Dir, entry(idSpruce, "spruce-mature", "wip", 0))
	syncProject(t, svc, project)
	if !summaryOf(t, svc, project, "char-07").NotInFile || !getAsset(t, svc, "char-07").NotInFile {
		t.Error("char-07 is not marked not in assets.json")
	}
	if summaryOf(t, svc, project, "tmp-1").NotInFile {
		t.Error("the drafts-only tmp-1 is marked not in assets.json")
	}
	if getAsset(t, svc, "old-hero").NotInFile {
		t.Error("the archived old-hero is marked not in assets.json")
	}
}

// What another checkout holds that differs from the main folder shows
// beside the main folder's entry.
func TestOtherCheckoutsShowBesideMain(t *testing.T) {
	svc, _ := newService(t)
	r, project := assetsProject(t, svc)
	publishModel(t, svc, "char-06", r.Dir, "glTF hero")
	writeAssets(t, r.Dir, entry(idFig06, "char-06", "wip", 7))
	r.Git("add", "assets.json")
	r.Git("commit", "-q", "-m", "assets")
	wt := filepath.Join(resolvedTempDir(t), "paint")
	r.Git("worktree", "add", "-q", "-b", "feat/char-06-paint", wt)
	same := filepath.Join(resolvedTempDir(t), "same")
	r.Git("worktree", "add", "-q", "-b", "feat/same", same)
	writeAssets(t, wt, entry(idFig06, "char-06", "accepted", 8))
	syncProject(t, svc, project)

	d := getAsset(t, svc, "char-06")
	if d.Entry == nil || d.Entry.Status != "wip" || d.Entry.Version != 7 || d.Entry.Folder != r.Dir || d.Entry.Branch != "main" || d.Entry.Uncommitted {
		t.Errorf("the main entry = %+v, want wip v7 on main, committed", d.Entry)
	}
	want := []api.EntryCopy{{Folder: wt, Branch: "feat/char-06-paint", Status: "accepted", Version: 8, Uncommitted: true}}
	if !reflect.DeepEqual(d.Elsewhere, want) {
		t.Errorf("elsewhere = %+v, want %+v", d.Elsewhere, want)
	}
	if got, want := service.EntryCopyWords(want[0]), "on feat/char-06-paint: accepted v8, not merged, not committed yet"; got != want {
		t.Errorf("the words = %q, want %q", got, want)
	}
}

// An entry that differs from its checkout's last commit is marked.
func TestUncommittedEntriesAreMarked(t *testing.T) {
	svc, _ := newService(t)
	r, project := assetsProject(t, svc)
	writeAssets(t, r.Dir, entry(idFig06, "char-06", "wip", 1), entry(idHero07, "char-07", "wip", 1))
	r.Git("add", "assets.json")
	r.Git("commit", "-q", "-m", "assets")
	syncProject(t, svc, project)
	for _, slug := range []string{"char-06", "char-07"} {
		if e := getAsset(t, svc, slug).Entry; e == nil || e.Uncommitted {
			t.Errorf("committed %s: entry %+v, want committed", slug, e)
		}
	}

	writeAssets(t, r.Dir, entry(idFig06, "char-06", "accepted", 2), entry(idHero07, "char-07", "wip", 1))
	syncProject(t, svc, project)
	if e := getAsset(t, svc, "char-06").Entry; e == nil || !e.Uncommitted {
		t.Errorf("the edited char-06: entry %+v, want not committed yet", e)
	}
	if e := getAsset(t, svc, "char-07").Entry; e == nil || e.Uncommitted {
		t.Errorf("the untouched char-07: entry %+v, want committed", e)
	}
}

// The files of an accepted entry that are not the accepted version's
// bytes at HEAD are warned of, until the right bytes are committed.
func TestAcceptedFileHashWarning(t *testing.T) {
	svc, st := newService(t)
	r, project := assetsProject(t, svc)
	publishModel(t, svc, "hero", r.Dir, "glTF hero v1")
	v2 := publishModel(t, svc, "hero", r.Dir, "glTF hero v2")
	a := assetOf(t, st, "hero")
	v, err := st.VersionByNumber(t.Context(), a.ID, v2.Number)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Write(t.Context(), func(tx *store.Tx) error { return tx.SetEntryVersion(v.ID, 2) }); err != nil {
		t.Fatal(err)
	}
	e := entry(idFig06, "hero", "accepted", 2)
	e.Files = []string{"assets/hero.glb"}
	writeAssets(t, r.Dir, e)
	r.Git("add", "assets.json")
	r.Commit("assets/hero.glb", "glTF hero v1", "the old hero")
	syncProject(t, svc, project)

	d := getAsset(t, svc, "hero")
	if want := []string{"assets/hero.glb is not v2's model"}; !reflect.DeepEqual(d.FileWarnings, want) {
		t.Errorf("warnings = %q, want %q", d.FileWarnings, want)
	}
	if d.Versions[0].EntryVersion != 2 {
		t.Errorf("v%d's entry version = %d, want 2", d.Versions[0].Number, d.Versions[0].EntryVersion)
	}

	r.Commit("assets/hero.glb", "glTF hero v2", "the accepted hero")
	syncProject(t, svc, project)
	if d := getAsset(t, svc, "hero"); len(d.FileWarnings) != 0 {
		t.Errorf("with the right bytes committed, warnings = %q", d.FileWarnings)
	}
}

// A file that does not read is reported with its line, and the bindings
// made before stay.
func TestUnreadableFileIsReported(t *testing.T) {
	svc, st := newService(t)
	r, project := assetsProject(t, svc)
	writeAssets(t, r.Dir, entry(idFig06, "char-06", "wip", 0))
	syncProject(t, svc, project)
	data := string(assetsfile.New("", []assetsfile.Entry{entry(idFig06, "char-06", "wip", 0)}))
	writeFile(t, r.Dir, "assets.json", "<<<<<<< HEAD\n"+data+"=======\n"+data+">>>>>>> feat\n")
	syncProject(t, svc, project)

	d := getAsset(t, svc, "char-06")
	if prefix := "assets.json in " + r.Dir + " cannot be read: line "; !strings.HasPrefix(d.FileProblem, prefix) {
		t.Errorf("the problem = %q, want it to start %q", d.FileProblem, prefix)
	}
	if a := assetOf(t, st, "char-06"); a.EntryID != idFig06 {
		t.Errorf("char-06's entry = %q, want it kept", a.EntryID)
	}
}

// Two entries with one name are reported, and the binding does not flip
// between them.
func TestDuplicateNamesAndIdsAreReported(t *testing.T) {
	svc, st := newService(t)
	r, project := assetsProject(t, svc)
	publishModel(t, svc, "char-06", r.Dir, "glTF hero")
	writeAssets(t, r.Dir, entry(idFig06, "char-06", "wip", 0), entry(idHero07, "char-06", "wip", 0))
	for range 2 {
		syncProject(t, svc, project)
		if a := assetOf(t, st, "char-06"); a.EntryID != idFig06 {
			t.Errorf("char-06's entry = %q, want the first, %s", a.EntryID, idFig06)
		}
	}
	if d := getAsset(t, svc, "char-06"); !strings.Contains(d.FileProblem, "duplicate name char-06") {
		t.Errorf("the problem = %q, want the duplicate name", d.FileProblem)
	}
}

// The watcher tells of an edit with an assets.changed event, and of an
// unchanged file nothing.
func TestWatcherEmitsChangedOnEdit(t *testing.T) {
	svc, st := newService(t)
	r, project := assetsProject(t, svc)
	writeAssets(t, r.Dir, entry(idFig06, "char-06", "wip", 0))
	syncProject(t, svc, project)
	service.SetAssetsPoll(svc, 20*time.Millisecond)
	events := eventMark(t, st)
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		defer close(done)
		svc.WatchAssetsFiles(ctx)
	}()
	defer func() { cancel(); <-done }()

	time.Sleep(200 * time.Millisecond)
	if got := events(); len(got) != 0 {
		t.Fatalf("an unchanged file emitted %+v", got)
	}
	writeAssets(t, r.Dir, entry(idFig06, "char-06", "accepted", 1))
	deadline := time.Now().Add(2 * time.Second)
	for {
		var changed []store.Event
		for _, e := range events() {
			if e.Type == "assets.changed" {
				changed = append(changed, e)
			}
		}
		if len(changed) > 0 {
			var payload map[string]string
			if err := json.Unmarshal(changed[0].Payload, &payload); err != nil {
				t.Fatal(err)
			}
			want := map[string]string{"project": project, "folder": r.Dir}
			if !reflect.DeepEqual(payload, want) || changed[0].ActorID != "" || changed[0].AssetID != "" {
				t.Errorf("the event = %+v %s, want no actor, no asset and %v", changed[0], changed[0].Payload, want)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no assets.changed within 2 s of the edit")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A project with no git reads its one folder, with no branch.
func TestProjectWithoutGitReadsTheOneFolder(t *testing.T) {
	svc, st := newService(t)
	dir := resolvedTempDir(t)
	if _, err := svc.AddProject(t.Context(), agent, dir); err != nil {
		t.Fatal(err)
	}
	writeAssets(t, dir, entry(idSpruce, "spruce-mature", "wip", 0))
	syncProject(t, svc, dir)

	d := getAsset(t, svc, "spruce-mature")
	if d.Entry == nil || d.Entry.Folder != dir || d.Entry.Branch != "" || d.Entry.Uncommitted || len(d.Elsewhere) != 0 {
		t.Errorf("the entry = %+v, elsewhere %+v, want the one folder's, with no branch", d.Entry, d.Elsewhere)
	}
	if a := assetOf(t, st, "spruce-mature"); a.EntryID != idSpruce || a.Project != dir {
		t.Errorf("the asset = %+v, want bound in %s", a, dir)
	}
}

// Another checkout's file that cannot be read shows beside the main
// folder's entry, with why.
func TestOtherCheckoutsUnreadableFileShows(t *testing.T) {
	svc, _ := newService(t)
	r, project := assetsProject(t, svc)
	publishModel(t, svc, "char-06", r.Dir, "glTF hero")
	writeAssets(t, r.Dir, entry(idFig06, "char-06", "wip", 7))
	wt := filepath.Join(resolvedTempDir(t), "rebase")
	r.Git("worktree", "add", "-q", "-b", "feat/rebase", wt)
	writeFile(t, wt, "assets.json", "<<<<<<< HEAD\n{}\n=======\n{}\n>>>>>>> feat\n")
	syncProject(t, svc, project)

	d := getAsset(t, svc, "char-06")
	if len(d.Elsewhere) != 1 || d.Elsewhere[0].Folder != wt || d.Elsewhere[0].Branch != "feat/rebase" ||
		!strings.HasPrefix(d.Elsewhere[0].Error, "assets.json cannot be read: line 1") {
		t.Fatalf("elsewhere = %+v, want feat/rebase's file that cannot be read", d.Elsewhere)
	}
	if got, prefix := service.EntryCopyWords(d.Elsewhere[0]), "on feat/rebase: assets.json cannot be read: line 1"; !strings.HasPrefix(got, prefix) {
		t.Errorf("the words = %q, want them to start %q", got, prefix)
	}
}
