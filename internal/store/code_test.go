package store

import (
	"errors"
	"slices"
	"testing"
)

func TestVersionCommitsAndTheLatestCodeVersion(t *testing.T) {
	s := openTest(t)
	a := mustAsset(t, s, Asset{Slug: "repo/feat", Kind: "code", Name: "feat", CodeKey: "k1"})
	if v, err := s.LatestCodeVersion(t.Context(), a.ID); v != nil || err != nil {
		t.Fatalf("LatestCodeVersion without versions = %+v, %v", v, err)
	}
	v1 := mustVersion(t, s, Version{AssetID: a.ID})
	commits := []VersionCommit{
		{VersionID: v1.ID, Item: 1, Name: "top", Base: "feat", Head: "top", HeadSHA: "b2", Seen: "2026-12-08T10:00:00.000Z"},
		{VersionID: v1.ID, Item: 0, Name: "feat", Base: "main", Head: "feat", BaseSHA: "a1", HeadSHA: "a2", Seen: "2026-12-08T09:00:00.000Z"},
	}
	must(t, s, func(tx *Tx) (struct{}, error) { return struct{}{}, tx.AddVersionCommits(commits) })
	got, err := s.VersionCommits(t.Context(), v1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []VersionCommit{commits[1], commits[0]}) {
		t.Errorf("VersionCommits = %+v, want both in item order", got)
	}
	if _, err := write(t, s, func(tx *Tx) (struct{}, error) { return struct{}{}, tx.AddVersionCommits(commits[:1]) }); err == nil {
		t.Error("an item was recorded twice for a version")
	}

	// a newer draft, or a newer version without commits, is not the latest code version
	mustVersion(t, s, Version{AssetID: a.ID})
	draft := mustVersion(t, s, Version{AssetID: a.ID, Draft: true})
	must(t, s, func(tx *Tx) (struct{}, error) {
		return struct{}{}, tx.AddVersionCommits([]VersionCommit{{VersionID: draft.ID, HeadSHA: "c", Seen: Now()}})
	})
	if latest := must(t, s, func(tx *Tx) (*Version, error) { return tx.LatestCodeVersion(a.ID) }); latest == nil || latest.ID != v1.ID {
		t.Errorf("(*Tx).LatestCodeVersion = %+v, want v1", latest)
	}
	if latest, err := s.LatestCodeVersion(t.Context(), a.ID); err != nil || latest == nil || latest.ID != v1.ID {
		t.Errorf("LatestCodeVersion = %+v, %v; want v1", latest, err)
	}
}

func TestAssetByCodeKeyAndFreeSlug(t *testing.T) {
	s := openTest(t)
	a := mustAsset(t, s, Asset{Slug: "repo/feat", Kind: "code", Name: "feat", CodeKey: "k1", Archived: Now()})
	mustAsset(t, s, Asset{Slug: "repo/feat-2", Kind: "code", Name: "feat", CodeKey: "k2"})
	mustAsset(t, s, Asset{Slug: "repo/feat-4", Kind: "code", Name: "feat", CodeKey: "k4"})
	if got := must(t, s, func(tx *Tx) (Asset, error) { return tx.AssetByCodeKey("", "k1") }); got.ID != a.ID {
		t.Errorf("AssetByCodeKey(k1) = %+v, want the archived %s", got, a.Slug)
	}
	if _, err := write(t, s, func(tx *Tx) (Asset, error) { return tx.AssetByCodeKey("", "k3") }); !errors.Is(err, ErrNotFound) {
		t.Errorf("AssetByCodeKey(k3) = %v, want ErrNotFound", err)
	}
	for base, want := range map[string]string{"repo/feat": "repo/feat-3", "repo/main": "repo/main", "repo/feat-2": "repo/feat-2-2"} {
		if got := must(t, s, func(tx *Tx) (string, error) { return tx.FreeSlug("", base) }); got != want {
			t.Errorf("FreeSlug(%s) = %s, want %s", base, got, want)
		}
	}
}

func TestArchiveAsset(t *testing.T) {
	s := openTest(t)
	a := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	mustAsset(t, s, Asset{Slug: "char-07", Kind: "model", Name: "Hero 07"})
	for range 2 {
		must(t, s, func(tx *Tx) (struct{}, error) { return struct{}{}, tx.ArchiveAsset(a.ID, "owner") })
	}
	if got, _ := s.AssetBySlug(t.Context(), "", "char-06"); got.Archived == "" {
		t.Error("char-06 is not archived")
	}
	events, err := s.EventsAfter(t.Context(), 0, Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Type != "asset.archived" || events[0].AssetID != a.ID || events[0].ActorID != "owner" {
		t.Errorf("events = %+v, want one asset.archived by the owner", events)
	}
	if _, err := write(t, s, func(tx *Tx) (struct{}, error) { return struct{}{}, tx.ArchiveAsset("nope", "owner") }); !errors.Is(err, ErrNotFound) {
		t.Errorf("archiving an unknown asset: %v", err)
	}

	// the list leaves it out, unless it is asked for by its slug
	for _, c := range []struct {
		f    AssetFilter
		want []string
	}{
		{AssetFilter{}, []string{"char-07"}},
		{AssetFilter{Slug: "char-06"}, []string{"char-06"}},
		{AssetFilter{Slug: "char-07"}, []string{"char-07"}},
		{AssetFilter{Slug: "char-06", Kind: "text"}, nil},
		{AssetFilter{Slug: "hero"}, nil},
	} {
		rows, err := s.ListAssets(t.Context(), c.f)
		if err != nil {
			t.Fatal(err)
		}
		if got := slugs(rows); !slices.Equal(got, c.want) {
			t.Errorf("ListAssets(%+v) = %v, want %v", c.f, got, c.want)
		}
	}

	// unarchived, it is back in the list; a second unarchive changes nothing
	for range 2 {
		must(t, s, func(tx *Tx) (struct{}, error) { return struct{}{}, tx.UnarchiveAsset(a.ID, "claude-code") })
	}
	if got, _ := s.AssetBySlug(t.Context(), "", "char-06"); got.Archived != "" {
		t.Errorf("char-06 is still archived at %s", got.Archived)
	}
	if rows, err := s.ListAssets(t.Context(), AssetFilter{}); err != nil || !slices.Equal(slices.Sorted(slices.Values(slugs(rows))), []string{"char-06", "char-07"}) {
		t.Errorf("ListAssets after unarchiving = %v, %v", slugs(rows), err)
	}
	if events, err = s.EventsAfter(t.Context(), events[0].ID, Scope{}, 0); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Type != "asset.unarchived" || events[0].AssetID != a.ID || events[0].ActorID != "claude-code" {
		t.Errorf("events = %+v, want one asset.unarchived by Claude Code", events)
	}
	if _, err := write(t, s, func(tx *Tx) (struct{}, error) { return struct{}{}, tx.UnarchiveAsset("nope", "owner") }); !errors.Is(err, ErrNotFound) {
		t.Errorf("unarchiving an unknown asset: %v", err)
	}
}

// A slug that is an alias (the old slug of a renamed asset) is not free:
// FreeSlug passes it by, so the code review it names can be made.
func TestFreeSlugPassesAnAlias(t *testing.T) {
	s := openTest(t)
	const p = "/x/repo/.git"
	root := mustAsset(t, s, Asset{Slug: "repo", Kind: "image", Name: "r", Project: p})
	mustAsset(t, s, Asset{Slug: "repo/feat", Kind: "image", Name: "part", Project: p})
	if _, err := write(t, s, func(tx *Tx) ([]SlugMove, error) { return tx.RenameSlug(root.ID, "other", "owner") }); err != nil {
		t.Fatal(err)
	}
	slug := must(t, s, func(tx *Tx) (string, error) { return tx.FreeSlug(p, "repo/feat") })
	if slug != "repo/feat-2" {
		t.Errorf("FreeSlug(repo/feat) = %q, want repo/feat-2", slug)
	}
	if _, err := write(t, s, func(tx *Tx) (Asset, error) {
		return tx.CreateAsset(Asset{Slug: slug, Kind: "code", Name: "c", Project: p, CodeKey: "k"})
	}); err != nil {
		t.Errorf("CreateAsset(code %s) = %v", slug, err)
	}
}
