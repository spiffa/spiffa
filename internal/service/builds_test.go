package service_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// builder is a service with a build lane, not running, on a store and a
// file store in a new home; the lane works builds unless lanes, as
// SPIFFA_DERIVE_LANES names them, leave it out.
type builder struct {
	svc  *service.Service
	st   *store.Store
	lane *derive.Builds
	home string
}

func newBuilder(t *testing.T, lanes ...string) builder {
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
	svc := service.New(cfg, st, fs)
	lane := derive.NewBuilds(st, fs, derive.Tools{TmpDir: files.TmpDir(home), BuildPath: derivetest.BuildPath(t), Lanes: lanes})
	svc.UseBuilds(lane)
	return builder{svc: svc, st: st, lane: lane, home: home}
}

// addFolder registers the fake profile folder dir as the unclaimed id,
// built by command with {copy} main by default.
func (b builder) addFolder(t *testing.T, id, dir, command string) {
	t.Helper()
	p := store.Profile{ID: id, Form: "folder", Path: dir, BuildCommand: strings.Fields(command), Out: derivetest.FakeOut, Entry: derivetest.FakeEntry}
	if strings.Contains(command, "{copy}") {
		p.ArgDefaults = map[string]string{"copy": "main"}
	}
	putProfile(t, b.st, p)
}

// built asks for a build of a profile with args as an agent, waits for it
// to finish, and returns it; it must be done.
func (b builder) built(t *testing.T, id string, args map[string]string) api.ProfileBuild {
	t.Helper()
	queued, err := b.svc.BuildProfile(t.Context(), agent, "", service.BuildInput{Profile: id, Args: args})
	if err != nil {
		t.Fatal(err)
	}
	var got api.ProfileBuild
	derivetest.Eventually(t, "build "+queued.ID+" to finish", func() bool {
		if got, err = b.svc.Build(t.Context(), id, queued.ID); err != nil {
			t.Fatal(err)
		}
		return got.State == "done" || got.State == "failed"
	})
	if got.State != "done" {
		t.Fatalf("build %s = %+v, want done", queued.ID, got)
	}
	return got
}

// storedProfile is the profile JSON version n of slug holds, as stored.
func storedProfile(t *testing.T, st *store.Store, slug string, n int) string {
	t.Helper()
	a, err := st.AssetBySlug(t.Context(), "", slug)
	if err != nil {
		t.Fatal(err)
	}
	v, err := st.VersionByNumber(t.Context(), a.ID, n)
	if err != nil {
		t.Fatal(err)
	}
	return string(v.Profile)
}

// modelInput publishes a model, as the version of a look profile names.
func modelInput(t *testing.T, profile string) service.PublishInput {
	glb := writeFile(t, t.TempDir(), "hero.glb", "glTF of "+profile)
	in := service.PublishInput{Kind: "model", Files: []service.FileInput{{Path: glb, Role: "model"}}}
	if profile != "" {
		in.Profile = json.RawMessage(profile)
	}
	return in
}

// The source note of a build of a folder in git names its commit, branch
// and dirty flag, read without a write to the checkout's index, and the
// arguments; outside git, the arguments alone.
func TestSourceNoteFromGit(t *testing.T) {
	b := newBuilder(t)
	r := gittest.New(t)
	dir := filepath.Join(r.Dir, "render")
	derivetest.WriteFakeProfile(t, dir, "A")
	r.Git("add", "render")
	r.Git("commit", "-q", "-m", "render")
	head := r.Git("rev-parse", "HEAD")
	edit := filepath.Join(dir, "src", "source.txt")
	now, old := time.Now(), time.Now().Add(-time.Hour)
	index := filepath.Join(r.Dir, ".git", "index")
	if err := errors.Join(os.WriteFile(edit, []byte("B"), 0o644), os.Chtimes(filepath.Join(r.Dir, "a.txt"), now, now), os.Chtimes(index, old, old)); err != nil {
		t.Fatal(err)
	}
	b.addFolder(t, "fake", dir, derivetest.FakeBuild)
	queued, err := b.svc.BuildProfile(t.Context(), agent, "", service.BuildInput{Profile: "fake", Args: map[string]string{"copy": "try-x"}})
	if err != nil {
		t.Fatal(err)
	}
	if !jsonSameAs(t, queued.Source, `{"commit": "`+head+`", "branch": "main", "dirty": true, "args": {"copy": "try-x"}}`) {
		t.Errorf("the source note = %s", queued.Source)
	}
	if info, err := os.Stat(index); err != nil || !info.ModTime().Equal(old) {
		t.Errorf("the index after the build was asked for: %v, %v, want it untouched", info.ModTime(), err)
	}

	b.addFolder(t, "loose", derivetest.FakeFolder(t, "A"), derivetest.FakeBuild)
	loose, err := b.svc.BuildProfile(t.Context(), agent, "", service.BuildInput{Profile: "loose"})
	if err != nil {
		t.Fatal(err)
	}
	if !jsonSameAs(t, loose.Source, `{"args": {"copy": "main"}}`) {
		t.Errorf("the source note of a folder outside git = %s", loose.Source)
	}
}

// jsonSameAs tells whether a JSON text holds the same value as want.
func jsonSameAs(t *testing.T, got json.RawMessage, want string) bool {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		return false
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	gotText, _ := json.Marshal(g)
	wantText, _ := json.Marshal(w)
	return string(gotText) == string(wantText)
}

// A build asks only for the arguments its command has, and only of a
// profile Spiffa builds: the refusals queue nothing and copy nothing.
func TestUnknownArgRefused(t *testing.T) {
	b := newBuilder(t)
	dir := derivetest.FakeFolder(t, "A")
	b.addFolder(t, "fake", dir, derivetest.FakeBuild)
	b.addFolder(t, "plain", dir, "node build.mjs")
	putProfile(t, b.st, store.Profile{ID: "mine", Form: "file", Path: writeFile(t, t.TempDir(), "mine.js", "export function render() {}"),
		Entry: "mine.js"})
	for _, c := range []struct {
		profile string
		args    map[string]string
		kind    service.Kind
		want    string
	}{
		{"fake", map[string]string{"mode": "fast"}, service.Invalid, "the build command has no {mode}"},
		{"plain", map[string]string{"copy": "try-x"}, service.Invalid, "the build command has no {copy}"},
		{"mine", nil, service.Invalid, "mine is a prebuilt module: it has nothing to build"},
		{"nope", nil, service.NotFound, "no profile nope"},
	} {
		_, err := b.svc.BuildProfile(t.Context(), agent, "", service.BuildInput{Profile: c.profile, Args: c.args})
		if kind, msg := service.Failure(err); kind != c.kind || msg != c.want {
			t.Errorf("a build of %s with %v: %q (kind %d), want %q (kind %d)", c.profile, c.args, msg, kind, c.want, c.kind)
		}
	}
	for _, id := range []string{"fake", "plain"} {
		if list, err := b.svc.Builds(t.Context(), "", id, 0); err != nil || len(list) != 0 {
			t.Errorf("the builds of %s after the refusals: %+v, %v", id, list, err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(b.home, "tmp", "build-*")); len(left) != 0 {
		t.Errorf("the refusals copied %v", left)
	}
}

// A version records the exact build it was published with, as
// {"id","build"}, written once: a newer build changes no version.
func TestPublishRecordsBuild(t *testing.T) {
	b := newBuilder(t)
	derivetest.RunBuilds(t, b.lane)
	dir := derivetest.FakeFolder(t, "A")
	b.addFolder(t, "game", dir, derivetest.FakeBuild)
	first := b.built(t, "game", nil)
	want := `{"id":"game","build":"` + first.Build + `"}`

	v := publish(t, b.svc, agent, "char-06", modelInput(t, `{"id": "game", "build": "`+first.Build+`"}`))
	if got := storedProfile(t, b.st, "char-06", 1); got != want {
		t.Errorf("the stored profile = %s, want %s", got, want)
	}
	if v.Build == nil || v.Build.Build != first.Build || v.Build.EntryURL == "" || !jsonSameAs(t, v.Profile, want) {
		t.Errorf("the version's build = %+v, profile %s", v.Build, v.Profile)
	}
	publish(t, b.svc, agent, "char-06", modelInput(t, `{"id": "game", "build": "`+first.Build[:12]+`"}`))
	if got := storedProfile(t, b.st, "char-06", 2); got != want {
		t.Errorf("the stored profile by the build's first 12 hex = %s, want %s", got, want)
	}

	edit := filepath.Join(dir, "src", "source.txt")
	if err := os.WriteFile(edit, []byte("B"), 0o644); err != nil {
		t.Fatal(err)
	}
	if newer := b.built(t, "game", nil); newer.Build == first.Build {
		t.Fatalf("the newer build made the same output %s", newer.Build)
	}
	if got := storedProfile(t, b.st, "char-06", 1); got != want {
		t.Errorf("after a newer build the stored profile = %s, want %s as it was", got, want)
	}
	if again, err := b.svc.GetVersion(t.Context(), "", "char-06", 1); err != nil || again.Build == nil || again.Build.Build != first.Build {
		t.Errorf("v1 after a newer build: %+v, %v", again.Build, err)
	}

	for _, c := range []struct{ name, profile, want string }{
		{"no such build", `{"id": "game", "build": "0123456789ab"}`, "game has no build 0123456789ab"},
		{"a short prefix", `{"id": "game", "build": "` + first.Build[:8] + `"}`, "build " + first.Build[:8] + ": give the build's output hash, or its first 12 hex digits"},
		{"args and build", `{"id": "game", "build": "` + first.Build + `", "args": {"copy": "main"}}`, "profile: give its build or its args, not both"},
		{"an unknown field", `{"id": "game", "worktree": "/x"}`, `profile: give {"id"}, {"id", "args"} or {"id", "build"}`},
		{"no such profile", `{"id": "nope"}`, "profile nope: no such profile is registered"},
		{"an unknown argument", `{"id": "game", "args": {"mode": "x"}}`, "the build command has no {mode}"},
	} {
		_, err := b.svc.Publish(t.Context(), agent, "", "char-07", modelInput(t, c.profile))
		if kind, msg := service.Failure(err); kind != service.Invalid || msg != c.want {
			t.Errorf("%s: %q (kind %d), want %q", c.name, msg, kind, c.want)
		}
	}
	if _, err := b.svc.GetAsset(t.Context(), "", "char-07"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a refused publish made char-07: %v", err)
	}
}

// A pin {"id", "build"} names its build whatever project publishes it:
// once a project claims the profile id with a profile of its own,
// a pin copied from an older version, whose build is the unclaimed
// profile's, still publishes, from that project and from another.
func TestPinKeepsWorkingAcrossProjects(t *testing.T) {
	b := newBuilder(t)
	derivetest.RunBuilds(t, b.lane)
	dir := derivetest.FakeFolder(t, "A")
	b.addFolder(t, "game", dir, derivetest.FakeBuild)
	old := b.built(t, "game", nil)
	want := `{"id":"game","build":"` + old.Build + `"}`
	if err := b.st.Write(t.Context(), func(tx *store.Tx) error {
		for _, id := range []string{"p1", "p2"} {
			if _, err := tx.EnsureProject(store.Project{ID: id, Main: filepath.Join(t.TempDir(), id)}); err != nil {
				return err
			}
		}
		_, err := tx.PutProfile(store.Profile{Project: "p1", ID: "game", Title: "Game", Form: "folder", Path: t.TempDir(),
			Entry: derivetest.FakeEntry, Out: derivetest.FakeOut, BuildCommand: []string{"true"}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, project := range []string{"p1", "p2"} {
		for _, build := range []string{old.Build, old.Build[:12]} {
			in := modelInput(t, `{"id": "game", "build": "`+build+`"}`)
			v, err := b.svc.Publish(t.Context(), agent, project, "hero-"+project, in)
			if err != nil {
				t.Fatalf("%s publishing with the pin %s: %v", project, build, err)
			}
			if !jsonSameAs(t, v.Profile, want) || v.Build == nil || v.Build.Build != old.Build {
				t.Errorf("%s's version with the pin %s: profile %s, build %+v, want %s", project, build, v.Profile, v.Build, want)
			}
		}
	}
	_, err := b.svc.Publish(t.Context(), agent, "p1", "hero-p1", modelInput(t, `{"id": "game", "build": "0123456789ab"}`))
	if kind, msg := service.Failure(err); kind != service.Invalid || msg != "game has no build 0123456789ab" {
		t.Errorf("a pin of no build: %q (kind %d)", msg, kind)
	}
	_, err = b.svc.Publish(t.Context(), agent, "p1", "hero-p1", modelInput(t, `{"id": "nope", "build": "0123456789ab"}`))
	if kind, msg := service.Failure(err); kind != service.Invalid || msg != "profile nope: no such profile is registered" {
		t.Errorf("a pin of no profile: %q (kind %d)", msg, kind)
	}
}

// Two profiles whose builds write the same bytes, such as two ids on one
// folder, both finish, each with a build of its own: an output hash covers
// its profile.
func TestTwoProfilesBuildingTheSameBytesBothFinish(t *testing.T) {
	b := newBuilder(t)
	derivetest.RunBuilds(t, b.lane)
	dir := derivetest.FakeFolder(t, "A")
	b.addFolder(t, "game", dir, derivetest.FakeBuild)
	b.addFolder(t, "twin", dir, derivetest.FakeBuild)
	first := b.built(t, "game", nil)
	second := b.built(t, "twin", nil)
	if second.Profile != "twin" || second.ID == first.ID || second.Build == first.Build {
		t.Errorf("twin's build = %+v, want its own, not game's %+v", second, first)
	}
	var bodies []string
	for id, build := range map[string]string{"game": first.Build, "twin": second.Build} {
		w, err := getBuildFile(t, b.svc, id, build, derivetest.FakeEntry, nil)
		if err != nil || w.Code != http.StatusOK {
			t.Fatalf("%s's entry: %v %d", id, err, w.Code)
		}
		bodies = append(bodies, w.Body.String())
	}
	if bodies[0] != bodies[1] {
		t.Errorf("the two entries differ: %q and %q, want the same bytes", bodies[0], bodies[1])
	}
}

// {"id", "args"} takes the newest done build of those arguments, {"id"}
// that of the default ones; Three.js, or no profile, is {}.
func TestPublishByArgsTakesNewest(t *testing.T) {
	b := newBuilder(t)
	derivetest.RunBuilds(t, b.lane)
	dir := derivetest.FakeFolder(t, "A")
	b.addFolder(t, "game", dir, derivetest.FakeBuild)
	main := b.built(t, "game", nil)
	b.built(t, "game", map[string]string{"copy": "try-x"})
	if err := os.WriteFile(filepath.Join(dir, "src", "source.txt"), []byte("B"), 0o644); err != nil {
		t.Fatal(err)
	}
	newest := b.built(t, "game", map[string]string{"copy": "try-x"})
	for n, c := range []struct{ profile, want string }{
		{`{"id": "game", "args": {"copy": "try-x"}}`, `{"id":"game","build":"` + newest.Build + `"}`},
		{`{"id": "game"}`, `{"id":"game","build":"` + main.Build + `"}`},
		{`{"id": "game", "args": {"copy": "main"}}`, `{"id":"game","build":"` + main.Build + `"}`},
		{`{"id": "three"}`, `{}`},
		{`null`, `{}`},
		{``, `{}`},
	} {
		publish(t, b.svc, agent, "char-06", modelInput(t, c.profile))
		if got := storedProfile(t, b.st, "char-06", n+1); got != c.want {
			t.Errorf("published with %s: %s, want %s", c.profile, got, c.want)
		}
	}
}

// A profile with no done build of the arguments asked for cannot be
// published with, and the refusal names the state of the newest build of
// them: one queued or running is waited for, one that failed is shown with
// its log's end, and with none a build is asked for first.
func TestPublishWithoutDoneBuildRefused(t *testing.T) {
	b := newBuilder(t)
	b.addFolder(t, "game", derivetest.FakeFolder(t, "A"), derivetest.FakeBuild)
	refused := func(profile, want string) {
		t.Helper()
		_, err := b.svc.Publish(t.Context(), agent, "", "char-06", modelInput(t, profile))
		if kind, msg := service.Failure(err); kind != service.Conflict || msg != want {
			t.Errorf("published with %s: %q (kind %d), want %q", profile, msg, kind, want)
		}
	}
	trySway := `{"id": "game", "args": {"copy": "try-sway"}}`
	refused(trySway, "game has no done build of copy try-sway: build it first (spiffa profile build game --copy try-sway)")

	queued, err := b.svc.BuildProfile(t.Context(), agent, "", service.BuildInput{Profile: "game", Args: map[string]string{"copy": "try-sway"}})
	if err != nil {
		t.Fatal(err)
	}
	refused(trySway, "game has no done build of copy try-sway; a build of these arguments is running: wait for it")

	t.Setenv("FAKE_BUILD_FAIL", "1")
	derivetest.RunBuilds(t, b.lane)
	derivetest.Eventually(t, "the build to fail", func() bool {
		if queued, err = b.svc.Build(t.Context(), "game", queued.ID); err != nil {
			t.Fatal(err)
		}
		return queued.State == "failed"
	})
	_, err = b.svc.Publish(t.Context(), agent, "", "char-06", modelInput(t, trySway))
	kind, msg := service.Failure(err)
	head, tail, _ := strings.Cut(msg, "\n")
	if kind != service.Conflict || head != "game has no done build of copy try-sway; the last build of these arguments failed: the build failed (exit 1): see the log" ||
		!strings.HasPrefix(tail, "The end of its log:\n") || !strings.Contains(tail, "npm ERR! network request to https://registry.npmjs.org/three failed") {
		t.Errorf("published after the build failed: %q (kind %d)", msg, kind)
	}
	refused(`{"id": "game"}`, "game has no done build of copy main: build it first (spiffa profile build game)")
	if _, err := b.svc.GetAsset(t.Context(), "", "char-06"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a refused publish made char-06: %v", err)
	}
}

// A server whose SPIFFA_DERIVE_LANES leave out the build lane refuses to
// queue a build, which would never run, and takes no snapshot; a publish
// without a done build says the lane is off.
func TestBuildLaneOffRefuses(t *testing.T) {
	b := newBuilder(t, "gltf", "image")
	b.addFolder(t, "game", derivetest.FakeFolder(t, "A"), derivetest.FakeBuild)
	_, err := b.svc.BuildProfile(t.Context(), agent, "", service.BuildInput{Profile: "game"})
	if kind, msg := service.Failure(err); kind != service.Conflict || msg != "the build lane is off on this server" {
		t.Errorf("a build with the lane off: %q (kind %d), %v", msg, kind, err)
	}
	if left, _ := filepath.Glob(filepath.Join(b.home, "tmp", "build-*")); len(left) != 0 {
		t.Errorf("the refusal kept a snapshot: %v", left)
	}
	if builds, err := b.svc.Builds(t.Context(), "", "game", 0); err != nil || len(builds) != 0 {
		t.Errorf("the refusal queued %+v, %v", builds, err)
	}
	_, err = b.svc.Publish(t.Context(), agent, "", "char-06", modelInput(t, `{"id": "game"}`))
	if kind, msg := service.Failure(err); kind != service.Conflict || msg != "game has no done build of copy main; the build lane is off on this server" {
		t.Errorf("a publish with the lane off: %q (kind %d)", msg, kind)
	}
}

// A profile's folder that is gone, or that Spiffa cannot read, and a disk
// with no room for a build's snapshot, are told in words, never as the
// server's failure: a folder gone is a 409 that names no path, which a
// paired device must not learn; a folder it cannot read a 400 that names
// the folder in the profile's.
func TestProfileFolderProblemsInWords(t *testing.T) {
	b := newBuilder(t)
	dir := derivetest.FakeFolder(t, "A")
	b.addFolder(t, "fake", dir, derivetest.FakeBuild)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	paired := owner
	paired.Local, paired.DeviceID = false, "d1"
	for _, who := range []service.Who{agent, paired} {
		_, err := b.svc.BuildProfile(t.Context(), who, "", service.BuildInput{Profile: "fake"})
		if kind, msg := service.Failure(err); kind != service.Conflict || msg != "fake's folder is gone: give its folder in the project's spiffa.json" {
			t.Errorf("a build of a folder that is gone: %q (kind %d), %v", msg, kind, err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(b.home, "tmp", "build-*")); len(left) != 0 {
		t.Errorf("the refusals left %v", left)
	}

	noRoom := fmt.Errorf("%w: taking a snapshot of /x: %w", derive.ErrNoRoom, &fs.PathError{Op: "write", Path: "/x/a", Err: syscall.ENOSPC})
	if kind, msg := service.Failure(service.QueueRefusal(store.Profile{ID: "game"}, noRoom)); kind != service.Conflict ||
		msg != "no room for a copy of game's folder: the disk where Spiffa keeps its files is full; make room, then ask for the build again" {
		t.Errorf("a snapshot without room: %q (kind %d)", msg, kind)
	}
	other := errors.New("taking a snapshot of /x: a failure of its own")
	if err := service.QueueRefusal(store.Profile{ID: "game"}, other); err != other {
		t.Errorf("another failure: %v", err)
	}

	if os.Geteuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("no mode keeps root, or a Windows user, from reading a folder")
	}
	built := fold(t, map[string]string{"dist/entry.js": "export {}", "dist/secret/x.js": "x"})
	secret := filepath.Join(built, "dist", "secret")
	if err := os.Chmod(secret, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(secret, 0o755) })
	_, err := b.svc.RecordBuild(t.Context(), owner, "", service.RecordBuildInput{Profile: "fake", Dir: filepath.Join(built, "dist"), Entry: "entry.js"})
	if kind, msg := service.Failure(err); kind != service.Invalid || msg != "Spiffa cannot read secret in "+filepath.Join(built, "dist")+": permission denied" {
		t.Errorf("recording a folder with one Spiffa cannot read: %q (kind %d), %v", msg, kind, err)
	}
}
