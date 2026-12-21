package store

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestSlugPattern(t *testing.T) {
	s := openTest(t)
	for _, slug := range []string{
		"char-06/head", "char-06", "tools/feat-spiffa", "prop.cooler_2", strings.Repeat("a", 120),
		// a part v, or a number, is fine where the two do not follow each other
		"v", "hero/v", "v/v", "hero/v2", "v2/3", "hero/v/2a", "hero/v/v2", "2/v", "hero/2",
	} {
		if _, err := createAsset(t, s, slug); err != nil {
			t.Errorf("%q refused: %v", slug, err)
		}
	}
	for _, slug := range []string{
		"Hero 06", "../x", "", "-x", "/x", "x/", "x//y", "x/./y", "x/../y", "x/-/y", "x/.y",
		"hero_06/Head", "hero 06", strings.Repeat("a", 121),
	} {
		if _, err := createAsset(t, s, slug); err == nil {
			t.Errorf("%q accepted", slug)
		}
	}
	// a part v followed by a number names a version in the page's address
	// /a/<slug>/v/<n>, so no slug has one
	for _, slug := range []string{"hero/v/2", "v/1", "hero/v/10/head", "a/v/007"} {
		_, err := createAsset(t, s, slug)
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "/v/<n>") {
			t.Errorf("%q: %v, want ErrInvalid that names /v/<n>", slug, err)
		}
		if err := CheckSlug(slug); !errors.Is(err, ErrInvalid) {
			t.Errorf("CheckSlug(%q) = %v, want ErrInvalid", slug, err)
		}
	}
	if err := CheckSlug("char-06/head"); err != nil {
		t.Errorf("CheckSlug of a good slug: %v", err)
	}
}

func createAsset(t *testing.T, s *Store, slug string) (Asset, error) {
	t.Helper()
	var a Asset
	err := s.Write(t.Context(), func(tx *Tx) error {
		var err error
		a, err = tx.CreateAsset(Asset{Slug: slug, Kind: "model", Name: slug})
		return err
	})
	return a, err
}

func TestCreateAssetAndFindBySlug(t *testing.T) {
	s := openTest(t)
	a := mustAsset(t, s, Asset{Slug: "char-06/head", Kind: "model", Name: "Head", Project: "/home/u/mygame/.git"})
	if a.ID == "" || len(a.Created) != len("2006-01-02T15:04:05.000Z") {
		t.Fatalf("CreateAsset left ID or Created empty: %+v", a)
	}
	got, err := s.AssetBySlug(t.Context(), "", "char-06/head")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != a.ID || got.Kind != "model" || got.Project != a.Project || string(got.Meta) != "{}" || got.CodeKey != "" {
		t.Fatalf("AssetBySlug = %+v, want %+v", got, a)
	}
	if _, err := s.AssetBySlug(t.Context(), "", "char-07"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown slug: %v, want ErrNotFound", err)
	}
	_, err = write(t, s, func(tx *Tx) (Asset, error) {
		return tx.CreateAsset(Asset{Slug: "char-06/head", Kind: "model", Name: "Head", Project: a.Project})
	})
	if !errors.Is(err, ErrConflict) || err.Error() != "that slug is taken" {
		t.Fatalf("a second asset with the same slug: %v, want ErrConflict \"that slug is taken\"", err)
	}
	err = s.Write(t.Context(), func(tx *Tx) error {
		_, err := tx.CreateAsset(Asset{Slug: "concept-1", Kind: "concept", Name: "Concept"})
		return err
	})
	if err == nil {
		t.Fatal("an asset of kind concept was created")
	}
}

func TestRenameAsset(t *testing.T) {
	s := openTest(t)
	a := mustAsset(t, s, Asset{Slug: "repo/feat", Kind: "code", Name: "First try"})
	rename := func(name string) error {
		_, err := write(t, s, func(tx *Tx) (struct{}, error) { return struct{}{}, tx.RenameAsset(a.ID, name, "claude-code") })
		return err
	}
	for range 2 {
		if err := rename("Stack"); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := s.AssetBySlug(t.Context(), "", "repo/feat"); got.Name != "Stack" {
		t.Errorf("the name after the rename: %q", got.Name)
	}
	events, err := s.EventsAfter(t.Context(), 0, Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Type != "asset.renamed" || events[0].AssetID != a.ID || events[0].ActorID != "claude-code" {
		t.Errorf("events = %+v, want one asset.renamed by claude-code", events)
	}
	// the search finds the new name, not the old one
	for q, want := range map[string][]string{"Stack": {"repo/feat"}, "feat": {"repo/feat"}, "fea": {"repo/feat"}} {
		rows, err := s.ListAssets(t.Context(), AssetFilter{Query: q})
		if err != nil {
			t.Fatal(err)
		}
		if got := slugs(rows); !slices.Equal(got, want) {
			t.Errorf("search %q = %v, want %v", q, got, want)
		}
	}
	if rows, _ := s.ListAssets(t.Context(), AssetFilter{Query: "First try"}); len(rows) != 0 {
		t.Errorf("search of the old name found %v", slugs(rows))
	}
	if err := rename(" \n"); !errors.Is(err, ErrInvalid) {
		t.Errorf("a blank name: %v, want ErrInvalid", err)
	}
	if _, err := write(t, s, func(tx *Tx) (struct{}, error) { return struct{}{}, tx.RenameAsset("nope", "x", "owner") }); !errors.Is(err, ErrNotFound) {
		t.Errorf("renaming an unknown asset: %v, want ErrNotFound", err)
	}
}

func TestPromoteMakesDraftNewest(t *testing.T) {
	s := openTest(t)
	a := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	mustVersion(t, s, Version{AssetID: a.ID, Note: "first"})
	v2 := mustVersion(t, s, Version{AssetID: a.ID, Note: "test build", Draft: true})
	mustVersion(t, s, Version{AssetID: a.ID, Note: "third"})
	if v2.Number != 2 || !v2.Draft {
		t.Fatalf("the draft is %+v, want a v2 draft", v2)
	}

	var promoted Version
	err := s.Write(t.Context(), func(tx *Tx) error {
		var err error
		promoted, _, err = tx.Promote(v2.ID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if promoted.ID != v2.ID || promoted.Number != 4 || promoted.Draft {
		t.Fatalf("promoted = %+v, want v4, not a draft", promoted)
	}
	versions, err := s.Versions(t.Context(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := numbers(versions); !slices.Equal(got, []int{4, 3, 1}) {
		t.Fatalf("versions = %v, want [4 3 1]", got)
	}
	if v, err := s.VersionByNumber(t.Context(), a.ID, 4); err != nil || v.ID != v2.ID || v.Note != "test build" {
		t.Fatalf("v4 = %+v, %v", v, err)
	}
	if _, err := s.VersionByNumber(t.Context(), a.ID, 2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("v2 after the promote: %v, want ErrNotFound", err)
	}

	// The newest draft is already the newest: it keeps its number.
	v5 := mustVersion(t, s, Version{AssetID: a.ID, Draft: true})
	err = s.Write(t.Context(), func(tx *Tx) error {
		var err error
		promoted, _, err = tx.Promote(v5.ID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if promoted.Number != 5 || promoted.Draft {
		t.Fatalf("promoting the newest draft gave %+v, want v5, not a draft", promoted)
	}
}

func TestPromoteMovesFixedInAndPublishTime(t *testing.T) {
	s := openTest(t)
	hero := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	plan := mustAsset(t, s, Asset{Slug: "plan", Kind: "text", Name: "Plan"})
	v1 := mustVersion(t, s, Version{AssetID: hero.ID, Created: "2026-12-01T10:00:00.000Z"})
	draft := mustVersion(t, s, Version{AssetID: hero.ID, Draft: true, Created: "2026-12-02T10:00:00.000Z"})
	mustVersion(t, s, Version{AssetID: hero.ID, Created: "2026-12-03T10:00:00.000Z"})
	mustVersion(t, s, Version{AssetID: plan.ID, Created: "2026-12-04T10:00:00.000Z"})
	fixedInDraft := resolvedThread(t, s, v1, 2)
	fixedInV3 := resolvedThread(t, s, v1, 3)

	rows, err := s.ListAssets(t.Context(), AssetFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if got := slugs(rows); !slices.Equal(got, []string{"plan", "char-06"}) {
		t.Fatalf("before the promote: %v, want plan first", got)
	}

	before := Now()
	tick()
	promoted, changed := mustPromote(t, s, draft.ID)
	if !changed {
		t.Error("promoting the draft said it promoted nothing")
	}
	if promoted.Number != 4 || promoted.Created <= before {
		t.Fatalf("promoted = %+v, want v4 created after %s", promoted, before)
	}
	if v4, err := s.VersionByNumber(t.Context(), hero.ID, 4); err != nil || v4.Created != promoted.Created {
		t.Fatalf("v4 = %+v, %v; want created %s", v4, err, promoted.Created)
	}
	if got := findThread(t, s, fixedInDraft.ID).ResolvedIn; got != 4 {
		t.Errorf("the thread fixed in the draft is fixed in v%d, want v4", got)
	}
	if got := findThread(t, s, fixedInV3.ID).ResolvedIn; got != 3 {
		t.Errorf("the thread fixed in v3 is fixed in v%d, want v3", got)
	}
	rows, err = s.ListAssets(t.Context(), AssetFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if got := slugs(rows); !slices.Equal(got, []string{"char-06", "plan"}) {
		t.Fatalf("after the promote: %v, want char-06 first, as just published", got)
	}
}

// mustPromote promotes the version id, and tells whether that promoted it.
func mustPromote(t *testing.T, s *Store, id string) (v Version, promoted bool) {
	t.Helper()
	err := s.Write(t.Context(), func(tx *Tx) error {
		var err error
		v, promoted, err = tx.Promote(id)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return v, promoted
}

func TestPromoteNonDraftChangesNothing(t *testing.T) {
	s := openTest(t)
	hero := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	v1 := mustVersion(t, s, Version{AssetID: hero.ID, Created: "2026-12-01T10:00:00.000Z"})
	mustVersion(t, s, Version{AssetID: hero.ID, Created: "2026-12-02T10:00:00.000Z"})
	fixed := resolvedThread(t, s, v1, 1)

	got, changed := mustPromote(t, s, v1.ID)
	if changed {
		t.Error("promoting v1, not a draft, said it promoted it")
	}
	if got.ID != v1.ID || got.Number != 1 || got.Created != v1.Created || got.Draft {
		t.Fatalf("promoting v1 gave %+v, want v1 unchanged", got)
	}
	versions, err := s.Versions(t.Context(), hero.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n := numbers(versions); !slices.Equal(n, []int{2, 1}) || versions[1].Created != v1.Created {
		t.Fatalf("versions = %+v, want v2 and v1 unchanged", versions)
	}
	if in := findThread(t, s, fixed.ID).ResolvedIn; in != 1 {
		t.Fatalf("the thread fixed in v1 is fixed in v%d", in)
	}
}

// resolvedThread is an owner's thread on v, resolved as fixed in version n.
func resolvedThread(t *testing.T, s *Store, v Version, n int) Thread {
	t.Helper()
	th := newThread(t, s, v, "owner", "fix this")
	return must(t, s, func(tx *Tx) (Thread, error) { return tx.SetResolved(th.ID, "claude-code", true, n) })
}

func TestAddVersionKeepsWhatItIsGiven(t *testing.T) {
	s := openTest(t)
	a := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	v := mustVersion(t, s, Version{
		AssetID: a.ID, Label: "rc", Note: "paint pass", AuthorID: "claude-code",
		Source: []byte(`{"branch":"art/char-06"}`), Profile: []byte(`{"profile":"game","build":"abc"}`),
	})
	got, err := s.VersionByNumber(t.Context(), a.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != v.ID || got.Label != "rc" || got.Note != "paint pass" || got.AuthorID != "claude-code" ||
		string(got.Source) != `{"branch":"art/char-06"}` || string(got.Profile) != `{"profile":"game","build":"abc"}` ||
		got.Created != v.Created || got.Draft {
		t.Fatalf("v1 = %+v, want %+v", got, v)
	}
	if byID, err := s.VersionByID(t.Context(), v.ID); err != nil || byID.ID != v.ID || byID.Number != 1 || byID.AssetID != a.ID {
		t.Errorf("VersionByID = %+v, %v, want v1", byID, err)
	}
	if _, err := s.VersionByID(t.Context(), "no-such-version"); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown version: %v, want ErrNotFound", err)
	}
	bare := mustVersion(t, s, Version{AssetID: a.ID})
	if bare.Number != 2 || string(bare.Source) != "{}" || string(bare.Profile) != "{}" {
		t.Fatalf("a bare version = %+v", bare)
	}
	err = s.Write(t.Context(), func(tx *Tx) error {
		_, err := tx.AddVersion(Version{AssetID: "no-such-asset"})
		return err
	})
	if err == nil {
		t.Fatal("a version was added to an asset that does not exist")
	}
}

func TestListAssets(t *testing.T) {
	s := openTest(t)
	hero := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06", Project: "/r/.git", Created: "2026-12-01T10:00:00.000Z"})
	mustAsset(t, s, Asset{Slug: "char-07", Kind: "model", Name: "Hero 07", Project: "/r/.git", Created: "2026-12-02T10:00:00.000Z"})
	notes := mustAsset(t, s, Asset{Slug: "plan", Kind: "text", Name: "Plan", Description: "the Spiffa hero plan", Project: "/g/.git", Created: "2026-12-01T09:00:00.000Z"})
	mustAsset(t, s, Asset{Slug: "old", Kind: "text", Name: "Old hero", Archived: "2026-12-03T10:00:00.000Z"})

	v1 := mustVersion(t, s, Version{AssetID: hero.ID, AuthorID: "claude-code", Created: "2026-12-04T10:00:00.000Z"})
	mustVersion(t, s, Version{AssetID: hero.ID, AuthorID: "codex", Draft: true, Created: "2026-12-05T10:00:00.000Z"})
	p1 := mustVersion(t, s, Version{AssetID: notes.ID, AuthorID: "codex", Created: "2026-12-03T10:00:00.000Z"})
	mustExec(t, s, "INSERT INTO reviews (id, version_id, reviewer_id, verdict, created) VALUES ('r1', ?, 'owner', 'changes_requested', '2026-12-03T11:00:00.000Z'), ('r2', ?, 'owner', 'approved', '2026-12-03T12:00:00.000Z')", p1.ID, p1.ID)

	// Threads on char-06: awaiting (owner wrote last), answered (an agent wrote
	// last), answered then owner again (awaiting), resolved, imported.
	thread := func(id, status string, imported int, authors ...string) {
		mustExec(t, s, "INSERT INTO threads (id, asset_id, version_id, status, imported, created_by, created, updated) VALUES (?, ?, ?, ?, ?, 'owner', ?, ?)",
			id, hero.ID, v1.ID, status, imported, Now(), Now())
		// an imported thread's comments came with it
		for i, author := range authors {
			mustExec(t, s, "INSERT INTO comments (id, thread_id, author_id, body, imported, created) VALUES (?, ?, ?, 'x', ?, ?)",
				id+"-"+string(rune('a'+i)), id, author, imported, Now())
		}
	}
	thread("t1", "open", 0, "owner")
	thread("t2", "open", 0, "owner", "claude-code")
	thread("t3", "open", 0, "owner", "codex", "owner")
	thread("t4", "resolved", 0, "owner")
	thread("t5", "open", 1, "owner")

	rows, err := s.ListAssets(t.Context(), AssetFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if got := slugs(rows); !slices.Equal(got, []string{"char-06", "plan", "char-07"}) {
		t.Fatalf("all assets = %v, want newest latest version first, archived left out", got)
	}
	f := rows[0]
	if f.Latest == nil || f.Latest.Number != 1 || f.LatestAuthor != "Claude Code" || f.LatestAuthorKind != "agent" || f.Status != "in_review" || f.Open != 4 || f.Awaiting != 2 {
		t.Fatalf("char-06 row = %+v (latest %+v)", f, f.Latest)
	}
	if p := rows[1]; p.Latest == nil || p.Latest.ID != p1.ID || p.LatestAuthor != "Codex" || p.Status != "approved" || p.Open != 0 || p.Awaiting != 0 {
		t.Fatalf("plan row = %+v", p)
	}
	if e := rows[2]; e.Latest != nil || e.Status != "" || e.LatestAuthor != "" {
		t.Fatalf("char-07 row (no versions) = %+v", e)
	}

	for _, c := range []struct {
		f    AssetFilter
		want []string
	}{
		{AssetFilter{Kind: "text"}, []string{"plan"}},
		{AssetFilter{Project: "/r/.git"}, []string{"char-06", "char-07"}},
		{AssetFilter{Query: "HERO"}, []string{"char-06", "plan", "char-07"}},
		{AssetFilter{Query: "07"}, []string{"char-07"}},
		{AssetFilter{Query: "%"}, nil},
		{AssetFilter{Waiting: true}, []string{"char-06"}},
		{AssetFilter{Limit: 2}, []string{"char-06", "plan"}},
	} {
		rows, err := s.ListAssets(t.Context(), c.f)
		if err != nil {
			t.Fatal(err)
		}
		if got := slugs(rows); !slices.Equal(got, c.want) {
			t.Errorf("ListAssets(%+v) = %v, want %v", c.f, got, c.want)
		}
	}
}

// What awaits the owner: the latest version that is not a draft while it
// has no verdict, and each open thread an agent wrote on last, whoever
// started it; nothing on an archived asset. The waiting filter keeps the
// assets with something for the owner.
func TestListAssetsAwaitingOwner(t *testing.T) {
	s := openTest(t)
	hero := mustAsset(t, s, Asset{Slug: "char-06", Kind: "image", Name: "Hero 06"})
	plan := mustAsset(t, s, Asset{Slug: "plan", Kind: "text", Name: "Plan"})
	seven := mustAsset(t, s, Asset{Slug: "char-07", Kind: "image", Name: "Hero 07"})
	v1 := mustVersion(t, s, Version{AssetID: hero.ID, AuthorID: "claude-code", Created: "2026-12-04T10:00:00.000Z"})
	p1 := mustVersion(t, s, Version{AssetID: plan.ID, AuthorID: "codex", Created: "2026-12-03T10:00:00.000Z"})
	mustVersion(t, s, Version{AssetID: plan.ID, AuthorID: "codex", Draft: true})
	must(t, s, func(tx *Tx) (Verdict, error) {
		return tx.AddVerdict(Verdict{VersionID: p1.ID, ReviewerID: "owner", Value: "approved"})
	})
	awaitingOwner := func() map[string]int {
		t.Helper()
		rows, err := s.ListAssets(t.Context(), AssetFilter{})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]int{}
		for _, r := range rows {
			out[r.Slug] = r.AwaitingOwner
		}
		return out
	}
	check := func(when string, want map[string]int, waiting []string) {
		t.Helper()
		if got := awaitingOwner(); !maps.Equal(got, want) {
			t.Errorf("%s: awaiting the owner %v, want %v", when, got, want)
		}
		rows, err := s.ListAssets(t.Context(), AssetFilter{Waiting: true})
		if err != nil {
			t.Fatal(err)
		}
		if got := slugs(rows); !slices.Equal(got, waiting) {
			t.Errorf("%s: waiting %v, want %v", when, got, waiting)
		}
	}
	check("v1 in review, the plan approved, its draft newer", map[string]int{"char-06": 1, "plan": 0, "char-07": 0}, []string{"char-06"})

	asked := newThread(t, s, v1, "owner", "the cap is too red")
	check("the owner asked", map[string]int{"char-06": 1, "plan": 0, "char-07": 0}, []string{"char-06"})
	reply(t, s, asked.ID, "claude-code", "redder or less red?")
	newThread(t, s, p1, "codex", "which ending?")
	check("the agents wrote last", map[string]int{"char-06": 2, "plan": 1, "char-07": 0}, []string{"char-06", "plan"})

	must(t, s, func(tx *Tx) (Verdict, error) {
		return tx.AddVerdict(Verdict{VersionID: v1.ID, ReviewerID: "owner", Value: "changes_requested"})
	})
	must(t, s, func(tx *Tx) (Thread, error) { return tx.SetResolved(asked.ID, "owner", true, 0) })
	check("a verdict on v1, its thread resolved", map[string]int{"char-06": 0, "plan": 1, "char-07": 0}, []string{"plan"})

	// archived: plan with the agent's thread, char-07 with a version in review
	mustVersion(t, s, Version{AssetID: seven.ID, AuthorID: "codex"})
	mustExec(t, s, "UPDATE assets SET archived = ? WHERE slug IN ('plan', 'char-07')", Now())
	for _, slug := range []string{"plan", "char-07"} {
		rows, err := s.ListAssets(t.Context(), AssetFilter{Slug: slug})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].AwaitingOwner != 0 {
			t.Errorf("the archived %s %+v awaits the owner", slug, rows)
		}
	}
}

// A checkout's code reviews, the one someone opened or acted on last first:
// TouchAsset (an open) and an event with an actor count, an event without
// one (a code version Spiffa recorded on a read) does not, and an event dated
// earlier (an import) moves nothing back.
func TestListAssetsOfACheckoutByActivity(t *testing.T) {
	s := openTest(t)
	code := func(slug, repo, created string) Asset {
		return mustAsset(t, s, Asset{Slug: slug, Kind: "code", Name: slug, Project: "/r/.git", CodeKey: slug, Created: created,
			Meta: json.RawMessage(`{"repo":"` + repo + `","gitDir":"/r/.git","items":[]}`)})
	}
	a := code("repo/a", "/r/wt-a", "2026-12-01T10:00:00.000Z")
	b := code("repo/b", "/r/wt-a", "2026-12-02T10:00:00.000Z")
	code("repo/c", "/r/wt-b", "2026-12-03T10:00:00.000Z")
	// not a code review, whatever its meta says
	mustAsset(t, s, Asset{Slug: "plan", Kind: "text", Name: "Plan", Meta: json.RawMessage(`{"repo":"/r/wt-a"}`)})
	list := func(f AssetFilter) []string {
		t.Helper()
		rows, err := s.ListAssets(t.Context(), f)
		if err != nil {
			t.Fatal(err)
		}
		return slugs(rows)
	}
	ofA := AssetFilter{Repo: "/r/wt-a", ByActivity: true}
	if got := list(ofA); !slices.Equal(got, []string{"repo/b", "repo/a"}) {
		t.Fatalf("the reviews of wt-a = %v, want the one made last first", got)
	}
	if got := list(AssetFilter{Repo: "/r/wt-b"}); !slices.Equal(got, []string{"repo/c"}) {
		t.Errorf("the reviews of wt-b = %v", got)
	}

	must(t, s, func(tx *Tx) (struct{}, error) { return struct{}{}, tx.TouchAsset(a.ID) })
	if got := list(ofA); !slices.Equal(got, []string{"repo/a", "repo/b"}) {
		t.Errorf("after opening repo/a again: %v", got)
	}
	tick()
	vb := mustVersion(t, s, Version{AssetID: b.ID})
	must(t, s, func(tx *Tx) (int64, error) {
		return tx.Emit(Event{Type: "version.published", AssetID: b.ID, VersionID: vb.ID})
	})
	if got := list(ofA); !slices.Equal(got, []string{"repo/a", "repo/b"}) {
		t.Errorf("after Spiffa recorded a version of repo/b: %v", got)
	}
	if got := list(AssetFilter{Repo: "/r/wt-a"}); !slices.Equal(got, []string{"repo/b", "repo/a"}) {
		t.Errorf("without ByActivity: %v, want the newest version first", got)
	}
	tick()
	newThread(t, s, vb, "owner", "why?")
	if got := list(ofA); !slices.Equal(got, []string{"repo/b", "repo/a"}) {
		t.Errorf("after a thread on repo/b: %v", got)
	}
	must(t, s, func(tx *Tx) (int64, error) {
		return tx.Emit(Event{Type: "comment.created", ActorID: "owner", AssetID: b.ID, At: "2026-01-01T00:00:00.000Z"})
	})
	if got := list(ofA); !slices.Equal(got, []string{"repo/b", "repo/a"}) {
		t.Errorf("after an event dated earlier on repo/b: %v", got)
	}
}

func slugs(rows []AssetRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.Slug)
	}
	return out
}

func TestListAssetsSearch(t *testing.T) {
	s := openTest(t)
	mustAsset(t, s, Asset{Slug: "props/cart", Kind: "model", Name: "KÄRRY", Description: "the farmer's hay wagon"})
	mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	sound := mustAsset(t, s, Asset{Slug: "engine", Kind: "audio", Name: "Engine"})
	v := mustVersion(t, s, Version{AssetID: sound.ID, Note: "Lower rumble at idle"})
	th := newThread(t, s, v, "owner", "The exhaust pops are too loud")
	barrow := mustAsset(t, s, Asset{Slug: "barrow", Kind: "model", Name: "Barrow"})
	tv := mustVersion(t, s, Version{AssetID: barrow.ID})
	gone := newThread(t, s, tv, "owner", "Väärä pyörä")
	must(t, s, func(tx *Tx) (Comment, error) {
		return tx.EditComment(th.Comments[0].ID, "owner", "The exhaust crackle is too loud")
	})
	must(t, s, func(tx *Tx) (struct{}, error) { return struct{}{}, tx.DeleteThread(gone.ID, "owner") })

	for q, want := range map[string][]string{
		"Kärry":    {"props/cart"}, // Unicode case folding on the name
		"kärr":     {"props/cart"},
		"ops/ca":   {"props/cart"}, // any part of the slug
		"wagon":    {"props/cart"}, // a word of the description
		"farmer":   {"props/cart"},
		"rumble":   {"engine"},  // a word of a version note
		"CRACKLE":  {"engine"},  // a comment body, as edited
		"pops":     nil,         // the body before the edit
		"pyörä":    nil,         // a deleted thread's comment
		"6":        {"char-06"}, // under three characters: the slug, name or description as written
		"06":       {"char-06"},
		"%":        nil,
		"\"x\" OR": nil, // FTS syntax is searched as text
		"--":       nil,
	} {
		rows, err := s.ListAssets(t.Context(), AssetFilter{Query: q})
		if err != nil {
			t.Errorf("ListAssets(%q): %v", q, err)
			continue
		}
		if got := slugs(rows); !slices.Equal(got, want) {
			t.Errorf("ListAssets(%q) = %v, want %v", q, got, want)
		}
	}
}

// SetAssetView keeps a saved view under the asset's meta.views by its key,
// as JSON, beside the meta's other keys; nil takes it away.
func TestSetAssetViewSavedViews(t *testing.T) {
	s := openTest(t)
	a := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06", Meta: json.RawMessage(`{"profile":"three"}`)})
	set := func(key string, v json.RawMessage) {
		t.Helper()
		if _, err := write(t, s, func(tx *Tx) (struct{}, error) { return struct{}{}, tx.SetAssetView(a.ID, key, v) }); err != nil {
			t.Fatalf("SetAssetView(%s, %s): %v", key, v, err)
		}
	}
	meta := func() string {
		t.Helper()
		got, err := s.AssetBySlug(t.Context(), "", "char-06")
		if err != nil {
			t.Fatal(err)
		}
		return string(got.Meta)
	}
	set("3", json.RawMessage(`{"camera":{"fov":28},"updated":"x"}`))
	set("7", json.RawMessage(`{"camera":{"fov":40},"updated":"y"}`))
	if got, want := meta(), `{"profile":"three","views":{"3":{"camera":{"fov":28},"updated":"x"},"7":{"camera":{"fov":40},"updated":"y"}}}`; got != want {
		t.Errorf("after two saves meta = %s, want %s", got, want)
	}
	set("3", json.RawMessage(`{"camera":{"fov":30},"updated":"z"}`))
	set("7", nil)
	if got, want := meta(), `{"profile":"three","views":{"3":{"camera":{"fov":30},"updated":"z"}}}`; got != want {
		t.Errorf("after a replace and a delete meta = %s, want %s", got, want)
	}
	if _, err := write(t, s, func(tx *Tx) (struct{}, error) { return struct{}{}, tx.SetAssetView("nope", "1", nil) }); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown asset: %v, want ErrNotFound", err)
	}
}

// A slug is looked up within a project: the same slug in two projects is
// ambiguous without one, and an alias leads only within its project.
func TestAssetBySlugIsPerProject(t *testing.T) {
	s := openTest(t)
	ensureProject(t, s, Project{ID: "P1", Main: "/x/one"})
	ensureProject(t, s, Project{ID: "P2", Main: "/x/two"})
	a2 := mustAsset(t, s, Asset{Slug: "a", Kind: "model", Name: "A", Project: "P2"})
	a1 := mustAsset(t, s, Asset{Slug: "old", Kind: "model", Name: "A", Project: "P1"})
	// a slug taken in another project is free in this one
	if _, err := write(t, s, func(tx *Tx) ([]SlugMove, error) { return tx.RenameSlug(a1.ID, "a", "owner") }); err != nil {
		t.Fatalf("renaming P1's old to a, which only P2 has: %v", err)
	}
	if got, err := s.AssetBySlug(t.Context(), "P1", "a"); err != nil || got.ID != a1.ID {
		t.Errorf("AssetBySlug(P1, a) = %s, %v; want P1's %s", got.ID, err, a1.ID)
	}
	if got, err := s.AssetBySlug(t.Context(), "P2", "a"); err != nil || got.ID != a2.ID {
		t.Errorf("AssetBySlug(P2, a) = %s, %v; want P2's %s", got.ID, err, a2.ID)
	}
	_, err := s.AssetBySlug(t.Context(), "", "a")
	amb, ok := errors.AsType[*AmbiguousError](err)
	if !ok || amb.Slug != "a" || !slices.Equal(amb.Projects, []string{"one", "two"}) || !errors.Is(err, ErrConflict) {
		t.Fatalf("AssetBySlug(\"\", a) = %v, want an *AmbiguousError naming one and two that is an ErrConflict", err)
	}
	if !strings.Contains(err.Error(), "one, two") {
		t.Errorf("the ambiguity reads %q, want it to list the projects' handles", err)
	}
	b := mustAsset(t, s, Asset{Slug: "b", Kind: "model", Name: "B", Project: "P1"})
	if got, err := s.AssetBySlug(t.Context(), "", "b"); err != nil || got.ID != b.ID {
		t.Errorf("AssetBySlug(\"\", b), b in P1 alone = %s, %v; want %s", got.ID, err, b.ID)
	}
	if got, err := s.AssetBySlug(t.Context(), "P1", "old"); err != nil || got.ID != a1.ID {
		t.Errorf("AssetBySlug(P1, old), an alias = %s, %v; want %s", got.ID, err, a1.ID)
	}
	if _, err := s.AssetBySlug(t.Context(), "P2", "old"); !errors.Is(err, ErrNotFound) {
		t.Errorf("P1's alias old from P2: %v, want ErrNotFound", err)
	}
	// P2 may take the slug that is an alias in P1
	if _, err := write(t, s, func(tx *Tx) ([]SlugMove, error) { return tx.RenameSlug(a2.ID, "old", "owner") }); err != nil {
		t.Errorf("renaming P2's a to old, an alias in P1 only: %v", err)
	}
}

// An asset in no project, as a page's upload or a publish with no folder
// makes it, is found from every project that has none of its slug; a
// project's own asset of that slug wins. The ambiguity of a lookup in any
// project names it as in no project.
func TestAssetInNoProjectIsFoundFromAProject(t *testing.T) {
	s := openTest(t)
	ensureProject(t, s, Project{ID: "P1", Main: "/x/one"})
	ensureProject(t, s, Project{ID: "P2", Main: "/x/two"})
	ref := mustAsset(t, s, Asset{Slug: "ref-x", Kind: "image", Name: "Ref"})
	for _, project := range []string{"", "P1", "P2"} {
		if got, err := s.AssetBySlug(t.Context(), project, "ref-x"); err != nil || got.ID != ref.ID {
			t.Errorf("AssetBySlug(%q, ref-x), ref-x in no project = %s, %v; want %s", project, got.ID, err, ref.ID)
		}
	}
	if _, err := write(t, s, func(tx *Tx) ([]SlugMove, error) { return tx.RenameSlug(ref.ID, "ref-y", "owner") }); err != nil {
		t.Fatal(err)
	}
	if got, err := s.AssetBySlug(t.Context(), "P1", "ref-x"); err != nil || got.ID != ref.ID {
		t.Errorf("AssetBySlug(P1, ref-x), an alias in no project = %s, %v; want %s", got.ID, err, ref.ID)
	}
	own := mustAsset(t, s, Asset{Slug: "ref-y", Kind: "image", Name: "P1's", Project: "P1"})
	if got, err := s.AssetBySlug(t.Context(), "P1", "ref-y"); err != nil || got.ID != own.ID {
		t.Errorf("AssetBySlug(P1, ref-y), P1 has its own = %s, %v; want P1's %s", got.ID, err, own.ID)
	}
	if got, err := s.AssetBySlug(t.Context(), "P2", "ref-y"); err != nil || got.ID != ref.ID {
		t.Errorf("AssetBySlug(P2, ref-y) = %s, %v; want the one in no project %s", got.ID, err, ref.ID)
	}
	_, err := s.AssetBySlug(t.Context(), "", "ref-y")
	if amb, ok := errors.AsType[*AmbiguousError](err); !ok || !slices.Equal(amb.Projects, []string{NoProject, "one"}) {
		t.Errorf("AssetBySlug(\"\", ref-y) = %v, want an *AmbiguousError naming %s and one", err, NoProject)
	}
}

func TestHandleFor(t *testing.T) {
	for _, c := range []struct{ name, main, want string }{
		{"", "/x/My Game", "my-game"},
		{"Atlas", "/x/y", "atlas"},
		{"", "/x/!!!", "project"},
		{"  Two  Words!", "/x/y", "two-words"},
		{"", "/x/" + strings.Repeat("ab", 30), strings.Repeat("ab", 20)},
	} {
		if got := HandleFor(c.name, c.main); got != c.want {
			t.Errorf("HandleFor(%q, %q) = %q, want %q", c.name, c.main, got, c.want)
		}
	}
}

// A handle taken by another project, or once had by one, gets -2, -3 and
// so on; a project given a new handle keeps leading from its old one.
func TestEnsureHandleSuffixesAndKeepsOld(t *testing.T) {
	s := openTest(t)
	p1 := ensureProject(t, s, Project{ID: "/a/game/.git", Main: "/a/game"})
	p2 := ensureProject(t, s, Project{ID: "/b/game/.git", Main: "/b/game"})
	if p1.Handle != "game" || p2.Handle != "game-2" {
		t.Fatalf("handles %q and %q, want game and game-2", p1.Handle, p2.Handle)
	}
	got := must(t, s, func(tx *Tx) (string, error) { return tx.EnsureHandle(p1.ID, "atlas") })
	if got != "atlas" {
		t.Fatalf("EnsureHandle(p1, atlas) = %q", got)
	}
	for handle, want := range map[string]string{"atlas": p1.ID, "game": p1.ID, "game-2": p2.ID} {
		if p, err := s.ProjectByHandle(t.Context(), handle); err != nil || p.ID != want {
			t.Errorf("ProjectByHandle(%s) = %s, %v; want %s", handle, p.ID, err, want)
		}
	}
	if p, _ := s.Project(t.Context(), p1.ID); p.Handle != "atlas" {
		t.Errorf("p1's handle %q, want atlas", p.Handle)
	}
	// p1's old handle game is still p1's: a third game gets game-3
	p3 := ensureProject(t, s, Project{ID: "/c/game/.git", Main: "/c/game"})
	if p3.Handle != "game-3" {
		t.Errorf("a third game's handle %q, want game-3", p3.Handle)
	}
	// asking again for the handle it has changes nothing
	if got := must(t, s, func(tx *Tx) (string, error) { return tx.EnsureHandle(p1.ID, "atlas") }); got != "atlas" {
		t.Errorf("EnsureHandle(p1, atlas) again = %q", got)
	}
	// going back to an old handle of its own takes it again
	if got := must(t, s, func(tx *Tx) (string, error) { return tx.EnsureHandle(p1.ID, "game") }); got != "game" {
		t.Errorf("EnsureHandle(p1, game), its old handle = %q", got)
	}
	if _, err := s.ProjectByHandle(t.Context(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("ProjectByHandle(nope): %v, want ErrNotFound", err)
	}
}

// The assets created before the projects migration ran are those an old
// address may name: by slug or by an alias, never one made after it.
func TestAssetsBeforeProjects(t *testing.T) {
	s := openTest(t)
	ensureProject(t, s, Project{ID: "P1", Main: "/x/one"})
	old := mustAsset(t, s, Asset{Slug: "a", Kind: "model", Name: "A", Created: "2020-01-01T00:00:00.000Z"})
	mustAsset(t, s, Asset{Slug: "a", Kind: "model", Name: "A", Project: "P1"})
	got, err := s.AssetsBeforeProjects(t.Context(), "a")
	if err != nil || len(got) != 1 || got[0].ID != old.ID {
		t.Fatalf("AssetsBeforeProjects(a) = %+v, %v; want the old one alone", got, err)
	}
	if _, err := write(t, s, func(tx *Tx) ([]SlugMove, error) { return tx.RenameSlug(old.ID, "b", "owner") }); err != nil {
		t.Fatal(err)
	}
	if got, err := s.AssetsBeforeProjects(t.Context(), "a"); err != nil || len(got) != 1 || got[0].ID != old.ID {
		t.Errorf("AssetsBeforeProjects(a), an alias now = %+v, %v; want the old one", got, err)
	}
	// an asset that took the slug after another's rename from it is the one the slug named
	// (as a database before projects could hold, written past CreateAsset's check)
	if _, err := s.write.ExecContext(t.Context(), `INSERT INTO assets (id, slug, kind, name, project, created, active)
		VALUES ('TOOK', 'a', 'model', 'A again', '', '2020-01-02T00:00:00.000Z', '2020-01-02T00:00:00.000Z')`); err != nil {
		t.Fatal(err)
	}
	if got, err := s.AssetsBeforeProjects(t.Context(), "a"); err != nil || len(got) != 1 || got[0].ID != "TOOK" {
		t.Errorf("AssetsBeforeProjects(a), a slug and another's alias = %+v, %v; want the slug's alone", got, err)
	}
	if got, err := s.AssetsBeforeProjects(t.Context(), "nope"); err != nil || len(got) != 0 {
		t.Errorf("AssetsBeforeProjects(nope) = %+v, %v; want none", got, err)
	}
}
