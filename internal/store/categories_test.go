package store

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/spiffa/spiffa/internal/assetsfile"
)

func TestCheckCategory(t *testing.T) {
	for _, c := range []struct {
		category string
		ok       bool
	}{
		{"environment/trees", true},
		{"", true},
		{"characters/heroes", true},
		{"a/b/c/d", true},
		{"Env", false},
		{"a//b", false},
		{"a/b/c/d/e", false},
		{"-a", false},
		{"a-", false},
		{"a--b", false},
		{"a/", false},
		{"env_trees", false},
		{strings.Repeat("a", 80), true},
		{strings.Repeat("a", 81), false},
	} {
		err := assetsfile.CheckCategory(c.category)
		if c.ok {
			if err != nil {
				t.Errorf("CheckCategory(%q) = %v, want nil", c.category, err)
			}
			continue
		}
		want := `category "` + c.category + `": use lowercase words of letters, digits and '-', joined by '/', at most 4 levels, such as environment/trees`
		if err == nil || err.Error() != want {
			t.Errorf("CheckCategory(%q) = %v, want %s", c.category, err, want)
		}
	}
}

// setCategory runs SetCategory in a write.
func setCategory(s *Store, t *testing.T, assetID, category, by string) (bool, error) {
	return write(t, s, func(tx *Tx) (bool, error) { return tx.SetCategory(assetID, category, by) })
}

// eventsOf returns the asset's events of type typ.
func eventsOf(t *testing.T, s *Store, assetID, typ string) []Event {
	t.Helper()
	all, err := s.EventsAfter(t.Context(), 0, Scope{AssetID: assetID}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []Event
	for _, e := range all {
		if e.Type == typ {
			out = append(out, e)
		}
	}
	return out
}

// A set records one asset.category event with what was and what is; the
// same set again changes nothing and records none.
func TestSetCategoryEvent(t *testing.T) {
	s := openTest(t)
	a := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Char 06"})
	if changed, err := setCategory(s, t, a.ID, "characters/heroes", "claude-code"); err != nil || !changed {
		t.Fatalf("SetCategory = %v, %v; want true", changed, err)
	}
	if changed, err := setCategory(s, t, a.ID, "characters/heroes", "claude-code"); err != nil || changed {
		t.Fatalf("SetCategory again = %v, %v; want false", changed, err)
	}
	got, err := s.AssetBySlug(t.Context(), "", "char-06")
	if err != nil || got.Category != "characters/heroes" {
		t.Fatalf("the asset = %+v, %v; want category characters/heroes", got, err)
	}
	events := eventsOf(t, s, a.ID, "asset.category")
	if len(events) != 1 || events[0].ActorID != "claude-code" || !jsonSame(t, events[0].Payload, `{"before":"","after":"characters/heroes"}`) {
		t.Fatalf("the asset.category events = %+v", events)
	}
	// the file's set has no actor
	if changed, err := setCategory(s, t, a.ID, "", ""); err != nil || !changed {
		t.Fatalf("SetCategory to none = %v, %v", changed, err)
	}
	events = eventsOf(t, s, a.ID, "asset.category")
	if len(events) != 2 || events[1].ActorID != "" || !jsonSame(t, events[1].Payload, `{"before":"characters/heroes","after":""}`) {
		t.Fatalf("the asset.category events = %+v", events)
	}
	if _, err := setCategory(s, t, a.ID, "Env", "claude-code"); !errors.Is(err, ErrInvalid) {
		t.Errorf("SetCategory Env = %v, want ErrInvalid", err)
	}
}

// A new part is refused a category of its own, with the part words.
func TestCreateAssetRefusesPartCategory(t *testing.T) {
	s := openTest(t)
	mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Char 06"})
	_, err := write(t, s, func(tx *Tx) (Asset, error) {
		return tx.CreateAsset(Asset{Slug: "char-06/head", Kind: "model", Name: "Head", Category: "characters/heroes"})
	})
	if want := "char-06/head is a part: it shows char-06's category; set it on char-06"; !errors.Is(err, ErrInvalid) || err.Error() != want {
		t.Fatalf("CreateAsset of a part with a category = %v, want %q", err, want)
	}
}

// listed returns the listed rows by slug.
func listed(t *testing.T, s *Store, f AssetFilter) map[string]AssetRow {
	t.Helper()
	rows, err := s.ListAssets(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]AssetRow{}
	for _, r := range rows {
		out[r.Slug] = r
	}
	return out
}

// A part shows its root's category, follows it when it changes, and is
// never given its own.
func TestPartShowsRootCategory(t *testing.T) {
	s := openTest(t)
	root := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Char 06"})
	part := mustAsset(t, s, Asset{Slug: "char-06/head", Kind: "model", Name: "Head"})
	if _, err := setCategory(s, t, root.ID, "characters/heroes", "claude-code"); err != nil {
		t.Fatal(err)
	}
	rows := listed(t, s, AssetFilter{})
	if got := rows["char-06/head"]; got.Category != "characters/heroes" || got.Asset.Category != "" {
		t.Errorf("the part lists with category %q (own %q), want characters/heroes (own none)", got.Category, got.Asset.Category)
	}
	if got := rows["char-06"]; got.Category != "characters/heroes" {
		t.Errorf("the root lists with category %q, want characters/heroes", got.Category)
	}
	if _, err := setCategory(s, t, root.ID, "environment/props", "claude-code"); err != nil {
		t.Fatal(err)
	}
	if got := listed(t, s, AssetFilter{Category: "environment"}); len(got) != 2 {
		t.Errorf("the filter environment after the change lists %v, want char-06 and its part", got)
	}
	_, err := setCategory(s, t, part.ID, "characters/heroes", "claude-code")
	if want := "char-06/head is a part: it shows char-06's category; set it on char-06"; !errors.Is(err, ErrInvalid) || err.Error() != want {
		t.Errorf("SetCategory on the part = %v, want %s", err, want)
	}
	// a code review's slug is no part
	code := mustAsset(t, s, Asset{Slug: "repo/feat-x", Kind: "code", Name: "feat-x", CodeKey: "k1"})
	if changed, err := setCategory(s, t, code.ID, "tools", "claude-code"); err != nil || !changed {
		t.Errorf("SetCategory on a code review = %v, %v", changed, err)
	}
}

// A filter keeps the category and those under it, never a category that
// only starts with the same letters.
func TestFilterByCategoryPrefix(t *testing.T) {
	s := openTest(t)
	for slug, category := range map[string]string{"lamp": "environment/trees", "old-lamp": "environment", "char-06": "environmental", "char-07": ""} {
		a := mustAsset(t, s, Asset{Slug: slug, Kind: "image", Name: slug})
		if category != "" {
			if _, err := setCategory(s, t, a.ID, category, "claude-code"); err != nil {
				t.Fatal(err)
			}
		}
	}
	var got []string
	for slug := range listed(t, s, AssetFilter{Category: "environment"}) {
		got = append(got, slug)
	}
	if want := []string{"lamp", "old-lamp"}; !sameSet(got, want) {
		t.Errorf("the filter environment keeps %v, want %v", got, want)
	}
	if got := listed(t, s, AssetFilter{Category: "environment/trees"}); len(got) != 1 || got["lamp"].ID == "" {
		t.Errorf("the filter environment/trees keeps %v, want lamp", got)
	}
	if got := listed(t, s, AssetFilter{}); len(got) != 4 {
		t.Errorf("no filter keeps %d, want 4", len(got))
	}
}

// sameSet tells whether a and b hold the same strings.
func sameSet(a, b []string) bool {
	m := map[string]int{}
	for _, s := range a {
		m[s]++
	}
	for _, s := range b {
		m[s]--
	}
	for _, n := range m {
		if n != 0 {
			return false
		}
	}
	return len(a) == len(b)
}

// renameSlug runs RenameSlug in a write.
func renameSlug(t *testing.T, s *Store, assetID, to string) ([]SlugMove, error) {
	return write(t, s, func(tx *Tx) ([]SlugMove, error) { return tx.RenameSlug(assetID, to, "owner") })
}

// aliases returns the alias table as slug → asset id.
func aliases(t *testing.T, s *Store) map[string]string {
	t.Helper()
	rows, err := s.read.QueryContext(t.Context(), "SELECT slug, asset_id FROM asset_aliases")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var slug, id string
		if err := rows.Scan(&slug, &id); err != nil {
			t.Fatal(err)
		}
		out[slug] = id
	}
	return out
}

// Renaming an asset renames its parts with it, and the old slugs lead to
// them.
func TestRenameSlugMovesParts(t *testing.T) {
	s := openTest(t)
	root := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Char 06"})
	head := mustAsset(t, s, Asset{Slug: "char-06/head", Kind: "model", Name: "Head"})
	eyes := mustAsset(t, s, Asset{Slug: "char-06/head/eyes", Kind: "image", Name: "Eyes"})
	other := mustAsset(t, s, Asset{Slug: "char-060", Kind: "model", Name: "Char 060"})
	moves, err := renameSlug(t, s, root.ID, "char-07")
	if err != nil {
		t.Fatal(err)
	}
	want := []SlugMove{{"char-06", "char-07"}, {"char-06/head", "char-07/head"}, {"char-06/head/eyes", "char-07/head/eyes"}}
	if !reflect.DeepEqual(moves, want) {
		t.Errorf("RenameSlug = %+v, want %+v", moves, want)
	}
	for slug, id := range map[string]string{"char-07": root.ID, "char-07/head": head.ID, "char-07/head/eyes": eyes.ID, "char-060": other.ID,
		"char-06": root.ID, "char-06/head": head.ID, "char-06/head/eyes": eyes.ID} {
		if got, err := s.AssetBySlug(t.Context(), "", slug); err != nil || got.ID != id {
			t.Errorf("AssetBySlug(%s) = %+v, %v; want %s", slug, got, err, id)
		}
	}
	if got, err := s.AssetBySlug(t.Context(), "", "char-06/head"); err != nil || got.Slug != "char-07/head" {
		t.Errorf("AssetBySlug(char-06/head) = %+v, %v; want char-07/head", got, err)
	}
	for slug, want := range map[string]struct {
		current string
		renamed bool
	}{"char-06": {"char-07", true}, "char-06/head": {"char-07/head", true}, "char-07": {"char-07", false}} {
		current, renamed, err := s.CurrentSlug(t.Context(), "", slug)
		if err != nil || current != want.current || renamed != want.renamed {
			t.Errorf("CurrentSlug(%s) = %s, %v, %v; want %+v", slug, current, renamed, err, want)
		}
	}
	if _, _, err := s.CurrentSlug(t.Context(), "", "nothing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("CurrentSlug(nothing) = %v, want ErrNotFound", err)
	}
	events := eventsOf(t, s, root.ID, "asset.slug")
	if len(events) != 1 || events[0].ActorID != "owner" || !jsonSame(t, events[0].Payload,
		`{"from":"char-06","to":"char-07","parts":[{"from":"char-06/head","to":"char-07/head"},{"from":"char-06/head/eyes","to":"char-07/head/eyes"}]}`) {
		t.Errorf("the asset.slug events = %+v", events)
	}
	if n := len(eventsOf(t, s, head.ID, "asset.slug")); n != 0 {
		t.Errorf("the part has %d asset.slug events, want none", n)
	}

	// the refusals
	code := mustAsset(t, s, Asset{Slug: "repo/feat-x", Kind: "code", Name: "feat-x", CodeKey: "k1"})
	for _, c := range []struct {
		assetID, to, want string
		is                error
	}{
		{root.ID, "char-060", "char-060 is taken by an asset", ErrConflict},
		{head.ID, "head", "char-07/head is a part: rename char-07, and its parts follow", ErrInvalid},
		{code.ID, "feat-y", "a code review is named by its branches: it cannot be renamed", ErrInvalid},
		{root.ID, "char-07", "char-07 has that slug already", ErrInvalid},
		{root.ID, "chars/char-07", `rename to a flat slug: "/" names a part`, ErrInvalid},
	} {
		if _, err := renameSlug(t, s, c.assetID, c.to); !errors.Is(err, c.is) || err.Error() != c.want {
			t.Errorf("RenameSlug to %s = %v, want %s", c.to, err, c.want)
		}
	}
	if _, err := renameSlug(t, s, root.ID, "Char"); !errors.Is(err, ErrInvalid) {
		t.Errorf("RenameSlug to Char = %v, want ErrInvalid", err)
	}
	// a part's new slug taken by another asset refuses the whole rename
	mustAsset(t, s, Asset{Slug: "char-08/head", Kind: "image", Name: "Loose head"})
	if _, err := renameSlug(t, s, root.ID, "char-08"); !errors.Is(err, ErrConflict) || err.Error() != "char-08/head is taken by an asset" {
		t.Errorf("RenameSlug onto a taken part slug = %v", err)
	}
	if got, err := s.AssetBySlug(t.Context(), "", "char-07/head"); err != nil || got.ID != head.ID {
		t.Errorf("after the refusal char-07/head = %+v, %v", got, err)
	}
}

// An old slug is never a new asset's, nor another asset's by a rename.
func TestAliasIsNoNewSlug(t *testing.T) {
	s := openTest(t)
	root := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Char 06"})
	if _, err := renameSlug(t, s, root.ID, "char-07"); err != nil {
		t.Fatal(err)
	}
	want := "char-06 was the slug of char-07 before a rename, and still leads there"
	_, err := write(t, s, func(tx *Tx) (Asset, error) { return tx.CreateAsset(Asset{Slug: "char-06", Kind: "model", Name: "New"}) })
	if !errors.Is(err, ErrConflict) || err.Error() != want {
		t.Errorf("CreateAsset(char-06) = %v, want %s", err, want)
	}
	lamp := mustAsset(t, s, Asset{Slug: "lamp", Kind: "model", Name: "Lamp"})
	if _, err := renameSlug(t, s, lamp.ID, "char-06"); !errors.Is(err, ErrConflict) || err.Error() != want {
		t.Errorf("RenameSlug(lamp, char-06) = %v, want %s", err, want)
	}
}

// Renaming back to an old slug takes that alias away and leaves the one
// just left.
func TestRenameBackDropsAlias(t *testing.T) {
	s := openTest(t)
	root := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Char 06"})
	if _, err := renameSlug(t, s, root.ID, "char-07"); err != nil {
		t.Fatal(err)
	}
	if _, err := renameSlug(t, s, root.ID, "char-06"); err != nil {
		t.Fatal(err)
	}
	if got := aliases(t, s); !reflect.DeepEqual(got, map[string]string{"char-07": root.ID}) {
		t.Errorf("the aliases = %v, want char-07 only", got)
	}
	if current, renamed, err := s.CurrentSlug(t.Context(), "", "char-07"); err != nil || current != "char-06" || !renamed {
		t.Errorf("CurrentSlug(char-07) = %s, %v, %v", current, renamed, err)
	}
}

// MoveEntry passes one asset's entry id to another that has none.
func TestMoveEntry(t *testing.T) {
	s := openTest(t)
	keeper := mustAsset(t, s, Asset{Slug: "lamp", Kind: "model", Name: "Lamp"})
	old := mustAsset(t, s, Asset{Slug: "old-lamp", Kind: "model", Name: "Old lamp"})
	const entry = "8f0c2a4e-5b6d-4e7f-9a1b-2c3d4e5f6a7b"
	move := func(from, to string) error {
		return s.Write(t.Context(), func(tx *Tx) error { return tx.MoveEntry(from, to) })
	}
	if err := move(old.ID, keeper.ID); !errors.Is(err, ErrInvalid) || err.Error() != "old-lamp carries no assets.json entry" {
		t.Errorf("MoveEntry from none = %v", err)
	}
	mustExec(t, s, "UPDATE assets SET entry_id = ? WHERE id IN (?, ?)", entry, old.ID, keeper.ID)
	if err := move(old.ID, keeper.ID); !errors.Is(err, ErrConflict) || err.Error() != "lamp carries an assets.json entry already" {
		t.Errorf("MoveEntry onto one = %v", err)
	}
	mustExec(t, s, "UPDATE assets SET entry_id = NULL WHERE id = ?", keeper.ID)
	if err := move(old.ID, keeper.ID); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{keeper.ID: entry, old.ID: ""} {
		if got, err := s.AssetByID(t.Context(), id); err != nil || got.EntryID != want {
			t.Errorf("the entry of %s = %q, %v; want %q", got.Slug, got.EntryID, err, want)
		}
	}
}

// 00051 keeps every asset with no category and every request, lets rename
// requests be filed, and its Down takes them away with the rest.
func TestMigration51(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	s, err := open(home, migrationsBefore(t, "00051"))
	if err != nil {
		t.Fatal(err)
	}
	// an asset and a request as the code before 00051 wrote them
	a := oldAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Char 06"})
	mustExec(t, s, `INSERT INTO requests (id, kind, target, asset_id, reason, status, requested_by, session, created)
		VALUES ('r1', 'archive', ?, ?, 'old round', 'pending', 'claude-code', 's1', '2026-12-10T10:00:00.000Z')`, "archive:"+a.ID, a.ID)
	s.Close()

	s, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err := s.AssetBySlug(t.Context(), "", "char-06"); err != nil || got.ID != a.ID || got.Category != "" {
		t.Errorf("the asset after 00051 = %+v, %v", got, err)
	}
	if got, err := s.Request(t.Context(), "r1"); err != nil || got.Kind != "archive" || got.Status != "pending" || got.AssetSlug != "char-06" {
		t.Errorf("the request after 00051 = %+v, %v", got, err)
	}
	input, _ := json.Marshal(map[string]string{"to": "char-07"})
	r, _ := fileRequest(t, s, Request{Kind: "rename", Target: "rename:" + a.ID, AssetID: a.ID, Input: input, RequestedBy: "claude-code"})
	if r.Kind != "rename" {
		t.Errorf("a rename request after 00051 = %+v", r)
	}
	if _, err := renameSlug(t, s, a.ID, "char-07"); err != nil {
		t.Fatal(err)
	}

	// Down to the migration before it
	p, err := goose.NewProvider(goose.DialectSQLite3, s.write, migrations, goose.WithDisableGlobalRegistry(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(t.Context(), 50); err != nil {
		t.Fatal(err)
	}
	var kinds []string
	rows, err := s.write.QueryContext(t.Context(), "SELECT kind FROM requests ORDER BY kind")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			t.Fatal(err)
		}
		kinds = append(kinds, k)
	}
	rows.Close()
	if !reflect.DeepEqual(kinds, []string{"archive"}) {
		t.Errorf("the requests after Down = %v, want the archive one", kinds)
	}
	var columns, tables int
	if err := s.write.QueryRowContext(t.Context(), "SELECT count(*) FROM pragma_table_info('assets') WHERE name = 'category'").Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if err := s.write.QueryRowContext(t.Context(), "SELECT count(*) FROM sqlite_schema WHERE name IN ('asset_aliases', 'assets_by_category')").Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if columns != 0 || tables != 0 {
		t.Errorf("after Down: %d category columns, %d alias tables or category indexes; want none", columns, tables)
	}
}
