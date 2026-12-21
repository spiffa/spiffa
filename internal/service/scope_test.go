package service_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/logtest"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// A folder of a worktree is that worktree's project, with the worktree's
// root as the caller's checkout; the project's handle names it too. A
// folder inside .git, and one that is not there, are no checkout; a plain
// folder is a project of its own.
func TestScopeOfResolvesAndRefuses(t *testing.T) {
	svc, st := newService(t)
	r := gittest.New(t)
	wt := filepath.Join(resolvedTempDir(t), "wt")
	r.Git("worktree", "add", "-q", "-b", "feat/x", wt)
	sub := filepath.Join(wt, "sub", "deeper")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	common := filepath.Join(r.Dir, ".git")
	sc, err := svc.ScopeOf(t.Context(), sub)
	want := service.Scope{ID: common, Handle: "repo", Main: r.Dir, Folder: wt}
	if err != nil || sc != want {
		t.Fatalf("ScopeOf(a folder of the worktree) = %+v, %v; want %+v", sc, err, want)
	}
	if p, err := st.Project(t.Context(), common); err != nil || p.Main != r.Dir || p.Handle != "repo" {
		t.Errorf("the project learnt = %+v, %v", p, err)
	}
	if sc, err := svc.ScopeOf(t.Context(), "repo"); err != nil || sc != (service.Scope{ID: common, Handle: "repo", Main: r.Dir}) {
		t.Errorf("ScopeOf(its handle) = %+v, %v", sc, err)
	}
	if sc, err := svc.ScopeOf(t.Context(), ""); err != nil || sc != (service.Scope{}) {
		t.Errorf("ScopeOf(\"\") = %+v, %v; want no scope", sc, err)
	}
	for _, folder := range []string{filepath.Join(common, "objects"), filepath.Join(wt, "gone")} {
		_, err := svc.ScopeOf(t.Context(), folder)
		if !errors.Is(err, store.ErrInvalid) || err.Error() != folder+" is no checkout of a project: give your working directory" {
			t.Errorf("ScopeOf(%s) = %v, want ErrInvalid: it is no checkout", folder, err)
		}
	}
	if _, err := svc.ScopeOf(t.Context(), "repo/.git"); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("ScopeOf(a relative folder) = %v, want ErrInvalid", err)
	}
	if _, err := svc.ScopeOf(t.Context(), "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("ScopeOf(an unknown handle) = %v, want ErrNotFound", err)
	}
	plain := resolvedTempDir(t)
	if sc, err := svc.ScopeOf(t.Context(), plain); err != nil || sc.ID != plain || sc.Main != plain || sc.Folder != plain ||
		sc.Handle != strings.ToLower(filepath.Base(plain)) {
		t.Errorf("ScopeOf(a plain folder) = %+v, %v; want a project of its own", sc, err)
	}
}

// As a server starts, every project gets a handle: a project assets name
// with no projects row gets one, its main folder learnt from git, else its
// id.
func TestKnowProjectsGivesEveryProjectAHandle(t *testing.T) {
	svc, st := newService(t)
	r := gittest.New(t)
	common := filepath.Join(r.Dir, ".git")
	gone := filepath.Join(resolvedTempDir(t), "gone", ".git")
	err := st.Write(t.Context(), func(tx *store.Tx) error {
		for slug, project := range map[string]string{"a": common, "b": gone} {
			if _, err := tx.CreateAsset(store.Asset{Slug: slug, Kind: "image", Name: slug, Project: project}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.KnowProjects(t.Context()); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]store.Project{common: {Main: r.Dir, Handle: "repo"}, gone: {Main: gone, Handle: "gone"}} {
		if p, err := st.Project(t.Context(), id); err != nil || p.Main != want.Main || p.Handle != want.Handle {
			t.Errorf("project %s = %+v, %v; want main %s and handle %s", id, p, err, want.Main, want.Handle)
		}
	}
}

// A slug two projects have is found in the one a call names, and is
// ambiguous, naming both handles, in a call that names none.
func TestAssetIsFoundInTheCallersProject(t *testing.T) {
	logtest.Capture(t) // the pictures are no pictures Spiffa reads
	svc, _ := newService(t)
	one, two := gittest.New(t), gittest.New(t)
	for _, r := range []*gittest.Repo{one, two} {
		publish(t, svc, agent, "a", service.PublishInput{Kind: "image", Project: r.Dir,
			Files: []service.FileInput{{Path: writeFile(t, t.TempDir(), "a.png", "png of "+r.Dir), Role: "image"}}})
	}
	for _, r := range []*gittest.Repo{one, two} {
		a, err := svc.GetAsset(t.Context(), r.Dir, "a")
		if err != nil || a.Project != filepath.Join(r.Dir, ".git") {
			t.Errorf("GetAsset(%s, a) = %s, %v", r.Dir, a.Project, err)
		}
	}
	_, err := svc.GetAsset(t.Context(), "", "a")
	if amb, ok := errors.AsType[*store.AmbiguousError](err); !ok || len(amb.Projects) != 2 || !errors.Is(err, store.ErrConflict) {
		t.Errorf("GetAsset(\"\", a) = %v, want an ambiguity naming both projects", err)
	}
}

// An asset in no project, such as the owner's upload from the page, is
// still found from a checkout: its threads and its events, as the CLI asks
// for them with the checkout as project.
func TestAssetInNoProjectIsFoundFromACheckout(t *testing.T) {
	logtest.Capture(t) // the pictures are no pictures Spiffa reads
	svc, st := newService(t)
	repo := gittest.New(t)
	publish(t, svc, agent, "other", service.PublishInput{Kind: "image", Project: repo.Dir,
		Files: []service.FileInput{{Path: writeFile(t, t.TempDir(), "o.png", "png of other"), Role: "image"}}})
	publish(t, svc, owner, "ref-x", service.PublishInput{Kind: "image",
		Files: []service.FileInput{{Path: writeFile(t, t.TempDir(), "r.png", "png of ref"), Role: "image"}}})
	a, err := svc.GetAsset(t.Context(), repo.Dir, "ref-x")
	if err != nil || a.Project != "" {
		t.Fatalf("GetAsset(checkout, ref-x), ref-x in no project = %+v, %v", a, err)
	}
	if _, err := svc.Threads(t.Context(), repo.Dir, "ref-x", service.ThreadQuery{}); err != nil {
		t.Errorf("Threads(checkout, ref-x): %v", err)
	}
	stored, err := st.AssetBySlug(t.Context(), "", "ref-x")
	if err != nil {
		t.Fatal(err)
	}
	sc, err := svc.EventScope(t.Context(), repo.Dir, "ref-x")
	if err != nil || sc.AssetID != stored.ID || sc.Project != "" {
		t.Errorf("EventScope(checkout, ref-x) = %+v, %v; want ref-x's events in no project", sc, err)
	}
}

// The page lists a project's assets by its handle, as by a folder of its
// checkout; an unknown handle is not found.
func TestListAssetsOfAProjectByItsHandle(t *testing.T) {
	logtest.Capture(t) // the pictures are no pictures Spiffa reads
	svc, _ := newService(t)
	one, two := gittest.New(t), gittest.New(t)
	for slug, r := range map[string]*gittest.Repo{"a": one, "b": two} {
		publish(t, svc, agent, slug, service.PublishInput{Kind: "image", Project: r.Dir,
			Files: []service.FileInput{{Path: writeFile(t, t.TempDir(), slug+".png", "png of "+slug), Role: "image"}}})
	}
	for slug, r := range map[string]*gittest.Repo{"a": one, "b": two} {
		sc, err := svc.ScopeOf(t.Context(), r.Dir)
		if err != nil {
			t.Fatal(err)
		}
		list, err := svc.ListAssets(t.Context(), service.AssetQuery{Project: sc.Handle})
		if err != nil || len(list) != 1 || list[0].Slug != slug {
			t.Errorf("ListAssets(%s) = %+v, %v; want %s alone", sc.Handle, list, err, slug)
		}
	}
	if _, err := svc.ListAssets(t.Context(), service.AssetQuery{Project: "nope"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("ListAssets(an unknown handle) = %v, want ErrNotFound", err)
	}
}

// The page lists the assets in no project under No project: noProject
// keeps those alone, and names no project beside it.
func TestListAssetsInNoProject(t *testing.T) {
	logtest.Capture(t) // the pictures are no pictures Spiffa reads
	svc, _ := newService(t)
	repo := gittest.New(t)
	publish(t, svc, agent, "in-atlas", service.PublishInput{Kind: "image", Project: repo.Dir,
		Files: []service.FileInput{{Path: writeFile(t, t.TempDir(), "a.png", "png of atlas"), Role: "image"}}})
	publish(t, svc, owner, "upload", service.PublishInput{Kind: "image",
		Files: []service.FileInput{{Path: writeFile(t, t.TempDir(), "u.png", "png of an upload"), Role: "image"}}})
	list, err := svc.ListAssets(t.Context(), service.AssetQuery{NoProject: true})
	if err != nil || len(list) != 1 || list[0].Slug != "upload" {
		t.Errorf("ListAssets(no project) = %+v, %v; want upload alone", list, err)
	}
	if _, err := svc.ListAssets(t.Context(), service.AssetQuery{NoProject: true, Project: repo.Dir}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("ListAssets(no project and a project) = %v, want ErrInvalid", err)
	}
}
