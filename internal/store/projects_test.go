package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// 00029 keeps every asset and version as they were, with no entry, folder,
// branch or entry version, and starts with no project.
func TestMigration00029KeepsRowsAndAddsColumns(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	s, err := open(home, migrationsBefore(t, "00029"))
	if err != nil {
		t.Fatal(err)
	}
	a := oldAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06", Description: "the hero", Project: "/p/.git", CreatedBy: "claude-code"})
	// a version as the code before 00029 wrote it
	mustExec(t, s, `INSERT INTO versions (id, asset_id, number, label, note, author_id, source, profile, draft, created)
		VALUES ('v1', ?, 1, 'first', 'the note', 'claude-code', '{"commit":"abc"}', '{}', 0, '2026-12-10T10:00:00.000Z')`, a.ID)
	s.Close()

	s, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.AssetBySlug(t.Context(), "", "char-06")
	if err != nil || got.ID != a.ID || got.Kind != "model" || got.Name != "Hero 06" || got.Description != "the hero" || got.Project != "/p/.git" ||
		got.CreatedBy != "claude-code" || got.Created != a.Created || got.EntryID != "" {
		t.Errorf("the asset after 00029 = %+v, %v", got, err)
	}
	v, err := s.VersionByID(t.Context(), "v1")
	if err != nil || v.AssetID != a.ID || v.Number != 1 || v.Label != "first" || v.Note != "the note" || v.AuthorID != "claude-code" ||
		string(v.Source) != `{"commit":"abc"}` || v.Created != "2026-12-10T10:00:00.000Z" || v.Folder != "" || v.Branch != "" || v.EntryVersion != 0 {
		t.Errorf("the version after 00029 = %+v, %v", v, err)
	}
	var entry, folder, branch sql.NullString
	var entryVersion sql.NullInt64
	if err := s.read.QueryRowContext(t.Context(), "SELECT a.entry_id, v.folder, v.branch, v.entry_version FROM versions v JOIN assets a ON a.id = v.asset_id").
		Scan(&entry, &folder, &branch, &entryVersion); err != nil || entry.Valid || folder.Valid || branch.Valid || entryVersion.Valid {
		t.Errorf("the new columns after 00029: %v %v %v %v, %v; want NULL", entry, folder, branch, entryVersion, err)
	}
	if list, err := s.Projects(t.Context()); err != nil || len(list) != 0 {
		t.Errorf("the projects after 00029 = %+v, %v; want none", list, err)
	}
}

// 00030 keeps every request as it was, its job too, and lets assets
// requests be filed.
func TestMigration00030KeepsRequests(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	s, err := open(home, migrationsBefore(t, "00030"))
	if err != nil {
		t.Fatal(err)
	}
	a := oldAsset(t, s, Asset{Slug: "char-06", Kind: "image", Name: "Hero 06"})
	// requests as the code before 00030 wrote them
	mustExec(t, s, `INSERT INTO requests (id, kind, target, asset_id, reason, status, requested_by, session, created, decided_by, decided, replaces, changed)
		VALUES ('r1', 'archive', ?, ?, 'old round', 'allowed', 'claude-code', 's1', '2026-12-10T10:00:00.000Z', 'owner', '2026-12-10T11:00:00.000Z', 'r0', '[]')`,
		"archive:"+a.ID, a.ID)
	mustExec(t, s, `INSERT INTO requests (id, kind, target, status, requested_by, created, decided_by, decided, job)
		VALUES ('r2', 'import', 'import', 'allowed', 'claude-code', '2026-12-10T12:00:00.000Z', 'owner', '2026-12-10T12:01:00.000Z', 'j1')`)
	s.Close()

	s, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Request(t.Context(), "r1")
	if err != nil || got.Kind != "archive" || got.AssetSlug != "char-06" || got.Reason != "old round" || got.Status != "allowed" ||
		got.DecidedBy != "owner" || got.Replaces != "r0" || got.Changed == nil || got.Job != "" {
		t.Errorf("the request after 00030 = %+v, %v", got, err)
	}
	if got, err := s.Request(t.Context(), "r2"); err != nil || got.Kind != "import" || got.Job != "j1" {
		t.Errorf("the import request after 00030 = %+v, %v", got, err)
	}
	if r, _ := fileRequest(t, s, Request{Kind: "assets", Target: "assets:/p/.git", RequestedBy: "claude-code"}); r.Kind != "assets" {
		t.Errorf("an assets request after 00030 = %+v", r)
	}
}

// ensureProject runs EnsureProject in a write.
func ensureProject(t *testing.T, s *Store, p Project) Project {
	t.Helper()
	return must(t, s, func(tx *Tx) (Project, error) { return tx.EnsureProject(p) })
}

// A project once made keeps its settings: a second EnsureProject's
// assets path is ignored, a new main folder is taken, and the approved
// settings stay.
func TestEnsureProjectKeepsSettings(t *testing.T) {
	s := openTest(t)
	first := ensureProject(t, s, Project{ID: "/p/.git", Main: "/p", AssetsPath: "data/assets.json"})
	if first.ID != "/p/.git" || first.Main != "/p" || first.AssetsPath != "data/assets.json" || len(first.UseRules) != 0 || first.Created == "" ||
		first.Handle != "p" {
		t.Fatalf("the project made = %+v", first)
	}
	rules := []UseRule{{Match: "char-*", Use: "game"}, {Match: "ref-*", Use: "reference"}}
	approval := Approval{Settings: json.RawMessage(`{"file":"{}","files":{}}`), Fingerprint: "f1", By: OwnerID, Heads: map[string]string{"/p": "abc"},
		Name: "pea", AssetsPath: "data/assets.json", UseRules: rules}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.SetSettings("/p/.git", approval) }); err != nil {
		t.Fatal(err)
	}
	again := ensureProject(t, s, Project{ID: "/p/.git", Main: "/q", AssetsPath: "other.json"})
	if again.Approved == "" {
		t.Errorf("the approval has no time: %+v", again)
	}
	want := Project{ID: "/p/.git", Main: "/q", AssetsPath: "data/assets.json", UseRules: rules, Created: first.Created, Handle: "p", Name: "pea",
		Settings: approval.Settings, Fingerprint: "f1", Approved: again.Approved, ApprovedBy: OwnerID, Heads: approval.Heads}
	if !reflect.DeepEqual(again, want) {
		t.Errorf("EnsureProject again = %+v, want %+v", again, want)
	}
	if got, err := s.Project(t.Context(), "/p/.git"); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Project = %+v, %v; want %+v", got, err, want)
	}
	// no main given keeps the one there
	if got := ensureProject(t, s, Project{ID: "/p/.git"}); got.Main != "/q" {
		t.Errorf("EnsureProject with no main = %+v, want main /q", got)
	}
	err := s.Write(t.Context(), func(tx *Tx) error {
		if err := tx.SetHeads("/p/.git", map[string]string{"/p": "def"}); err != nil {
			return err
		}
		return tx.SetSettingsError("/p/.git", "spiffa.json: bad")
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Project(t.Context(), "/p/.git"); err != nil || got.Heads["/p"] != "def" || got.SettingsError != "spiffa.json: bad" || got.Fingerprint != "f1" {
		t.Errorf("Project after the heads and the error = %+v, %v", got, err)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.SetSettingsError("/p/.git", "") }); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Project(t.Context(), "/p/.git"); err != nil || got.SettingsError != "" {
		t.Errorf("Project after the error cleared = %+v, %v", got, err)
	}
	for name, set := range map[string]func(*Tx) error{
		"SetSettings":      func(tx *Tx) error { return tx.SetSettings("/none/.git", approval) },
		"SetHeads":         func(tx *Tx) error { return tx.SetHeads("/none/.git", nil) },
		"SetSettingsError": func(tx *Tx) error { return tx.SetSettingsError("/none/.git", "x") },
	} {
		if err := s.Write(t.Context(), set); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s of no project: %v, want ErrNotFound", name, err)
		}
	}
}

// An asset bound to an entry is found by it in its project; a version
// keeps the entry's version number.
func TestBindEntryAndEntryVersion(t *testing.T) {
	s := openTest(t)
	a := mustAsset(t, s, Asset{Slug: "prop-x", Kind: "model", Name: "X", Project: "/p/.git"})
	b := mustAsset(t, s, Asset{Slug: "kit-x", Kind: "model", Name: "X kit", Project: "/p/.git"})
	mustAsset(t, s, Asset{Slug: "other-x", Kind: "model", Name: "X", Project: "/q/.git"})
	v := mustVersion(t, s, Version{AssetID: a.ID, Folder: "/p", Branch: "feat/x"})
	err := s.Write(t.Context(), func(tx *Tx) error {
		for _, id := range []string{a.ID, b.ID} {
			if err := tx.BindEntry(id, "e1"); err != nil {
				return err
			}
		}
		return tx.SetEntryVersion(v.ID, 7)
	})
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.AssetsByEntry(t.Context(), "/p/.git", "e1")
	if err != nil || len(list) != 2 || list[0].Slug != "kit-x" || list[1].Slug != "prop-x" || list[1].EntryID != "e1" {
		t.Errorf("AssetsByEntry = %+v, %v; want kit-x and prop-x", list, err)
	}
	if list, err := s.AssetsByEntry(t.Context(), "/q/.git", "e1"); err != nil || len(list) != 0 {
		t.Errorf("AssetsByEntry of another project = %+v, %v; want none", list, err)
	}
	got, err := s.VersionByID(t.Context(), v.ID)
	if err != nil || got.Folder != "/p" || got.Branch != "feat/x" || got.EntryVersion != 7 {
		t.Errorf("the version = %+v, %v; want folder /p, branch feat/x, entry version 7", got, err)
	}
	err = s.Write(t.Context(), func(tx *Tx) error { return tx.BindEntry("none", "e1") })
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("BindEntry of no asset: %v, want ErrNotFound", err)
	}
	err = s.Write(t.Context(), func(tx *Tx) error { return tx.SetEntryVersion("none", 1) })
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("SetEntryVersion of no version: %v, want ErrNotFound", err)
	}
}

// UnbindProject clears the entry ids of every asset of the project,
// archived ones too, and the entry versions of their versions; another
// project's stay.
func TestUnbindProject(t *testing.T) {
	s := openTest(t)
	a := mustAsset(t, s, Asset{Slug: "x", Kind: "model", Name: "X", Project: "/p/.git"})
	b := mustAsset(t, s, Asset{Slug: "y", Kind: "model", Name: "Y", Project: "/p/.git"})
	o := mustAsset(t, s, Asset{Slug: "other-x", Kind: "model", Name: "X", Project: "/q/.git"})
	va := mustVersion(t, s, Version{AssetID: a.ID})
	vo := mustVersion(t, s, Version{AssetID: o.ID})
	err := s.Write(t.Context(), func(tx *Tx) error {
		for _, id := range []string{a.ID, b.ID, o.ID} {
			if err := tx.BindEntry(id, "e-"+id); err != nil {
				return err
			}
		}
		if err := tx.SetEntryVersion(va.ID, 3); err != nil {
			return err
		}
		if err := tx.SetEntryVersion(vo.ID, 4); err != nil {
			return err
		}
		return tx.ArchiveAsset(b.ID, "owner")
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.UnbindProject("/p/.git") }); err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"x", "y"} {
		if got, err := s.AssetBySlug(t.Context(), "", slug); err != nil || got.EntryID != "" {
			t.Errorf("%s after UnbindProject = %q, %v; want no entry", slug, got.EntryID, err)
		}
	}
	if got, err := s.VersionByID(t.Context(), va.ID); err != nil || got.EntryVersion != 0 {
		t.Errorf("x's version maps to %d, %v; want 0", got.EntryVersion, err)
	}
	if got, err := s.AssetBySlug(t.Context(), "", "other-x"); err != nil || got.EntryID != "e-"+o.ID {
		t.Errorf("another project's asset = %q, %v; want its entry kept", got.EntryID, err)
	}
	if got, err := s.VersionByID(t.Context(), vo.ID); err != nil || got.EntryVersion != 4 {
		t.Errorf("another project's version maps to %d, %v; want 4", got.EntryVersion, err)
	}
}

// A project with no handle, as one made before handles were, gets the one
// its main folder gives, the oldest first; the projects assets name that
// have no projects row are listed.
func TestGiveHandlesOldestFirst(t *testing.T) {
	s := openTest(t)
	for _, p := range []struct{ id, main, created string }{
		{"/b/game/.git", "/b/game", "2026-01-01T00:00:00.000Z"},
		{"/a/game/.git", "/a/game", "2026-02-01T00:00:00.000Z"},
		{"/c/.git", "", "2026-03-01T00:00:00.000Z"},
	} {
		mustExec(t, s, "INSERT INTO projects (id, main, assets_path, use_rules, created) VALUES (?, ?, 'assets.json', '[]', ?)", p.id, p.main, p.created)
	}
	ensureProject(t, s, Project{ID: "/d/game/.git", Main: "/d/game"})
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.GiveHandles() }); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"/b/game/.git": "game-2", "/a/game/.git": "game-3", "/c/.git": "c", "/d/game/.git": "game"} {
		if p, err := s.Project(t.Context(), id); err != nil || p.Handle != want {
			t.Errorf("the handle of %s = %q, %v; want %s", id, p.Handle, err, want)
		}
	}
	mustAsset(t, s, Asset{Slug: "a", Kind: "model", Name: "A", Project: "/z/.git"})
	mustAsset(t, s, Asset{Slug: "b", Kind: "model", Name: "B", Project: "/d/game/.git"})
	mustAsset(t, s, Asset{Slug: "c", Kind: "model", Name: "C"})
	if got, err := s.UnknownProjects(t.Context()); err != nil || !slices.Equal(got, []string{"/z/.git"}) {
		t.Errorf("UnknownProjects = %v, %v; want /z/.git", got, err)
	}
}

// A project's AwaitingOwner counts what the asset list counts on its
// assets (AssetRow.AwaitingOwner): a latest version with no verdict
// though no thread is on it, the threads an agent wrote on last, and no
// imported latest version while nothing new happened since the import.
func TestProjectCountsAwaitWhatTheAssetsDo(t *testing.T) {
	s := openTest(t)
	game := ensureProject(t, s, Project{ID: "/game/.git", Main: "/game"})
	tools := ensureProject(t, s, Project{ID: "/tools/.git", Main: "/tools"})
	check := func(when string, want map[string]int) {
		t.Helper()
		counts, err := s.ProjectCounts(t.Context(), "")
		if err != nil {
			t.Fatal(err)
		}
		rows, err := s.ListAssets(t.Context(), AssetFilter{})
		if err != nil {
			t.Fatal(err)
		}
		listed := map[string]int{}
		for _, r := range rows {
			listed[r.Project] += r.AwaitingOwner
		}
		for _, id := range []string{game.ID, tools.ID} {
			if counts[id].AwaitingOwner != want[id] || listed[id] != want[id] {
				t.Errorf("%s: project %s awaits the owner %d, its assets %d; want %d", when, id, counts[id].AwaitingOwner, listed[id], want[id])
			}
		}
	}
	hero := mustAsset(t, s, Asset{Slug: "char-06", Kind: "image", Name: "Hero 06", Project: game.ID})
	v1 := mustVersion(t, s, Version{AssetID: hero.ID, AuthorID: "claude-code"})
	plan := mustAsset(t, s, Asset{Slug: "plan", Kind: "text", Name: "Plan", Project: tools.ID})
	mustVersion(t, s, Version{AssetID: plan.ID, Source: json.RawMessage(`{"tool": "` + ImportTool + `"}`)})
	check("a new version, no thread; an imported one", map[string]int{game.ID: 1, tools.ID: 0})

	newThread(t, s, v1, "claude-code", "the cap is redder")
	check("an agent's thread too", map[string]int{game.ID: 2, tools.ID: 0})

	must(t, s, func(tx *Tx) (Verdict, error) {
		return tx.AddVerdict(Verdict{VersionID: v1.ID, ReviewerID: OwnerID, Value: "approved"})
	})
	mustVersion(t, s, Version{AssetID: plan.ID, AuthorID: "codex"})
	check("a verdict on v1; a version after the import", map[string]int{game.ID: 1, tools.ID: 1})

	mustExec(t, s, "UPDATE assets SET archived = ? WHERE slug = 'plan'", Now())
	check("the plan archived", map[string]int{game.ID: 1, tools.ID: 0})
}

// A handle held by a project never listed is claimed: the holder takes the
// next free one, and the handle leads to the claimer alone. A listed holder
// keeps it, and the claimer gets a suffixed one.
func TestClaimHandleTakesItFromAProjectNeverListed(t *testing.T) {
	s := openTest(t)
	squatter := ensureProject(t, s, Project{ID: "/tmp/atlas", Main: "/tmp/atlas"})
	real := ensureProject(t, s, Project{ID: "/w/atlas-game/.git", Main: "/w/atlas-game"})
	if squatter.Handle != "atlas" {
		t.Fatalf("the throwaway folder's handle %q, want atlas", squatter.Handle)
	}
	if got := must(t, s, func(tx *Tx) (string, error) { return tx.ClaimHandle(real.ID, "atlas") }); got != "atlas" {
		t.Errorf("ClaimHandle(atlas) = %q, want atlas", got)
	}
	if p, err := s.ProjectByHandle(t.Context(), "atlas"); err != nil || p.ID != real.ID {
		t.Errorf("atlas leads to %s, %v; want %s", p.ID, err, real.ID)
	}
	if p, _ := s.Project(t.Context(), squatter.ID); p.Handle != "atlas-2" {
		t.Errorf("the throwaway folder's handle %q, want atlas-2", p.Handle)
	}

	listed := ensureProject(t, s, Project{ID: "/w/demo-proj/.git", Main: "/w/demo-proj"})
	must(t, s, func(tx *Tx) (Asset, error) {
		return tx.CreateAsset(Asset{Slug: "hero", Kind: "image", Name: "hero", Project: listed.ID, CreatedBy: OwnerID})
	})
	other := ensureProject(t, s, Project{ID: "/w/other/.git", Main: "/w/other"})
	if got := must(t, s, func(tx *Tx) (string, error) { return tx.ClaimHandle(other.ID, "demo-proj") }); got != "demo-proj-2" {
		t.Errorf("ClaimHandle of a listed project's handle = %q, want demo-proj-2", got)
	}
}

// "-", the address of the assets in no project (/p/-/a/<slug>), and any
// other text HandleFor would not give are no handle a project takes.
func TestHandleRefusesWhatHandleForWouldNotGive(t *testing.T) {
	s := openTest(t)
	ensureProject(t, s, Project{ID: "P1", Main: "/x/one"})
	if HandleFor("-", "") == "-" || HandleFor("", "/x/-") == "-" {
		t.Fatal("HandleFor gives -")
	}
	for _, want := range []string{"-", InNoProject, "Upper", "a b", ""} {
		for name, give := range map[string]func(tx *Tx) (string, error){
			"EnsureHandle": func(tx *Tx) (string, error) { return tx.EnsureHandle("P1", want) },
			"ClaimHandle":  func(tx *Tx) (string, error) { return tx.ClaimHandle("P1", want) },
		} {
			var got string
			err := s.Write(t.Context(), func(tx *Tx) error {
				var err error
				got, err = give(tx)
				return err
			})
			if !errors.Is(err, ErrInvalid) {
				t.Errorf("%s(%q) = %q, %v; want ErrInvalid", name, want, got, err)
			}
		}
	}
}

// A handle of the full 40 characters that another project holds: the
// suffixed one EnsureHandle and ClaimHandle give is cut to fit too, so it
// is a handle (HandleFor gives it back) and leads to its project.
func TestSuffixedHandleOfALongNameIsAHandle(t *testing.T) {
	s := openTest(t)
	long := HandleFor("a-very-long-repository-name-for-the-project-x", "")
	if len(long) != maxHandle {
		t.Fatalf("the handle %q is %d long, want %d", long, len(long), maxHandle)
	}
	first := ensureProject(t, s, Project{ID: "/one/x/.git", Main: "/one/x"})
	second := ensureProject(t, s, Project{ID: "/two/x/.git", Main: "/two/x"})
	third := ensureProject(t, s, Project{ID: "/three/x/.git", Main: "/three/x"})
	mustAsset(t, s, Asset{Slug: "hero", Kind: "image", Name: "hero", Project: first.ID})
	for _, c := range []struct {
		name string
		give func(tx *Tx) (string, error)
		id   string
	}{
		{"the first", func(tx *Tx) (string, error) { return tx.EnsureHandle(first.ID, long) }, first.ID},
		{"EnsureHandle", func(tx *Tx) (string, error) { return tx.EnsureHandle(second.ID, long) }, second.ID},
		{"ClaimHandle", func(tx *Tx) (string, error) { return tx.ClaimHandle(third.ID, long) }, third.ID},
	} {
		got := must(t, s, c.give)
		if HandleFor(got, "") != got {
			t.Errorf("%s gave %q (%d long), which is no handle", c.name, got, len(got))
		}
		if p, err := s.ProjectByHandle(t.Context(), got); err != nil || p.ID != c.id {
			t.Errorf("%s: %q leads to %q, %v; want %s", c.name, got, p.ID, err, c.id)
		}
	}
}
