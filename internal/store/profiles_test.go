package store

import (
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/files"
)

// putProfile registers a profile or fails the test.
func putProfile(t *testing.T, s *Store, p Profile) Profile {
	t.Helper()
	return must(t, s, func(tx *Tx) (Profile, error) { return tx.PutProfile(p) })
}

// game is a folder profile whose command takes {copy}, main by default.
func game(t *testing.T, s *Store) Profile {
	t.Helper()
	return putProfile(t, s, Profile{ID: "game", Title: "Game look", Form: "folder", Path: "/srv/tools/look-render",
		Entry: "look-render.js", Out: "dist", BuildCommand: []string{"npm", "run", "build", "--", "--copy", "{copy}"},
		ArgDefaults: map[string]string{"copy": "main"}})
}

// oldGame registers the profile game as the code before 00054 wrote it,
// with no project, for a database migrated before then.
func oldGame(t *testing.T, s *Store) {
	t.Helper()
	err := s.Write(t.Context(), func(tx *Tx) error {
		return tx.exec(`INSERT INTO profiles (id, title, form, path, entry, out, build_command, arg_defaults, created, updated)
			VALUES ('game', 'Game look', 'folder', '/srv/tools/look-render', 'look-render.js', 'dist',
				'["npm","run","build","--","--copy","{copy}"]', '{"copy":"main"}', ?1, ?1)`, Now())
	})
	if err != nil {
		t.Fatal(err)
	}
}

// built queues a build of a profile with args, claims it and finishes it
// with a manifest of the text manifest and the output outputOf(manifest),
// and returns the build as readers see it.
func built(t *testing.T, s *Store, profileID string, args map[string]string, manifest string) ProfileBuild {
	t.Helper()
	b := claimNew(t, s, profileID, args)
	m, log := testBlob(manifest, "application/json"), testBlob("log of "+manifest, "text/plain")
	return must(t, s, func(tx *Tx) (ProfileBuild, error) {
		return tx.FinishBuild(b.ID, m, log, outputOf(manifest), "look-render.js", json.RawMessage(`{"made":"`+manifest+`"}`))
	})
}

// claimNew queues a new build of a profile with args and claims it.
func claimNew(t *testing.T, s *Store, profileID string, args map[string]string) ProfileBuild {
	t.Helper()
	b, isNew := queueBuild(t, s, profileID, args)
	if !isNew {
		t.Fatalf("a build of %s %v joined %s, want a new one", profileID, args, b.ID)
	}
	c := must(t, s, func(tx *Tx) (*ProfileBuild, error) { return tx.ClaimBuild() })
	if c == nil || c.ID != b.ID {
		t.Fatalf("claimed %+v, want %s", c, b.ID)
	}
	return *c
}

// outputOf is the output hash of a build whose manifest is the text
// manifest, as profile.OutputHash makes one: not the manifest's own hash.
func outputOf(manifest string) string { return testBlob("the output of "+manifest, "").Hash }

func queueBuild(t *testing.T, s *Store, profileID string, args map[string]string) (ProfileBuild, bool) {
	t.Helper()
	var b ProfileBuild
	var isNew bool
	err := s.Write(t.Context(), func(tx *Tx) error {
		var err error
		b, isNew, err = tx.QueueBuild(ProfileBuild{ProfileID: profileID, Args: args})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return b, isNew
}

func ids(list []Profile) []string {
	out := make([]string, len(list))
	for i, p := range list {
		out[i] = p.ID
	}
	return out
}

// A home made before 00011 keeps its rows, and gets the profile tables.
func TestMigration00011(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	s, err := open(home, migrationsBefore(t, "00011"))
	if err != nil {
		t.Fatal(err)
	}
	a := oldAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	v := oldVersion(t, s, Version{AssetID: a.ID, Profile: json.RawMessage(`{"id": "game", "build": "abc"}`)})
	s.Close()

	s, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.VersionByID(t.Context(), v.ID)
	if err != nil || string(got.Profile) != `{"id": "game", "build": "abc"}` {
		t.Errorf("the version after 00011: %s, %v", got.Profile, err)
	}
	p := game(t, s)
	if p.Title != "Game look" || p.TimeoutSec != 900 || !slices.Equal(p.Kinds, []string{"model"}) || p.DefaultFor == nil ||
		len(p.DefaultFor) != 0 || string(p.Names) != "{}" || string(p.UI) != "{}" || p.Created == "" || p.Updated != p.Created {
		t.Errorf("a profile after 00011 = %+v", p)
	}
	for _, id := range []string{"three", "Game", "9game", "-game", "ga_me", "ga me"} {
		if err := s.Write(t.Context(), func(tx *Tx) error {
			return tx.exec(`INSERT INTO profiles (id, title, form, path, entry, created, updated) VALUES (?, 't', 'file', '/x.js', 'x.js', '', '')`, id)
		}); err == nil {
			t.Errorf("the table took the profile id %q", id)
		}
	}
	for _, bad := range []string{
		`UPDATE profiles SET timeout_sec = 0`, `UPDATE profiles SET timeout_sec = 1801`, `UPDATE profiles SET form = 'zip'`,
		`UPDATE profiles SET names = 'nope'`, `INSERT INTO profile_builds (id, profile_id, state, created) VALUES ('b', 'game', 'lost', '')`,
		`INSERT INTO profile_builds (id, profile_id, state, created) VALUES ('b', 'nope', 'queued', '')`,
	} {
		if err := s.Write(t.Context(), func(tx *Tx) error { return tx.exec(bad) }); err == nil {
			t.Errorf("the tables took %s", bad)
		}
	}
	snapshots, err := filepath.Glob(filepath.Join(home, "snapshots", "spiffa-*.db"))
	if err != nil || len(snapshots) != 1 {
		t.Errorf("snapshots %v, %v, want one", snapshots, err)
	}
}

// Profiles lists every profile whose kinds hold a kind, or all, in the
// order they were registered; adding a profile again moves it and keeps its
// settings, builds and place.
func TestProfilesListedByKind(t *testing.T) {
	s := openTest(t)
	putProfile(t, s, Profile{ID: "mine", Form: "file", Path: "/x/mine.js", Entry: "mine.js"})
	putProfile(t, s, Profile{ID: "both", Form: "file", Path: "/x/both.js", Entry: "both.js", Kinds: []string{"model", "scene"}})
	putProfile(t, s, Profile{ID: "scenic", Form: "file", Path: "/x/scenic.js", Entry: "scenic.js", Kinds: []string{"scene"}})
	for kind, want := range map[string][]string{"model": {"mine", "both"}, "scene": {"both", "scenic"}, "": {"mine", "both", "scenic"}, "image": nil} {
		list, err := s.Profiles(t.Context(), "", kind)
		if err != nil || !slices.Equal(ids(list), want) {
			t.Errorf("Profiles(%q) = %v, %v, want %v", kind, ids(list), err, want)
		}
	}
	mine, err := s.Profile(t.Context(), "", "mine")
	if err != nil || mine.Title != "mine" || mine.Form != "file" || mine.Path != "/x/mine.js" || len(mine.BuildCommand) != 0 || mine.ArgDefaults == nil {
		t.Errorf("Profile(mine) = %+v, %v", mine, err)
	}
	if _, err := s.Profile(t.Context(), "", "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown profile: %v", err)
	}

	p := game(t, s)
	title := "Game"
	timeout := 600
	if err := s.Write(t.Context(), func(tx *Tx) error {
		return tx.SetProfile("", "game", ProfileSettings{Title: &title, Names: json.RawMessage(`{"createRenderer":"makeView"}`),
			UI: json.RawMessage(`{"hide":["mood"]}`), DefaultFor: []string{"char-*"}, TimeoutSec: &timeout})
	}); err != nil {
		t.Fatal(err)
	}
	old := built(t, s, "game", nil, "first")
	tick()
	moved := putProfile(t, s, Profile{ID: "game", Form: "folder", Path: "/srv/elsewhere/look-render", Entry: "look-render.js", Out: "out",
		BuildCommand: []string{"node", "build.mjs", "{copy}"}, ArgDefaults: map[string]string{"copy": "main"}})
	if moved.Path != "/srv/elsewhere/look-render" || moved.Out != "out" || moved.BuildCommand[0] != "node" || moved.Title != "Game" ||
		moved.TimeoutSec != 600 || !slices.Equal(moved.DefaultFor, []string{"char-*"}) || string(moved.Names) != `{"createRenderer":"makeView"}` ||
		string(moved.UI) != `{"hide":["mood"]}` || moved.Created != p.Created || moved.Updated == p.Updated {
		t.Errorf("game added again = %+v", moved)
	}
	if b, err := s.CurrentBuild(t.Context(), "", "game", nil); err != nil || b == nil || b.ID != old.ID {
		t.Errorf("the build after moving the profile = %+v, %v, want %s", b, err, old.ID)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.SetProfile("", "nope", ProfileSettings{Title: &title}) }); !errors.Is(err, ErrNotFound) {
		t.Errorf("setting an unknown profile: %v", err)
	}
}

// The current build is the newest done one with the arguments asked for,
// the profile's defaults filled in.
func TestCurrentBuildByArgs(t *testing.T) {
	s := openTest(t)
	game(t, s)
	if b, err := s.CurrentBuild(t.Context(), "", "game", nil); err != nil || b != nil {
		t.Fatalf("the current build before any = %+v, %v", b, err)
	}
	built(t, s, "game", map[string]string{"copy": "main"}, "main 1")
	tick()
	try := built(t, s, "game", map[string]string{"copy": "try-x"}, "try-x")
	tick()
	main := built(t, s, "game", nil, "main 2")
	if !maps.Equal(main.Args, map[string]string{"copy": "main"}) {
		t.Errorf("a build asked for with no arguments has %v, want the defaults", main.Args)
	}
	tick()
	failed, _ := queueBuild(t, s, "game", nil)
	must(t, s, func(tx *Tx) (*ProfileBuild, error) { return tx.ClaimBuild() })
	if err := s.Write(t.Context(), func(tx *Tx) error {
		return tx.FailBuild(failed.ID, files.Blob{}, "the build failed (exit 1): see the log")
	}); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		args map[string]string
		want string
	}{{nil, main.ID}, {map[string]string{"copy": "main"}, main.ID}, {map[string]string{"copy": "try-x"}, try.ID}} {
		b, err := s.CurrentBuild(t.Context(), "", "game", c.args)
		if err != nil || b == nil || b.ID != c.want {
			t.Errorf("CurrentBuild(%v) = %+v, %v, want %s", c.args, b, err, c.want)
		}
	}
	if b, err := s.CurrentBuild(t.Context(), "", "game", map[string]string{"copy": "try-y"}); err != nil || b != nil {
		t.Errorf("CurrentBuild(try-y) = %+v, %v, want none", b, err)
	}
	copyTry := map[string]string{"copy": "try-x"}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.SetProfile("", "game", ProfileSettings{ArgDefaults: copyTry}) }); err != nil {
		t.Fatal(err)
	}
	if b, err := s.CurrentBuild(t.Context(), "", "game", nil); err != nil || b == nil || b.ID != try.ID {
		t.Errorf("CurrentBuild with try-x the default = %+v, %v, want %s", b, err, try.ID)
	}
	list, err := s.Builds(t.Context(), "", "game", 3)
	if err != nil || len(list) != 3 || list[0].ID != failed.ID || list[1].ID != main.ID || list[2].ID != try.ID {
		t.Errorf("Builds(3) = %+v, %v, want the newest three", list, err)
	}
	if list[0].State != "failed" || list[0].Error != "the build failed (exit 1): see the log" || list[0].Finished == "" || list[0].Log != "" {
		t.Errorf("the failed build = %+v", list[0])
	}
}

// Two builds that finish with the same output are one build, though their
// manifests differ (as their gzip twins may): the second is the same as
// the first, and every reader follows it, to the first's manifest.
func TestSameOutputIsSameBuild(t *testing.T) {
	s := openTest(t)
	game(t, s)
	first := built(t, s, "game", nil, "same bytes")
	if first.State != "done" || first.Output != outputOf("same bytes") || first.Manifest != testBlob("same bytes", "").Hash || first.SameAs != "" ||
		first.Entry != "look-render.js" || string(first.Meta) != `{"made":"same bytes"}` || first.Log != testBlob("log of same bytes", "").Hash ||
		first.Started == "" || first.Finished == "" || first.Recorded {
		t.Fatalf("the first build = %+v", first)
	}
	tick()
	b := claimNew(t, s, "game", nil)
	twins := testBlob("same bytes, other twins", "application/json")
	second := must(t, s, func(tx *Tx) (ProfileBuild, error) {
		return tx.FinishBuild(b.ID, twins, testBlob("log of the second", "text/plain"), first.Output, "look-render.js", nil)
	})
	if second.ID != first.ID || second.Manifest != first.Manifest {
		t.Errorf("the second build finished as %+v, want the first, with its manifest", second)
	}
	list, err := s.Builds(t.Context(), "", "game", 0)
	if err != nil || len(list) != 2 {
		t.Fatalf("Builds = %+v, %v", list, err)
	}
	row := list[0]
	if row.ID == first.ID || row.SameAs != first.ID || row.Output != first.Output || row.State != "done" || row.Manifest != twins.Hash {
		t.Errorf("the second row = %+v, want done and the same as %s, keeping its own manifest", row, first.ID)
	}
	for _, key := range []string{row.ID, first.ID, first.Output} {
		b, err := s.Build(t.Context(), key)
		if err != nil || b.ID != first.ID {
			t.Errorf("Build(%s) = %+v, %v, want the first", key, b, err)
		}
	}
	if b, err := s.CurrentBuild(t.Context(), "", "game", nil); err != nil || b.ID != first.ID {
		t.Errorf("CurrentBuild = %+v, %v, want the first", b, err)
	}
	var outputs int
	if err := s.Read().QueryRowContext(t.Context(), "SELECT count(output_hash) FROM profile_builds").Scan(&outputs); err != nil || outputs != 1 {
		t.Errorf("%d rows hold an output hash (%v), want one", outputs, err)
	}
	if _, err := s.Build(t.Context(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Build(nope): %v", err)
	}

	// a recorded build of the same bytes is the same build too
	recorded := must(t, s, func(tx *Tx) (ProfileBuild, error) {
		return tx.RecordBuild(ProfileBuild{ProfileID: "game", Manifest: twins.Hash, Output: first.Output, Entry: "look-render.js"})
	})
	if recorded.ID != first.ID {
		t.Errorf("recording the same bytes = %+v, want the first", recorded)
	}
	other := testBlob("recorded bytes", "application/json")
	addBlob(t, s, other)
	rec := must(t, s, func(tx *Tx) (ProfileBuild, error) {
		return tx.RecordBuild(ProfileBuild{ProfileID: "game", Manifest: other.Hash, Output: outputOf("recorded bytes"), Entry: "old.js",
			Source: json.RawMessage(`{"note":"November paint"}`), Meta: json.RawMessage(`{"legacy":true}`)})
	})
	if rec.State != "done" || !rec.Recorded || rec.Output != outputOf("recorded bytes") || rec.Manifest != other.Hash || rec.Entry != "old.js" ||
		len(rec.Args) != 0 || rec.Finished == "" || string(rec.Source) != `{"note":"November paint"}` || string(rec.Meta) != `{"legacy":true}` {
		t.Errorf("a recorded build = %+v", rec)
	}

	// an output is a SHA-256, as profile.OutputHash makes it
	if _, err := write(t, s, func(tx *Tx) (ProfileBuild, error) {
		return tx.RecordBuild(ProfileBuild{ProfileID: "game", Manifest: other.Hash, Output: "recorded bytes"})
	}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), `"recorded bytes"`) {
		t.Errorf("recording an output that is no hash: %v", err)
	}
	b = claimNew(t, s, "game", map[string]string{"copy": "try-x"})
	if _, err := write(t, s, func(tx *Tx) (ProfileBuild, error) {
		return tx.FinishBuild(b.ID, other, files.Blob{}, "", "look-render.js", nil)
	}); !errors.Is(err, ErrInvalid) {
		t.Errorf("finishing with no output: %v", err)
	}
	if got, err := s.Build(t.Context(), b.ID); err != nil || got.State != "running" {
		t.Errorf("the build after a refused finish = %+v, %v, want it running", got, err)
	}
}

// A build that finishes touches no version: the versions that name its
// profile keep their JSON byte for byte, and each of their assets hears of
// it once.
func TestFinishBuildLeavesVersionsAlone(t *testing.T) {
	s := openTest(t)
	game(t, s)
	hero := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	prop := mustAsset(t, s, Asset{Slug: "prop-bale", Kind: "model", Name: "Bale"})
	other := mustAsset(t, s, Asset{Slug: "tree", Kind: "model", Name: "Tree"})
	profiles := []string{`{"id": "game",  "build": "0123"}`, `{"build":"4567","id":"game"}`, `{"id":"game"}`, `{"id":"mine"}`, `{}`}
	versions := []Version{
		mustVersion(t, s, Version{AssetID: hero.ID, Profile: json.RawMessage(profiles[0])}),
		mustVersion(t, s, Version{AssetID: hero.ID, Profile: json.RawMessage(profiles[1])}),
		mustVersion(t, s, Version{AssetID: prop.ID, Profile: json.RawMessage(profiles[2])}),
		mustVersion(t, s, Version{AssetID: other.ID, Profile: json.RawMessage(profiles[3])}),
		mustVersion(t, s, Version{AssetID: other.ID, Profile: json.RawMessage(profiles[4])}),
	}
	before := mustLastEvent(t, s)
	b := built(t, s, "game", nil, "bytes")

	for i, v := range versions {
		got, err := s.VersionByID(t.Context(), v.ID)
		if err != nil || string(got.Profile) != profiles[i] {
			t.Errorf("version %d's profile after the build: %s, %v, want %s", i, got.Profile, err, profiles[i])
		}
	}
	events, err := s.EventsAfter(t.Context(), before, Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var assets []string
	for _, e := range events {
		if e.Type != "profile.built" || e.ActorID != "" || !jsonSame(t, e.Payload, `{"profile":"game","id":"`+b.ID+`","build":"`+b.Output+`"}`) {
			t.Errorf("event %+v", e)
		}
		assets = append(assets, e.AssetSlug)
	}
	if slices.Sort(assets); !slices.Equal(assets, []string{"char-06", "prop-bale"}) {
		t.Errorf("profile.built on %v, want char-06 and prop-bale once each", assets)
	}

	before = mustLastEvent(t, s)
	failing, _ := queueBuild(t, s, "game", map[string]string{"copy": "try-x"})
	must(t, s, func(tx *Tx) (*ProfileBuild, error) { return tx.ClaimBuild() })
	log := testBlob("npm ERR! network", "text/plain")
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.FailBuild(failing.ID, log, "the build failed (exit 1): see the log") }); err != nil {
		t.Fatal(err)
	}
	events, err = s.EventsAfter(t.Context(), before, Scope{}, 0)
	if err != nil || len(events) != 2 {
		t.Fatalf("events after the failure: %+v, %v", events, err)
	}
	for _, e := range events {
		if e.Type != "profile.failed" || !jsonSame(t, e.Payload, `{"profile":"game","id":"`+failing.ID+`","error":"the build failed (exit 1): see the log"}`) {
			t.Errorf("event %+v", e)
		}
	}
	got, err := s.Build(t.Context(), failing.ID)
	if err != nil || got.State != "failed" || got.Log != log.Hash || got.Output != "" {
		t.Errorf("the failed build = %+v, %v", got, err)
	}
	// only a running build finishes or fails
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.FailBuild(failing.ID, log, "again") }); !errors.Is(err, ErrConflict) {
		t.Errorf("failing a failed build: %v", err)
	}
	m := testBlob("more", "application/json")
	if _, err := write(t, s, func(tx *Tx) (ProfileBuild, error) { return tx.FinishBuild(b.ID, m, log, m.Hash, "x.js", nil) }); !errors.Is(err, ErrConflict) {
		t.Errorf("finishing a done build: %v", err)
	}
}

func mustLastEvent(t *testing.T, s *Store) int64 {
	t.Helper()
	id, err := s.LastEventID(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// A build asked for while one of the same profile and arguments is queued
// joins it, the newest queued, as it is; the build lane gives it the newer
// request's source note with its snapshot (NoteBuild), which only a queued
// build takes. One asked for while it runs is a new build, queued behind
// it. The oldest queued is claimed first, and a server that stopped
// mid-build queues it again.
func TestBuildQueueJoinsAndClaims(t *testing.T) {
	s := openTest(t)
	game(t, s)
	first, isNew := queueBuild(t, s, "game", nil)
	if !isNew || first.State != "queued" || first.Created == "" || !maps.Equal(first.Args, map[string]string{"copy": "main"}) || string(first.Source) != "{}" {
		t.Fatalf("the first build = %+v, %v", first, isNew)
	}
	if again, isNew := queueBuild(t, s, "game", map[string]string{"copy": "main"}); isNew || again.ID != first.ID {
		t.Errorf("the same build again = %+v, %v, want %s joined", again, isNew, first.ID)
	}
	joined := must(t, s, func(tx *Tx) (ProfileBuild, error) {
		b, _, err := tx.QueueBuild(ProfileBuild{ProfileID: "game", Source: json.RawMessage(`{"commit":"c93bd31"}`)})
		return b, err
	})
	if joined.ID != first.ID || string(joined.Source) != "{}" {
		t.Errorf("the same build asked for with a note = %+v, want %s joined as it is", joined, first.ID)
	}
	// the build lane gives it the note with the newer snapshot
	noted := must(t, s, func(tx *Tx) (ProfileBuild, error) {
		return tx.NoteBuild(first.ID, json.RawMessage(`{"commit":"c93bd31"}`))
	})
	if read, err := s.Build(t.Context(), first.ID); noted.ID != first.ID || string(noted.Source) != `{"commit":"c93bd31"}` || err != nil ||
		string(read.Source) != `{"commit":"c93bd31"}` {
		t.Errorf("the joined build noted = %+v, read %+v, %v, want the newer note", noted, read, err)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { _, err := tx.NoteBuild(first.ID, json.RawMessage(`{`)); return err }); !errors.Is(err, ErrInvalid) {
		t.Errorf("a note that is not JSON: %v, want ErrInvalid", err)
	}
	try, isNew := queueBuild(t, s, "game", map[string]string{"copy": "try-x"})
	if !isNew || try.ID == first.ID {
		t.Errorf("a build of try-x = %+v, %v, want a new one", try, isNew)
	}
	claimed := must(t, s, func(tx *Tx) (*ProfileBuild, error) { return tx.ClaimBuild() })
	if claimed == nil || claimed.ID != first.ID || claimed.State != "running" || claimed.Started == "" {
		t.Fatalf("the first claim = %+v", claimed)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { _, err := tx.NoteBuild(first.ID, nil); return err }); !errors.Is(err, ErrConflict) {
		t.Errorf("noting a running build: %v, want ErrConflict", err)
	}
	behind, isNew := queueBuild(t, s, "game", nil)
	if !isNew || behind.ID == first.ID || behind.State != "queued" {
		t.Errorf("a build asked for while it runs = %+v, %v, want a new one queued behind it", behind, isNew)
	}
	if again, isNew := queueBuild(t, s, "game", nil); isNew || again.ID != behind.ID {
		t.Errorf("the same build asked for again = %+v, %v, want %s joined", again, isNew, behind.ID)
	}
	if requeued, last := requeueRunning(t, s, true); !slices.Equal(requeued, []string{first.ID}) || len(last) != 0 {
		t.Errorf("RequeueRunningBuilds = %v, %v, want %s queued again", requeued, last, first.ID)
	}
	if again, isNew := queueBuild(t, s, "game", nil); isNew || again.ID != behind.ID {
		t.Errorf("a build asked for with two of it queued = %+v, %v, want the newer, %s, joined", again, isNew, behind.ID)
	}
	for _, want := range []string{first.ID, try.ID, behind.ID} {
		if claimed := must(t, s, func(tx *Tx) (*ProfileBuild, error) { return tx.ClaimBuild() }); claimed == nil || claimed.ID != want {
			t.Errorf("claimed %+v, want %s", claimed, want)
		}
	}
	if claimed := must(t, s, func(tx *Tx) (*ProfileBuild, error) { return tx.ClaimBuild() }); claimed != nil {
		t.Errorf("a claim with none queued = %+v", claimed)
	}
	if _, _, err := func() (ProfileBuild, bool, error) {
		var b ProfileBuild
		var isNew bool
		err := s.Write(t.Context(), func(tx *Tx) error {
			var err error
			b, isNew, err = tx.QueueBuild(ProfileBuild{ProfileID: "nope"})
			return err
		})
		return b, isNew, err
	}(); !errors.Is(err, ErrNotFound) {
		t.Errorf("a build of an unknown profile: %v", err)
	}
	// the build lane names a build's snapshot before it is queued
	named := must(t, s, func(tx *Tx) (ProfileBuild, error) {
		b, _, err := tx.QueueBuild(ProfileBuild{ID: "0a1b2c3d-snapshot", ProfileID: "game", Args: map[string]string{"copy": "named"}})
		return b, err
	})
	if named.ID != "0a1b2c3d-snapshot" || named.State != "queued" {
		t.Errorf("a build queued with its id = %+v", named)
	}
}

// requeueRunning queues again the builds left running (RequeueRunningBuilds)
// and returns those it queued again and those left on their last attempt.
func requeueRunning(t *testing.T, s *Store, restart bool) (requeued, last []string) {
	t.Helper()
	err := s.Write(t.Context(), func(tx *Tx) error {
		var err error
		requeued, last, err = tx.RequeueRunningBuilds(restart)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return requeued, last
}

// claimBuild claims the next build, which must be id.
func claimBuild(t *testing.T, s *Store, id string) {
	t.Helper()
	if claimed := must(t, s, func(tx *Tx) (*ProfileBuild, error) { return tx.ClaimBuild() }); claimed == nil || claimed.ID != id {
		t.Fatalf("claimed %+v, want %s", claimed, id)
	}
}

// A build left running counts an attempt only when a server starts: the
// server before it went away in the middle of it. One queued again for
// another reason, as when its end could not be written, counts none. The
// second start that finds it running leaves it running, on its last
// attempt, for the build lane to fail; it is never queued again.
func TestRequeueAtStartCountsAttempts(t *testing.T) {
	s := openTest(t)
	game(t, s)
	b, _ := queueBuild(t, s, "game", nil)
	for range 3 {
		claimBuild(t, s, b.ID)
		if requeued, last := requeueRunning(t, s, false); !slices.Equal(requeued, []string{b.ID}) || len(last) != 0 {
			t.Fatalf("queued again with no start: %v, %v, want %s queued", requeued, last, b.ID)
		}
	}
	claimBuild(t, s, b.ID)
	if requeued, last := requeueRunning(t, s, true); !slices.Equal(requeued, []string{b.ID}) || len(last) != 0 {
		t.Fatalf("the first start: %v, %v, want %s queued", requeued, last, b.ID)
	}
	claimBuild(t, s, b.ID)
	for _, restart := range []bool{true, false, true} {
		if requeued, last := requeueRunning(t, s, restart); len(requeued) != 0 || !slices.Equal(last, []string{b.ID}) {
			t.Errorf("RequeueRunningBuilds(%v) on its last attempt: %v, %v, want %s left running", restart, requeued, last, b.ID)
		}
	}
	if got, err := s.Build(t.Context(), b.ID); err != nil || got.State != "running" {
		t.Errorf("the build on its last attempt = %+v, %v, want running", got, err)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.FailBuild(b.ID, files.Blob{}, StoppedMidBuild) }); err != nil {
		t.Fatal(err)
	}
	if requeued, last := requeueRunning(t, s, true); len(requeued) != 0 || len(last) != 0 {
		t.Errorf("a start after it failed: %v, %v, want none", requeued, last)
	}
}

// A home made before 00014 keeps its builds, and a build its server left
// running has counted no attempt: the next start queues it again.
func TestMigration00014(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	s, err := open(home, migrationsBefore(t, "00014"))
	if err != nil {
		t.Fatal(err)
	}
	oldGame(t, s)
	// a running build of game, as the code before 00054 wrote it
	b := ProfileBuild{ID: newID()}
	mustExec(t, s, `INSERT INTO profile_builds (id, profile_id, args, state, created, started) VALUES (?1, 'game', '{"copy":"main"}', 'running', ?2, ?2)`,
		b.ID, Now())
	s.Close()

	s, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err := s.Build(t.Context(), b.ID); err != nil || got.State != "running" || got.ProfileID != "game" {
		t.Errorf("the build after 00014 = %+v, %v", got, err)
	}
	if requeued, last := requeueRunning(t, s, true); !slices.Equal(requeued, []string{b.ID}) || len(last) != 0 {
		t.Errorf("the start after 00014: %v, %v, want %s queued again", requeued, last, b.ID)
	}
	var attempts int
	if err := s.Read().QueryRowContext(t.Context(), "SELECT attempts FROM profile_builds WHERE id = ?", b.ID).Scan(&attempts); err != nil || attempts != 1 {
		t.Errorf("its attempts: %d, %v, want 1", attempts, err)
	}
}

// The module's meta.source joins a build's source note once: the first
// report stays.
func TestSetBuildSourceFirstWins(t *testing.T) {
	s := openTest(t)
	game(t, s)
	b, _ := queueBuild(t, s, "game", nil)
	if err := s.Write(t.Context(), func(tx *Tx) error {
		return tx.exec(`UPDATE profile_builds SET source = '{"commit":"c93bd31"}' WHERE id = ?`, b.ID)
	}); err != nil {
		t.Fatal(err)
	}
	for _, report := range []string{`{"copy":"main c93bd31"}`, `"later"`} {
		if err := s.Write(t.Context(), func(tx *Tx) error { return tx.SetBuildSource(b.ID, json.RawMessage(report)) }); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Build(t.Context(), b.ID)
	if err != nil || !jsonSame(t, got.Source, `{"commit":"c93bd31","metaSource":{"copy":"main c93bd31"}}`) {
		t.Errorf("the source note = %s, %v", got.Source, err)
	}
	for _, bad := range []string{"", "null", "{nope"} {
		if err := s.Write(t.Context(), func(tx *Tx) error { return tx.SetBuildSource(b.ID, json.RawMessage(bad)) }); !errors.Is(err, ErrInvalid) {
			t.Errorf("SetBuildSource(%q): %v", bad, err)
		}
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.SetBuildSource("nope", json.RawMessage(`"x"`)) }); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetBuildSource of an unknown build: %v", err)
	}
}

// A build that found no room on the disk is queued again with why in its
// error, which its next claim clears; the profile's assets hear of it once
// when it starts waiting (profile.waiting), not at each next try.
func TestWaitBuildSaysWhy(t *testing.T) {
	s := openTest(t)
	game(t, s)
	hero := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	mustVersion(t, s, Version{AssetID: hero.ID, Profile: json.RawMessage(`{"id":"game"}`)})
	b, _ := queueBuild(t, s, "game", nil)
	before := mustLastEvent(t, s)
	why := "waiting for room: the disk where Spiffa keeps its files has under 256 MiB free; Spiffa tries again every 5 minutes"
	for _, first := range []bool{true, false} {
		if claimed := must(t, s, func(tx *Tx) (*ProfileBuild, error) { return tx.ClaimBuild() }); claimed == nil || claimed.ID != b.ID ||
			claimed.State != "running" || claimed.Error != "" {
			t.Fatalf("the claim = %+v, want %s running with no error", claimed, b.ID)
		}
		if err := s.Write(t.Context(), func(tx *Tx) error { return tx.WaitBuild(b.ID, why, first) }); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Build(t.Context(), b.ID); err != nil || got.State != "queued" || got.Error != why || got.Started != "" {
			t.Errorf("the build waiting = %+v, %v", got, err)
		}
	}
	events, err := s.EventsAfter(t.Context(), before, Scope{}, 0)
	if err != nil || len(events) != 1 || events[0].Type != "profile.waiting" || events[0].AssetSlug != "char-06" ||
		!jsonSame(t, events[0].Payload, `{"profile":"game","id":"`+b.ID+`","error":"`+why+`"}`) {
		t.Errorf("events %+v, %v, want one profile.waiting on char-06", events, err)
	}
	// only a running build waits
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.WaitBuild(b.ID, why, true) }); !errors.Is(err, ErrConflict) {
		t.Errorf("a queued build waiting: %v", err)
	}
}

// A project's profile is found from it; an unclaimed one (project ”) of
// the id from any project, while it is unclaimed.
func TestProfileFallsBackToUnclaimed(t *testing.T) {
	s := openTest(t)
	game(t, s)
	if p, err := s.Profile(t.Context(), "P1", "game"); err != nil || p.Project != "" {
		t.Fatalf("Profile(P1, game) = %+v, %v; want the unclaimed game", p, err)
	}
	putProfile(t, s, Profile{Project: "P1", ID: "game", Form: "file", Path: "/x/p1.js", Entry: "p1.js"})
	if p, err := s.Profile(t.Context(), "P1", "game"); err != nil || p.Project != "P1" || p.Path != "/x/p1.js" {
		t.Errorf("Profile(P1, game) once P1 has one = %+v, %v; want P1's", p, err)
	}
	if p, err := s.Profile(t.Context(), "P2", "game"); err != nil || p.Project != "" {
		t.Errorf("Profile(P2, game) = %+v, %v; want the unclaimed game", p, err)
	}
	if list, err := s.Profiles(t.Context(), "P1", ""); err != nil || len(list) != 1 || list[0].Project != "P1" {
		t.Errorf("Profiles(P1) = %+v, %v; want P1's game alone", list, err)
	}
	mustExec(t, s, "UPDATE profiles SET project = 'P3' WHERE project = '' AND id = 'game'")
	if _, err := s.Profile(t.Context(), "P2", "game"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Profile(P2, game) once P3 claimed it: %v, want ErrNotFound", err)
	}
	if list, err := s.Profiles(t.Context(), "P2", ""); err != nil || len(list) != 0 {
		t.Errorf("Profiles(P2) once P3 claimed game = %+v, %v; want none", list, err)
	}
	mustExec(t, s, "UPDATE profiles SET retired = '2026-12-17T00:00:00.000Z' WHERE project = 'P3'")
	if list, err := s.Profiles(t.Context(), "P3", ""); err != nil || len(list) != 0 {
		t.Errorf("Profiles(P3) once its game retired = %+v, %v; want none", list, err)
	}
}

// A build's events reach only the assets that see its profile: a project's
// build those of its project; an unclaimed one's those of projects that
// claim no profile of that id, and those in no project.
func TestBuildEventsStayInTheBuildsProject(t *testing.T) {
	s := openTest(t)
	game(t, s)
	atlas, demo := "/w/atlas/.git", "/w/demo-proj/.git"
	for _, project := range []string{atlas, demo} {
		ensureProject(t, s, Project{ID: project, Main: filepath.Dir(project)})
		p := game(t, s)
		p.Project = project
		putProfile(t, s, p)
	}
	ensureProject(t, s, Project{ID: "/w/plain/.git", Main: "/w/plain"})
	for slug, project := range map[string]string{"hero": atlas, "prop": demo, "tree": "/w/plain/.git", "loose": ""} {
		a := mustAsset(t, s, Asset{Slug: slug, Kind: "model", Name: slug, Project: project})
		mustVersion(t, s, Version{AssetID: a.ID, Profile: json.RawMessage(`{"id":"game"}`)})
	}
	heard := func(project string) []string {
		t.Helper()
		before := mustLastEvent(t, s)
		var b ProfileBuild
		var isNew bool
		err := s.Write(t.Context(), func(tx *Tx) error {
			var err error
			b, isNew, err = tx.QueueBuild(ProfileBuild{Project: project, ProfileID: "game", Args: map[string]string{"copy": "c-" + filepath.Base(filepath.Dir(project))}})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if !isNew {
			t.Fatalf("the build of %q joined %s", project, b.ID)
		}
		must(t, s, func(tx *Tx) (*ProfileBuild, error) { return tx.ClaimBuild() })
		m := testBlob("m-"+project, "application/json")
		must(t, s, func(tx *Tx) (ProfileBuild, error) {
			return tx.FinishBuild(b.ID, m, files.Blob{}, outputOf("m-"+project), "look-render.js", nil)
		})
		events, err := s.EventsAfter(t.Context(), before, Scope{}, 0)
		if err != nil {
			t.Fatal(err)
		}
		var slugs []string
		for _, e := range events {
			slugs = append(slugs, e.AssetSlug)
		}
		slices.Sort(slugs)
		return slugs
	}
	if got := heard(atlas); !slices.Equal(got, []string{"hero"}) {
		t.Errorf("atlas's build reached %v, want hero alone", got)
	}
	if got := heard(""); !slices.Equal(got, []string{"loose", "tree"}) {
		t.Errorf("the unclaimed build reached %v, want loose and tree", got)
	}
}
