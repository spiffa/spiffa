package service_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// idOldLamp is old-lamp's entry id in the rename tests; char-06's and
// lamp's are the category tests' idChar06 and idLamp.
const idOldLamp = "0193a4f0-0000-7000-8000-000000000207"

// rename renames an asset as the owner, or fails the test.
func rename(t *testing.T, svc *service.Service, in service.RenameInput) api.Renamed {
	t.Helper()
	got, err := svc.Rename(t.Context(), owner, "", in)
	if err != nil {
		t.Fatalf("renaming %+v: %v", in, err)
	}
	return got
}

// slashAsset is an asset with a slash slug made before the slash rule, in
// project, which no check refuses now: as an agent made props/lamp once.
func slashAsset(t *testing.T, st *store.Store, slug, project string) store.Asset {
	t.Helper()
	var a store.Asset
	err := st.Write(t.Context(), func(tx *store.Tx) error {
		var err error
		a, err = tx.CreateAsset(store.Asset{Slug: slug, Kind: "model", Name: slug, Project: project, CreatedBy: agent.Principal.ID})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// refusedWith checks that err is a kind error with the words want.
func refusedWith(t *testing.T, what string, err, kind error, want string) {
	t.Helper()
	if !errors.Is(err, kind) || err.Error() != want {
		t.Errorf("%s: %v, want %v %q", what, err, kind, want)
	}
}

// A new asset whose slug has a '/' is made only as a part of an asset
// there is; code reviews are named by their branches and never refused.
func TestNewSlashSlugNeedsParent(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	glb := writeFile(t, t.TempDir(), "lamp.glb", "glTF lamp")
	_, err := svc.Publish(ctx, agent, "", "props/lamp", service.PublishInput{Kind: "model", Files: []service.FileInput{{Path: glb, Role: "model"}}})
	refusedWith(t, "a new props/lamp", err, store.ErrInvalid, `slug props/lamp: "/" makes it a part of props, which is no asset. `+
		`Give a flat slug, such as props-lamp, and group it with a category: spiffa publish --category props, or category in publish_version`)
	_, err = svc.EnsureAsset(ctx, agent, service.AssetInput{Slug: "props/x/lamp", Kind: "model"})
	refusedWith(t, "a new props/x/lamp", err, store.ErrInvalid, `slug props/x/lamp: "/" makes it a part of props/x, which is no asset. `+
		`Give a flat slug, such as props-x-lamp, and group it with a category: spiffa publish --category props/x, or category in publish_version`)

	publishImage(t, svc, "char-06", "")
	publishImage(t, svc, "char-06/head", "")
	if got := listed(t, svc, service.AssetQuery{}); !slices.Contains(got, "char-06/head") {
		t.Errorf("the list after publishing char-06/head = %v", got)
	}

	r, plan, _ := planRepo(t)
	_, err = svc.Publish(ctx, agent, "", "docs/plan", service.PublishInput{Git: &service.GitTextInput{Path: plan}})
	refusedWith(t, "a new git text docs/plan", err, store.ErrInvalid, `slug docs/plan: "/" makes it a part of docs, which is no asset. `+
		`Give a flat slug, such as docs-plan, and group it with a category: spiffa publish --category docs, or category in publish_version`)

	r.Git("checkout", "-q", "-b", "feat")
	r.Commit("a.txt", "a\n", "a")
	if sum := openCode(t, svc, r.Dir, item("main", "feat")); !bytes.ContainsRune([]byte(sum.Slug), '/') {
		t.Errorf("the code review's slug = %q, want one with '/'", sum.Slug)
	}
}

// The owner's rename is made at once: the asset and its parts take the new
// slug, and everything on them reads the same through the new slug and the
// old one.
func TestOwnerRenames(t *testing.T) {
	svc, st := newService(t)
	ctx := t.Context()
	r, project := assetsProject(t, svc)
	model := func(slug string) {
		t.Helper()
		publish(t, svc, agent, slug, service.PublishInput{Kind: "model", Folder: r.Dir, LOD: bodyLevels(),
			Files: []service.FileInput{{Path: bodiesFile(t), Role: "model"}}})
	}
	model("char-06")
	model("char-06")
	model("char-06/head")
	publishImage(t, svc, "concept-06", "")
	writeAssets(t, r.Dir, entry(idChar06, "char-06", "wip", 0))
	syncProject(t, svc, project)
	th := newThread(t, svc, owner, "char-06", "Too yellow")
	if _, err := svc.AddVerdict(ctx, owner, "", "char-06", 1, service.VerdictInput{Value: "approved"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Link(ctx, agent, "", service.LinkInput{From: "char-06", To: "concept-06", Type: "made_from"}); err != nil {
		t.Fatal(err)
	}
	before := getAsset(t, svc, "char-06")

	got := rename(t, svc, service.RenameInput{Asset: "char-06", To: "char-07"})
	want := api.Renamed{Slug: "char-07", From: "char-06", Parts: []api.SlugMove{{From: "char-06/head", To: "char-07/head"}},
		Message: "assets.json still names its entry char-06: rename it there in your branch if it should match"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the owner's rename = %+v, want %+v", got, want)
	}
	if all, err := svc.Requests(ctx, "all"); err != nil || len(all) != 0 {
		t.Errorf("requests after the owner's rename: %+v, %v", all, err)
	}
	if got := listed(t, svc, service.AssetQuery{}); !slices.Contains(got, "char-07") || !slices.Contains(got, "char-07/head") ||
		slices.Contains(got, "char-06") || slices.Contains(got, "char-06/head") {
		t.Errorf("the list after the rename = %v", got)
	}

	for _, slug := range []string{"char-07", "char-06"} {
		d := getAsset(t, svc, slug)
		renamedFrom := map[string]string{"char-07": "", "char-06": "char-06"}[slug]
		if d.Slug != "char-07" || d.RenamedFrom != renamedFrom || d.EntryID != idChar06 || d.EntryName != "char-06" ||
			d.Approved == nil || *d.Approved != 1 || len(d.Versions) != len(before.Versions) || len(d.Links) != 1 ||
			d.Links[0].From != "char-07" || d.Links[0].To != "concept-06" || d.URL != api.AssetURL(testConfig.URL(), d.Handle, "char-07", 0) {
			t.Errorf("GetAsset(%s) = %+v", slug, d)
		}
		if threads := threadsOf(t, svc, slug); len(threads) != 1 || threads[0].ID != th.ID {
			t.Errorf("the threads of %s = %+v", slug, threads)
		}
		set, err := svc.Levels(ctx, "", slug, 2)
		if err != nil || set.Source != "registered" || !slices.Equal(keys(set), []string{"model", "lod:far"}) {
			t.Errorf("the levels of %s v2 = %+v, %v", slug, set, err)
		}
		if part := getAsset(t, svc, slug+"/head"); part.Slug != "char-07/head" || len(part.Versions) != 1 {
			t.Errorf("GetAsset(%s/head) = %+v", slug, part)
		}
	}
	// an old slug in a call answers with the slug the asset has now
	sum, err := svc.EnsureAsset(ctx, agent, service.AssetInput{Slug: "char-06"})
	if err != nil || sum.Slug != "char-07" {
		t.Errorf("EnsureAsset(char-06) = %+v, %v", sum, err)
	}
	if a := assetOf(t, st, "char-07"); a.EntryID != idChar06 {
		t.Errorf("char-07's entry = %q, want %s", a.EntryID, idChar06)
	}
	// an entry named as the new slug leaves no message
	if got := rename(t, svc, service.RenameInput{Asset: "char-07", To: "char-06"}); got.Message != "" || got.Slug != "char-06" {
		t.Errorf("renaming back = %+v, want no message", got)
	}
}

// An agent's rename is a request for the owner to allow; another ask for
// the asset replaces it.
func TestAgentRenameIsARequest(t *testing.T) {
	svc, st := newService(t)
	ctx := t.Context()
	slashAsset(t, st, "props/lamp", "")
	_, err := svc.Rename(ctx, agent, "", service.RenameInput{Asset: "props/lamp", To: "lamp"})
	refusedWith(t, "the agent's rename", err, service.ErrForbidden, "agents ask: spiffa rename files a request for the owner")

	first := ask(t, svc, service.RequestInput{Kind: "rename", Asset: "props/lamp", To: "lamp", Reason: "flat", Session: "s1"})
	if first.Status != "pending" || first.What != "rename props/lamp to lamp" || first.Asset != "props/lamp" || first.Kind != "rename" ||
		first.Rename == nil || *first.Rename != (api.RenameAsk{From: "props/lamp", To: "lamp"}) || first.Reason != "flat" {
		t.Fatalf("asked %+v", first)
	}
	if a := assetOf(t, st, "props/lamp"); a.Slug != "props/lamp" {
		t.Errorf("the ask renamed the asset: %+v", a)
	}
	second := ask(t, svc, service.RequestInput{Kind: "rename", Asset: "props/lamp", To: "lamp-2"})
	if second.Replaced != first.ID || !slices.Equal(second.Changed, []string{"to"}) || second.What != "rename props/lamp to lamp-2" {
		t.Errorf("the second ask = %+v", second)
	}
	if ids := pendingIDs(t, svc); !slices.Equal(ids, []string{second.ID}) {
		t.Errorf("pending = %v, want the second ask alone", ids)
	}
	allowed, err := svc.Allow(ctx, owner, second.ID)
	if err != nil || allowed.Status != "allowed" || allowed.What != "rename props/lamp to lamp-2" {
		t.Fatalf("allowed %+v, %v", allowed, err)
	}
	if a := assetOf(t, st, "props/lamp"); a.Slug != "lamp-2" {
		t.Errorf("props/lamp after the allow is %s, want lamp-2", a.Slug)
	}
	refusedWith(t, "a second allow", func() error { _, err := svc.Allow(ctx, owner, second.ID); return err }(), store.ErrConflict,
		"request "+second.ID[:8]+" is allowed already")

	for _, c := range []struct {
		what string
		in   service.RequestInput
		kind error
		want string
	}{
		{"no new slug", service.RequestInput{Kind: "rename", Asset: "lamp-2"}, store.ErrInvalid, "a rename request gives the asset and its new slug (to)"},
		{"no asset", service.RequestInput{Kind: "rename", To: "lamp"}, store.ErrInvalid, "a rename request gives the asset and its new slug (to)"},
		{"a slug with '/'", service.RequestInput{Kind: "rename", Asset: "lamp-2", To: "props/lamp"}, store.ErrInvalid, `rename to a flat slug: "/" names a part`},
		{"the slug it has", service.RequestInput{Kind: "rename", Asset: "lamp-2", To: "lamp-2"}, store.ErrInvalid, "lamp-2 has that slug already"},
		{"an unknown asset", service.RequestInput{Kind: "rename", Asset: "nope", To: "lamp"}, store.ErrNotFound, "no asset nope"},
	} {
		_, err := svc.Ask(ctx, agent, "", c.in)
		refusedWith(t, c.what, err, c.kind, c.want)
	}
	if ids := pendingIDs(t, svc); len(ids) != 0 {
		t.Errorf("refused asks filed %v", ids)
	}
}

// A part shows its root's category under its new slug, as it did before.
func TestRenameMovesParts(t *testing.T) {
	svc, st := newService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", "")
	publishImage(t, svc, "char-06/head", "")
	root := assetOf(t, st, "char-06")
	if err := st.Write(ctx, func(tx *store.Tx) error { _, err := tx.SetCategory(root.ID, "characters/heroes", "owner"); return err }); err != nil {
		t.Fatal(err)
	}
	rename(t, svc, service.RenameInput{Asset: "char-06", To: "char-07"})
	rows, err := st.ListAssets(ctx, store.AssetFilter{Category: "characters"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range rows {
		got[r.Slug] = r.Category
	}
	if want := map[string]string{"char-07": "characters/heroes", "char-07/head": "characters/heroes"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the category characters after the rename lists %v, want %v", got, want)
	}
}

// A rename may take another asset's assets.json entry, the older
// duplicate's, which then carries none.
func TestRenameEntryOf(t *testing.T) {
	svc, st := newService(t)
	ctx := t.Context()
	r, project := assetsProject(t, svc)
	publishModel(t, svc, "old-lamp", r.Dir, "glTF old lamp")
	publishModel(t, svc, "lamp-shade", r.Dir, "glTF shade")
	writeAssets(t, r.Dir, entry(idOldLamp, "old-lamp", "wip", 0), entry(idLamp, "lamp-shade", "wip", 0))
	syncProject(t, svc, project)
	slashAsset(t, st, "props/lamp", project)
	slashAsset(t, st, "props/bulb", project)

	asked := ask(t, svc, service.RequestInput{Kind: "rename", Asset: "props/lamp", To: "lamp", EntryOf: "old-lamp"})
	if asked.What != "rename props/lamp to lamp, taking old-lamp's assets.json entry" || asked.Rename == nil || asked.Rename.EntryOf != "old-lamp" {
		t.Errorf("asked %+v", asked)
	}
	publishImage(t, svc, "rock", "")
	for _, c := range []struct {
		what string
		in   service.RenameInput
		kind error
		want string
	}{
		{"an asset with no entry", service.RenameInput{Asset: "props/bulb", To: "bulb", EntryOf: "props/lamp"}, store.ErrInvalid,
			"props/lamp carries no assets.json entry"},
		{"an asset that carries one", service.RenameInput{Asset: "lamp-shade", To: "lamp", EntryOf: "old-lamp"}, store.ErrConflict,
			"lamp-shade carries an assets.json entry already"},
		{"an unknown asset", service.RenameInput{Asset: "props/bulb", To: "bulb", EntryOf: "nope"}, store.ErrNotFound, "no asset nope"},
		{"another project's asset", service.RenameInput{Asset: "rock", To: "stone", EntryOf: "old-lamp"},
			store.ErrInvalid, "old-lamp is in another project than rock: rock cannot take its assets.json entry"},
	} {
		_, err := svc.Rename(ctx, owner, "", c.in)
		refusedWith(t, c.what, err, c.kind, c.want)
		_, err = svc.Ask(ctx, agent, "", service.RequestInput{Kind: "rename", Asset: c.in.Asset, To: c.in.To, EntryOf: c.in.EntryOf})
		refusedWith(t, c.what+", asked", err, c.kind, c.want)
	}
	for _, slug := range []string{"props/bulb", "lamp-shade", "rock"} {
		if a := assetOf(t, st, slug); a.Slug != slug {
			t.Errorf("a refused rename renamed %s to %s", slug, a.Slug)
		}
	}

	allowed, err := svc.Allow(ctx, owner, asked.ID)
	if err != nil || allowed.Status != "allowed" {
		t.Fatalf("allowed %+v, %v", allowed, err)
	}
	if lamp := assetOf(t, st, "lamp"); lamp.EntryID != idOldLamp || lamp.Slug != "lamp" {
		t.Errorf("lamp = %+v, want old-lamp's entry %s", lamp, idOldLamp)
	}
	if old := assetOf(t, st, "old-lamp"); old.EntryID != "" {
		t.Errorf("old-lamp still carries %s", old.EntryID)
	}
	if got := summaryOf(t, svc, project, "lamp"); got.EntryName != "old-lamp" {
		t.Errorf("lamp's entry name = %q, want old-lamp", got.EntryName)
	}
}

// Allowing a rename checks it again: a target taken since leaves the
// request pending with the rename's words; an archived asset is renamed.
func TestAllowRenameChecksAgain(t *testing.T) {
	svc, st := newService(t)
	ctx := t.Context()
	slashAsset(t, st, "props/lamp", "")
	asked := ask(t, svc, service.RequestInput{Kind: "rename", Asset: "props/lamp", To: "lamp"})
	publishImage(t, svc, "lamp", "")
	_, err := svc.Allow(ctx, owner, asked.ID)
	refusedWith(t, "allowing onto a taken slug", err, store.ErrConflict, "lamp is taken by an asset")
	if ids := pendingIDs(t, svc); !slices.Equal(ids, []string{asked.ID}) {
		t.Errorf("pending after the refused allow = %v", ids)
	}

	publishImage(t, svc, "char-06", "")
	renaming := ask(t, svc, service.RequestInput{Kind: "rename", Asset: "char-06", To: "char-07"})
	if _, err := svc.Archive(ctx, owner, "", "char-06", service.ArchiveInput{}); err != nil {
		t.Fatal(err)
	}
	if got, err := svc.Allow(ctx, owner, renaming.ID); err != nil || got.Status != "allowed" {
		t.Fatalf("allowing the archived asset's rename = %+v, %v", got, err)
	}
	if a := assetOf(t, st, "char-06"); a.Slug != "char-07" || a.Archived == "" {
		t.Errorf("char-06 after the allow = %+v, want char-07, archived", a)
	}

	// the owner renamed it first
	again := ask(t, svc, service.RequestInput{Kind: "rename", Asset: "char-07", To: "char-08"})
	rename(t, svc, service.RenameInput{Asset: "char-07", To: "char-08"})
	_, err = svc.Allow(ctx, owner, again.ID)
	refusedWith(t, "allowing a rename the owner made", err, store.ErrConflict, "char-08 has that slug already")
}

func TestRenameRefusals(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", "")
	publishImage(t, svc, "char-06/head", "")
	r := featRepo(t)
	code := openCode(t, svc, r.Dir, item("main", "feat"))
	for _, c := range []struct {
		what string
		in   service.RenameInput
		kind error
		want string
	}{
		{"a part", service.RenameInput{Asset: "char-06/head", To: "head"}, store.ErrInvalid, "char-06/head is a part: rename char-06, and its parts follow"},
		{"a code review", service.RenameInput{Asset: code.Slug, To: "review"}, store.ErrInvalid, "a code review is named by its branches: it cannot be renamed"},
		{"the same slug", service.RenameInput{Asset: "char-06", To: "char-06"}, store.ErrInvalid, "char-06 has that slug already"},
		{"a slug with '/'", service.RenameInput{Asset: "char-06", To: "chars/char-07"}, store.ErrInvalid, `rename to a flat slug: "/" names a part`},
		{"no new slug", service.RenameInput{Asset: "char-06"}, store.ErrInvalid, "a rename gives the asset and its new slug (to)"},
		{"an unknown asset", service.RenameInput{Asset: "nope", To: "x"}, store.ErrNotFound, "no asset nope"},
	} {
		_, err := svc.Rename(ctx, owner, "", c.in)
		refusedWith(t, c.what, err, c.kind, c.want)
	}
}

// A rename never writes assets.json: the binding is by id.
func TestRenameKeepsAssetsJSON(t *testing.T) {
	svc, _ := newService(t)
	r, project := assetsProject(t, svc)
	publishModel(t, svc, "char-06", r.Dir, "glTF char")
	writeAssets(t, r.Dir, entry(idChar06, "char-06", "wip", 0))
	syncProject(t, svc, project)
	path := filepath.Join(r.Dir, "assets.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rename(t, svc, service.RenameInput{Asset: "char-06", To: "char-07"})
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Errorf("assets.json after the rename:\n%s\nwant\n%s (%v)", after, before, err)
	}
}

// The project ref - (NoProjectRef) reads and writes the asset in no project
// whose slug a project's asset has too: a version published to it, a link
// from it, and its events.
func TestNoProjectRefReachesTheAssetInNoProject(t *testing.T) {
	svc, st := newService(t)
	dir := t.TempDir()
	for _, slug := range []string{"boat", "map"} {
		if _, err := svc.Publish(t.Context(), owner, "", slug, service.PublishInput{Kind: "image",
			Files: []service.FileInput{{Path: pngFile(t, dir, slug+".png", 2, 1), Role: "image"}}}); err != nil {
			t.Fatal(err)
		}
	}
	err := st.Write(t.Context(), func(tx *store.Tx) error {
		p, err := tx.EnsureProject(store.Project{ID: "/work/atlas/.git", Main: "/work/atlas"})
		if err == nil {
			_, err = tx.CreateAsset(store.Asset{Slug: "boat", Kind: "image", Name: "boat", Project: p.ID})
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Publish(t.Context(), owner, "", "boat", service.PublishInput{
		Files: []service.FileInput{{Path: pngFile(t, dir, "b.png", 2, 2), Role: "image"}}}); err == nil {
		t.Fatal("a publish to boat with no project: want it ambiguous")
	}
	v, err := svc.Publish(t.Context(), owner, service.NoProjectRef, "boat", service.PublishInput{
		Files: []service.FileInput{{Path: pngFile(t, dir, "c.png", 3, 2), Role: "image"}}})
	if err != nil || v.Number != 2 {
		t.Fatalf("publishing to boat in no project: v%d, %v; want v2", v.Number, err)
	}
	a, err := svc.GetAsset(t.Context(), service.NoProjectRef, "boat")
	if err != nil || a.Project != "" || len(a.Versions) != 2 {
		t.Errorf("boat in no project = %+v, %v; want two versions in no project", a, err)
	}
	if _, err := svc.Link(t.Context(), owner, service.NoProjectRef, service.LinkInput{From: "boat", To: "map", Type: "related"}); err != nil {
		t.Errorf("a link from boat in no project: %v", err)
	}
	if sc, err := svc.EventScope(t.Context(), service.NoProjectRef, "boat"); err != nil || sc.Project != "" || sc.AssetID == "" {
		t.Errorf("EventScope(-, boat) = %+v, %v; want boat in no project", sc, err)
	}
	list, err := svc.ListAssets(t.Context(), service.AssetQuery{Project: service.NoProjectRef})
	if err != nil || len(list) != 2 || slices.ContainsFunc(list, func(a api.AssetSummary) bool { return a.Project != "" }) {
		t.Errorf("ListAssets(-) = %+v, %v; want boat and map in no project alone", list, err)
	}
	// a slug named with its project, handle:slug (- for none), is that project's asset, whatever project the call names
	if got, err := svc.GetAsset(t.Context(), service.NoProjectRef, "atlas:boat"); err != nil || got.Handle != "atlas" {
		t.Errorf("atlas:boat asked at - = %+v, %v; want atlas's boat", got.AssetSummary, err)
	}
	if got, err := svc.GetAsset(t.Context(), "atlas", "-:boat"); err != nil || got.Project != "" || len(got.Versions) != 2 {
		t.Errorf("-:boat asked in atlas = %+v, %v; want the boat in no project", got.AssetSummary, err)
	}
	th, err := svc.NewThread(t.Context(), owner, "atlas", "-:boat", service.NewThreadInput{Version: 2, Body: "for the loose boat"})
	if err != nil || th.Handle != "" || th.Asset != "boat" {
		t.Errorf("a thread on -:boat from atlas = %+v, %v; want it on the boat in no project", th, err)
	}
	// - with a project or folder chosen is a conflict Spiffa refuses, never no project
	r := gittest.New(t)
	for _, in := range []service.PublishInput{{Project: r.Dir}, {Folder: r.Dir}} {
		in.Kind, in.Files = "image", []service.FileInput{{Path: pngFile(t, dir, "e.png", 2, 3), Role: "image"}}
		if _, err := svc.Publish(t.Context(), owner, service.NoProjectRef, "chosen", in); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("a publish to - with the checkout %+v chosen: %v, want ErrInvalid", in, err)
		}
	}
	if _, err := svc.GetAsset(t.Context(), "", "chosen"); err == nil {
		t.Errorf("a refused publish made chosen")
	}
	if _, err := svc.Publish(t.Context(), owner, service.NoProjectRef, "new-one", service.PublishInput{Kind: "image",
		Files: []service.FileInput{{Path: pngFile(t, dir, "d.png", 1, 3), Role: "image"}}}); err != nil {
		t.Fatal(err)
	}
	if n, err := svc.GetAsset(t.Context(), "", "new-one"); err != nil || n.Project != "" {
		t.Errorf("a new asset published to - = %+v, %v; want it in no project", n, err)
	}
}
