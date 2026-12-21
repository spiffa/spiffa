package service_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// fold makes a folder with the files, each path to its text.
func fold(t *testing.T, contents map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range contents {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// getBuildFile asks the service for a file of a build, as the route does.
func getBuildFile(t *testing.T, svc *service.Service, profile, build, path string, header map[string]string) (*httptest.ResponseRecorder, error) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/x", nil)
	for k, v := range header {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	return w, svc.ServeBuildFile(w, r, profile, build, path)
}

// putProfile registers p as it is, as an older Spiffa registered profiles:
// unclaimed unless p names its project.
func putProfile(t *testing.T, st *store.Store, p store.Profile) {
	t.Helper()
	if err := st.Write(t.Context(), func(tx *store.Tx) error {
		_, err := tx.PutProfile(p)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// moduleProfile registers the unclaimed prebuilt profile id, the folder
// of the one module mine.js, and records its build.
func moduleProfile(t *testing.T, svc *service.Service, st *store.Store, id string) api.ProfileBuild {
	t.Helper()
	dir := fold(t, map[string]string{"mine.js": "export function render() {}"})
	putProfile(t, st, store.Profile{ID: id, Form: "folder", Path: dir, Entry: "mine.js"})
	b, err := svc.RecordBuild(t.Context(), owner, "", service.RecordBuildInput{Profile: id, Dir: dir, Entry: "mine.js"})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// projectRepo is a repository svc knows as a project, with its id.
func projectRepo(t *testing.T, svc *service.Service) (*gittest.Repo, string) {
	t.Helper()
	r := gittest.New(t)
	sc, err := svc.ScopeOf(t.Context(), r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	return r, sc.ID
}

// allowSettings commits settings, as the JSON of spiffa.json, in the
// project's repository r, reads them as project check does, and allows the
// request they file.
func allowSettings(t *testing.T, svc *service.Service, r *gittest.Repo, id string, settings any) {
	t.Helper()
	text, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	r.Commit("spiffa.json", string(text), "settings")
	refresh(t, svc, id)
	allowPending(t, svc)
}

// profiles is spiffa.json's profiles field of each id to its profile.
type profiles map[string]map[string]any

// listsProfile tells whether the profiles of the project ref list id.
func listsProfile(t *testing.T, svc *service.Service, ref, id string) bool {
	t.Helper()
	list, err := svc.Profiles(t.Context(), ref, "")
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(list, func(p api.Profile) bool { return p.ID == id })
}

// Allowing a spiffa.json whose profile has the id of an unclaimed one
// claims it for the project: its builds follow it, a version pinned to one
// still has it, and another project no longer sees it.
func TestAllowClaimsAnUnclaimedProfileAndKeepsPins(t *testing.T) {
	svc, st := newService(t)
	built := moduleProfile(t, svc, st, "look")
	pinned := publish(t, svc, agent, "char-01", modelInput(t, `{"id":"look","build":"`+built.Build+`"}`))
	r, id := projectRepo(t, svc)
	other, _ := projectRepo(t, svc)
	if !listsProfile(t, svc, other.Dir, "look") {
		t.Fatal("another project does not see the unclaimed look before the claim")
	}
	old, err := st.Profile(t.Context(), "", "look")
	if err != nil {
		t.Fatal(err)
	}
	allowSettings(t, svc, r, id, map[string]any{"profiles": profiles{"look": {"form": "folder", "path": old.Path, "entry": "mine.js"}}})

	if p, err := st.Profile(t.Context(), id, "look"); err != nil || p.Project != id || p.Retired != "" {
		t.Errorf("the claimed look = %+v, %v, want the project's", p, err)
	}
	builds, err := st.Builds(t.Context(), id, "look", 0)
	if err != nil || len(builds) != 1 || builds[0].ID != built.ID || builds[0].Output != built.Build || builds[0].Project != id {
		t.Errorf("the claimed look's builds = %+v, %v, want build %s, now the project's", builds, err, built.ID)
	}
	v, err := svc.GetVersion(t.Context(), "", "char-01", pinned.Number)
	if err != nil || v.Build == nil || v.Build.ID != built.ID {
		t.Errorf("the pinned version's build = %+v, %v, want %s", v.Build, err, built.ID)
	}
	if listsProfile(t, svc, other.Dir, "look") {
		t.Error("another project still lists the claimed look")
	}
	if !listsProfile(t, svc, r.Dir, "look") {
		t.Error("the project does not list its look")
	}
}

// A newly allowed profile that Spiffa builds, with no done build, gets one
// build queued, of its default arguments.
func TestAllowQueuesAFirstBuild(t *testing.T) {
	b := newBuilder(t)
	r, id := projectRepo(t, b.svc)
	dir := derivetest.FakeFolder(t, "A")
	allowSettings(t, b.svc, r, id, map[string]any{"profiles": profiles{"game": {"form": "folder", "path": dir, "build": []string{"node", "build.mjs"},
		"out": derivetest.FakeOut, "entry": derivetest.FakeEntry}}})
	builds, err := b.st.Builds(t.Context(), id, "game", 0)
	if err != nil || len(builds) != 1 || builds[0].State != "queued" || len(builds[0].Args) != 0 {
		t.Errorf("game's builds = %+v, %v, want one queued", builds, err)
	}
}

// A newly allowed prebuilt profile, a file or a folder Spiffa does not
// build, gets its module as its build at once, as the owner's record
// stores one; allowing it again keeps that build. A module Spiffa cannot
// read refuses the allow, which stays pending, unless the profile has a
// build already.
func TestAllowRecordsAPrebuiltModule(t *testing.T) {
	svc, st := newService(t)
	r, id := projectRepo(t, svc)
	file := fold(t, map[string]string{"one.js": "export function render() {}"})
	dir := fold(t, map[string]string{"dist/game.js": "import './lib.js'", "dist/lib.js": "export const a = 1", "src/x": ""})
	looks := profiles{"one": {"form": "file", "path": filepath.Join(file, "one.js"), "entry": "one.js"},
		"game": {"form": "folder", "path": dir, "out": "dist", "entry": "game.js"}}
	allowSettings(t, svc, r, id, map[string]any{"profiles": looks})
	first := map[string]string{}
	for look, want := range map[string][]string{"one": {"one.js"}, "game": {"game.js", "lib.js"}} {
		b, err := st.CurrentBuild(t.Context(), id, look, nil)
		if err != nil || b == nil || b.State != "done" {
			t.Fatalf("%s's build = %+v, %v, want one done", look, b, err)
		}
		for _, name := range want {
			if w, err := getBuildFile(t, svc, look, b.Output, name, nil); err != nil || w.Code != http.StatusOK {
				t.Errorf("%s's build's %s: %v, %v", look, name, w.Code, err)
			}
		}
		first[look] = b.ID
	}

	looks["one"]["title"] = "One"
	allowSettings(t, svc, r, id, map[string]any{"profiles": looks})
	for look, built := range first {
		if builds, err := st.Builds(t.Context(), id, look, 0); err != nil || len(builds) != 1 || builds[0].ID != built {
			t.Errorf("%s's builds after another allow = %+v, %v, want its first alone", look, builds, err)
		}
	}

	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	looks["two"] = map[string]any{"form": "file", "path": filepath.Join(file, "two.js"), "entry": "two.js"}
	text, err := json.Marshal(map[string]any{"profiles": looks})
	if err != nil {
		t.Fatal(err)
	}
	r.Commit("spiffa.json", string(text), "a look with no file")
	refresh(t, svc, id)
	req := onePending(t, svc)
	if _, err := svc.Allow(t.Context(), owner, req.ID); !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), "profile two: ") {
		t.Errorf("allowing a look whose file is not there: %v", err)
	}
	onePending(t, svc)
}

// A profile the allowed spiffa.json no longer has is retired, not deleted:
// it is no longer listed, but its builds and the versions pinned to them
// keep them.
func TestRemovedProfileIsRetiredNotDeleted(t *testing.T) {
	svc, st := newService(t)
	r, id := projectRepo(t, svc)
	dir := fold(t, map[string]string{"mine.js": "export function render() {}"})
	allowSettings(t, svc, r, id, map[string]any{"profiles": profiles{"look": {"form": "folder", "path": dir, "entry": "mine.js"}}})
	built, err := svc.RecordBuild(t.Context(), owner, r.Dir, service.RecordBuildInput{Profile: "look", Dir: dir, Entry: "mine.js"})
	if err != nil {
		t.Fatal(err)
	}
	pinned, err := svc.Publish(t.Context(), agent, r.Dir, "char-01", modelInput(t, `{"id":"look","build":"`+built.Build+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	allowSettings(t, svc, r, id, map[string]any{"name": "demo"})

	if p, err := st.Profile(t.Context(), id, "look"); err != nil || p.Retired == "" {
		t.Errorf("the removed look = %+v, %v, want it retired", p, err)
	}
	if listsProfile(t, svc, r.Dir, "look") {
		t.Error("the project still lists the retired look")
	}
	if got, err := svc.Build(t.Context(), "look", built.ID); err != nil || got.Build != built.Build {
		t.Errorf("the retired look's build = %+v, %v", got, err)
	}
	v, err := svc.GetVersion(t.Context(), r.Dir, "char-01", pinned.Number)
	if err != nil || v.Build == nil || v.Build.ID != built.ID {
		t.Errorf("the pinned version's build = %+v, %v, want %s", v.Build, err, built.ID)
	}
}

// A profile's ui given as a file inside its folder is that file's object.
func TestProfileUIFromAFile(t *testing.T) {
	svc, st := newService(t)
	r, id := projectRepo(t, svc)
	dir := fold(t, map[string]string{"mine.js": "export function render() {}", "ui.json": `{"hide":["mood"]}`})
	allowSettings(t, svc, r, id, map[string]any{"profiles": profiles{"look": {"form": "folder", "path": dir, "entry": "mine.js", "ui": "ui.json",
		"names": map[string]string{"createRenderer": "makeView"}}}})
	p, err := st.Profile(t.Context(), id, "look")
	if err != nil || string(p.UI) != `{"hide":["mood"]}` || string(p.Names) != `{"createRenderer":"makeView"}` || p.TimeoutSec != 900 ||
		!slices.Equal(p.Kinds, []string{"model"}) || p.Title != "look" {
		t.Errorf("the look = %+v, %v, want ui.json's object as its ui and the defaults", p, err)
	}
}

// A profile Spiffa could not use is refused at the allow, which stays
// pending, in words that name it.
func TestAllowRefusesAProfileItCannotUse(t *testing.T) {
	svc, st := newService(t)
	r, id := projectRepo(t, svc)
	dir := fold(t, map[string]string{"package.json": "{}", "real/keep": ""})
	if err := links.Dir(filepath.Join(dir, "real"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	text, err := json.Marshal(map[string]any{"profiles": profiles{"game": {"form": "folder", "path": dir, "build": []string{"npm", "run", "build"},
		"out": "link/dist", "entry": "game.js"}}})
	if err != nil {
		t.Fatal(err)
	}
	r.Commit("spiffa.json", string(text), "settings")
	refresh(t, svc, id)
	req := onePending(t, svc)
	if _, err := svc.Allow(t.Context(), owner, req.ID); !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), `profile game: out "link/dist": link is a link`) {
		t.Errorf("allowing a build whose output folder a link leads to: %v", err)
	}
	if list, err := st.Profiles(t.Context(), id, ""); err != nil || len(list) != 0 {
		t.Errorf("the refused allow registered %+v, %v", list, err)
	}
	onePending(t, svc)
}

// A profile whose module the file alone shows Spiffa could not use (an
// entry that is no .js file, export names that are no identifiers,
// arguments its build command lacks) files no request: the project's
// check says why, and its approved settings stay.
func TestAProfileTheFileRefusesFilesNothing(t *testing.T) {
	svc, _, _, r, id := settingsProject(t)
	r.Commit("spiffa.json", `{"name":"demo"}`, "settings")
	refresh(t, svc, id)
	allowPending(t, svc)
	approved := projectNow(t, svc, id).Settings.Fingerprint
	for _, c := range []struct {
		profile map[string]any
		want    string
	}{
		{map[string]any{"form": "file", "path": "game.mjs", "entry": "game.mjs"}, `entry "game.mjs"`},
		{map[string]any{"form": "file", "path": "game.js", "entry": "game.js", "names": map[string]string{"x": "1bad"}}, `names: "1bad" is not an export name`},
		{map[string]any{"form": "folder", "path": "g", "entry": "game.js", "out": "dist", "build": []string{"node", "b.mjs"},
			"args": map[string]string{"copy": "main"}}, "build: the build command has no {copy}"},
	} {
		text, err := json.Marshal(map[string]any{"name": "demo", "profiles": profiles{"game": c.profile}})
		if err != nil {
			t.Fatal(err)
		}
		r.Commit("spiffa.json", string(text), "broken profile")
		p := refresh(t, svc, id)
		if !strings.Contains(p.SettingsError, "profile game: "+c.want) || p.Settings == nil || p.Settings.Fingerprint != approved {
			t.Errorf("the project with profile %v = error %q, settings %+v; want an error naming %s, the approved settings kept", c.profile,
				p.SettingsError, p.Settings, c.want)
		}
		if list := pendingSettings(t, svc); len(list) != 0 {
			t.Errorf("profile %v filed %+v", c.profile, list)
		}
	}
}

// One folder recorded under two ids is two builds, each its profile's own:
// an output hash covers its profile. The same files with another entry
// are another build too, which loads that entry.
func TestSameFilesUnderTwoIDsOrEntries(t *testing.T) {
	svc, st := newService(t)
	mine, theirs := moduleProfile(t, svc, st, "mine"), moduleProfile(t, svc, st, "theirs")
	if theirs.Profile != "theirs" || theirs.ID == mine.ID || theirs.Build == mine.Build ||
		theirs.EntryURL != "/api/profiles/theirs/builds/"+theirs.Build+"/files/mine.js" {
		t.Errorf("theirs' build = %+v, want its own, not mine's %+v", theirs, mine)
	}
	dir := fold(t, map[string]string{"a.js": "export const a = 1", "b.js": "export const b = 2"})
	first, err := svc.RecordBuild(t.Context(), owner, "", service.RecordBuildInput{Profile: "mine", Dir: dir, Entry: "a.js"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.RecordBuild(t.Context(), owner, "", service.RecordBuildInput{Profile: "mine", Dir: dir, Entry: "b.js"})
	if err != nil {
		t.Fatal(err)
	}
	if second.ID == first.ID || second.Build == first.Build || second.Entry != "b.js" ||
		second.EntryURL != "/api/profiles/mine/builds/"+second.Build+"/files/b.js" {
		t.Errorf("the build with b.js = %+v, want another than %+v, loading b.js", second, first)
	}
}

// A recorded build's folder may be a symlink, as a copy swapped by
// renaming a link is: its files are stored as those of any folder.
func TestProfileLinkedFolders(t *testing.T) {
	svc, st := newService(t)
	real := fold(t, map[string]string{"entry.js": "import './lib/a.js'", "lib/a.js": "export const a = 1", "dist.1/game.js": "export const g = 1"})
	if err := links.Dir(filepath.Join(real, "dist.1"), filepath.Join(real, "dist")); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "main")
	if err := links.Dir(real, link); err != nil {
		t.Fatal(err)
	}
	moduleProfile(t, svc, st, "rec")
	for _, c := range []struct {
		in         service.RecordBuildInput
		path, want string
	}{
		{service.RecordBuildInput{Profile: "rec", Dir: link, Entry: "entry.js"}, "lib/a.js", "export const a = 1"},
		{service.RecordBuildInput{Profile: "rec", Dir: filepath.Join(link, "dist"), Entry: "game.js"}, "game.js", "export const g = 1"},
	} {
		b, err := svc.RecordBuild(t.Context(), owner, "", c.in)
		if err != nil || b.Entry != c.in.Entry {
			t.Errorf("RecordBuild(%+v) = %+v, %v", c.in, b, err)
			continue
		}
		if w, err := getBuildFile(t, svc, c.in.Profile, b.Build, c.path, nil); err != nil || w.Body.String() != c.want {
			t.Errorf("%s of the build recorded from %s: %v %q", c.path, c.in.Dir, err, w.Body.String())
		}
	}
}

// A recorded build stores every file of a folder as it is, owner only.
func TestRecordBuildOwnerOnly(t *testing.T) {
	svc, st := newService(t)
	putProfile(t, st, store.Profile{ID: "mine", Form: "file", Path: t.TempDir(), Entry: "mine.js"})
	dir := fold(t, map[string]string{"game.js": "export function createGameView() {}", "chunk.js": "x"})
	in := service.RecordBuildInput{Profile: "mine", Dir: dir, Entry: "game.js", Source: json.RawMessage(`{"note":"November paint"}`)}
	if _, err := svc.RecordBuild(t.Context(), agent, "", in); !errors.Is(err, service.ErrForbidden) || err.Error() != "only the owner can record profile builds" {
		t.Errorf("an agent: %v", err)
	}
	b, err := svc.RecordBuild(t.Context(), owner, "", in)
	if err != nil || !b.Recorded || b.State != "done" || b.Entry != "game.js" || string(b.Source) != `{"note":"November paint"}` {
		t.Fatalf("the recorded build = %+v, %v", b, err)
	}
	w, err := getBuildFile(t, svc, "mine", b.Build, "chunk.js", nil)
	if err != nil || w.Body.String() != "x" {
		t.Errorf("chunk.js: %v %q", err, w.Body.String())
	}
	// a path is the manifest's, never one that leads elsewhere
	for _, path := range []string{"", "../chunk.js", "/chunk.js", "./chunk.js", "x/../chunk.js", "chunk.js/", "CHUNK.JS"} {
		if _, err := getBuildFile(t, svc, "mine", b.Build, path, nil); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("the path %q: %v, want a 404", path, err)
		}
	}
	if _, err := getBuildFile(t, svc, "mine", b.ID, "chunk.js", nil); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a file by the build's id rather than its output: %v, want a 404", err)
	}
	for _, c := range []struct {
		in   service.RecordBuildInput
		want error
	}{
		{service.RecordBuildInput{Profile: "nope", Dir: dir, Entry: "game.js"}, store.ErrNotFound},
		{service.RecordBuildInput{Profile: "mine", Dir: filepath.Dir(testenv.SystemFile()), Entry: "game.js"}, service.ErrForbidden},
		{service.RecordBuildInput{Profile: "mine", Dir: dir, Entry: "gone.js"}, store.ErrInvalid},
		{service.RecordBuildInput{Profile: "mine", Dir: dir, Entry: "game.ts"}, store.ErrInvalid},
		{service.RecordBuildInput{Profile: "mine", Dir: dir, Entry: "game.js", Source: json.RawMessage(`[1]`)}, store.ErrInvalid},
	} {
		if _, err := svc.RecordBuild(t.Context(), owner, "", c.in); !errors.Is(err, c.want) {
			t.Errorf("RecordBuild(%+v): %v, want %v", c.in, err, c.want)
		}
	}
	got, err := svc.Build(t.Context(), "mine", b.ID)
	if err != nil || got.Build != b.Build {
		t.Errorf("Build by its id = %+v, %v", got, err)
	}
	if _, err := svc.Build(t.Context(), "other", b.Build); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the build under another profile: %v", err)
	}
	list, err := svc.Builds(t.Context(), "", "mine", 1)
	if err != nil || len(list) != 1 || list[0].ID != b.ID {
		t.Errorf("Builds(1) = %+v, %v", list, err)
	}
	if _, err := svc.Builds(t.Context(), "", "nope", 1); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Builds of an unknown profile: %v", err)
	}
}

// folderOutsideRoots is a new folder outside the allowed folders of newService
// and newRecorder, which hold the test's own temporary folders only.
func folderOutsideRoots(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "spiffa-outside-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// newRecorder is newService with its file store, to read what a build
// stored.
func newRecorder(t *testing.T) (*service.Service, *store.Store, *files.Files) {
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
	return service.New(cfg, st, fs), st, fs
}

// eventMark marks the newest event, and answers the events after it.
func eventMark(t *testing.T, st *store.Store) func() []store.Event {
	t.Helper()
	newest, err := st.NewestEvent(t.Context(), store.Scope{})
	if err != nil {
		t.Fatal(err)
	}
	var after int64
	if len(newest) > 0 {
		after = newest[0].ID
	}
	return func() []store.Event {
		t.Helper()
		events, err := st.EventsAfter(t.Context(), after, store.Scope{}, 0)
		if err != nil {
			t.Fatal(err)
		}
		return events
	}
}

// Recording an unchanged folder again is the build it was, with no new row
// and no event.
func TestRecordBuildAgain(t *testing.T) {
	svc, st, _ := newRecorder(t)
	putProfile(t, st, store.Profile{ID: "game", Form: "folder", Path: t.TempDir(), BuildCommand: []string{"node", "build.mjs", "--copy", "{copy}"},
		ArgDefaults: map[string]string{"copy": "main"}, Out: "dist", Entry: "look-render.js"})
	// a build of game that a version names
	first := fold(t, map[string]string{"game.js": "export const g = 1"})
	plain := service.RecordBuildInput{Profile: "game", Dir: first, Entry: "game.js"}
	named, err := svc.RecordBuild(t.Context(), owner, "", plain)
	if err != nil {
		t.Fatal(err)
	}
	publish(t, svc, agent, "char-01", modelInput(t, `{"id":"game","build":"`+named.Build+`"}`))
	// the folder recorded again, unchanged: the build it was, and no one hears
	// of it
	events := eventMark(t, st)
	if same, err := svc.RecordBuild(t.Context(), owner, "", plain); err != nil || same.ID != named.ID {
		t.Errorf("recording the unchanged folder again = %+v, %v, want build %s", same, err, named.ID)
	}
	if got := events(); len(got) != 0 {
		t.Errorf("events after recording the unchanged folder again: %+v, want none", got)
	}
}

// With no SPIFFA_ROOTS a build is recorded from the profile's own folder,
// which allowing it allowed, for a project's profile and an unclaimed one;
// a folder of neither is refused.
func TestBuildFromTheProfilesFolderNeedsNoMachineRoots(t *testing.T) {
	svc, st := foldersServiceStore(t, nil)
	r, id := projectRepo(t, svc)
	dir := fold(t, map[string]string{"mine.js": "export function render() {}"})
	allowSettings(t, svc, r, id, map[string]any{"profiles": profiles{"look": {"form": "folder", "path": dir, "entry": "mine.js"}}})
	if _, err := svc.RecordBuild(t.Context(), owner, r.Dir, service.RecordBuildInput{Profile: "look", Dir: dir, Entry: "mine.js"}); err != nil {
		t.Errorf("a build of the project's profile from its folder: %v", err)
	}
	other := fold(t, map[string]string{"mine.js": "export function render() { return 1 }"})
	in := service.RecordBuildInput{Profile: "look", Dir: other, Entry: "mine.js"}
	if _, err := svc.RecordBuild(t.Context(), owner, r.Dir, in); !errors.Is(err, service.ErrForbidden) {
		t.Errorf("a build of the project's profile from another folder: %v, want ErrForbidden", err)
	}
	unclaimed := fold(t, map[string]string{"mine.js": "export function render() { return 2 }"})
	putProfile(t, st, store.Profile{ID: "loose", Form: "folder", Path: unclaimed, Entry: "mine.js"})
	if _, err := svc.RecordBuild(t.Context(), owner, "", service.RecordBuildInput{Profile: "loose", Dir: unclaimed, Entry: "mine.js"}); err != nil {
		t.Errorf("a build of an unclaimed profile from its folder: %v", err)
	}
}
