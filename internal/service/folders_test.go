package service_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// foldersService is a service on a store and a file store in a new home
// whose machine list of folders, SPIFFA_ROOTS, is roots.
func foldersService(t *testing.T, roots []string) *service.Service {
	t.Helper()
	svc, _ := foldersServiceStore(t, roots)
	return svc
}

// foldersServiceStore is foldersService with its store.
func foldersServiceStore(t *testing.T, roots []string) (*service.Service, *store.Store) {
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
	cfg.Roots = roots
	return service.New(cfg, st, fs), st
}

// knownProject is a repository known to svc as a project, with its id.
func knownProject(t *testing.T, svc *service.Service) (*gittest.Repo, string) {
	t.Helper()
	r := gittest.New(t)
	sc, err := svc.ScopeOf(t.Context(), r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	return r, sc.ID
}

// publishPicture publishes the picture at path as a new version of the image
// slug in the project of the checkout folder.
func publishPicture(t *testing.T, svc *service.Service, folder, slug, path string) error {
	t.Helper()
	_, err := svc.Publish(t.Context(), agent, folder, slug, service.PublishInput{Kind: "image",
		Files: []service.FileInput{{Path: path, Role: "image"}}})
	return err
}

// refusedAsOutside checks that err is the refusal of path outside the
// allowed folders, word for word, the project's roots and the machine's
// named as roots and machine say.
func refusedAsOutside(t *testing.T, err error, path, roots, machine string) {
	t.Helper()
	want := path + " is outside the allowed folders; this project publishes from its checkouts, the roots its spiffa.json gives (" +
		roots + ") and SPIFFA_ROOTS (" + machine + ")"
	if !errors.Is(err, service.ErrForbidden) || err.Error() != want {
		t.Errorf("publishing %s: %v, want ErrForbidden: %s", path, err, want)
	}
}

// With no SPIFFA_ROOTS a project publishes from its main checkout and its
// worktrees, and not from a temporary folder.
func TestCheckoutsArePublishable(t *testing.T) {
	svc := foldersService(t, nil)
	r, _ := knownProject(t, svc)
	tree := filepath.Join(filepath.Dir(r.Dir), "tree")
	r.Git("worktree", "add", "-q", "-b", "tree", tree)
	sc, err := svc.ScopeOf(t.Context(), tree)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := svc.AllowedFolders(t.Context(), sc); err != nil || !slices.Equal(got, []string{r.Dir, tree}) {
		t.Errorf("AllowedFolders = %q, %v, want the main checkout and the worktree", got, err)
	}

	if err := publishPicture(t, svc, r.Dir, "in-main", pngFile(t, r.Dir, "main.png", 1, 1)); err != nil {
		t.Errorf("a file in the main checkout: %v", err)
	}
	if err := publishPicture(t, svc, tree, "in-tree", pngFile(t, tree, "tree.png", 1, 1)); err != nil {
		t.Errorf("a file in a worktree: %v", err)
	}
	if err := publishPicture(t, svc, r.Dir, "in-tree-from-main", pngFile(t, tree, "other.png", 1, 1)); err != nil {
		t.Errorf("a file in a worktree, named from the main checkout: %v", err)
	}
	temp := pngFile(t, t.TempDir(), "temp.png", 1, 1)
	refusedAsOutside(t, publishPicture(t, svc, r.Dir, "in-temp", temp), temp, "none", "none")
}

// A root the owner allowed is publishable; one a pending request adds is
// not yet.
func TestApprovedRootsArePublishable(t *testing.T) {
	home := t.TempDir()
	testenv.SetHome(t, home)
	svc := foldersService(t, nil)
	r, id := knownProject(t, svc)
	r.Commit("spiffa.json", `{"roots":["~/out"]}`, "out")
	refresh(t, svc, id)
	allowPending(t, svc)

	out := filepath.Join(home, "out")
	if err := os.Mkdir(out, 0o755); err != nil {
		t.Fatal(err)
	}
	sc, err := svc.ScopeOf(t.Context(), r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := svc.AllowedFolders(t.Context(), sc); err != nil || !slices.Equal(got, []string{r.Dir, out}) {
		t.Errorf("AllowedFolders = %q, %v, want the checkout, then the approved root", got, err)
	}
	if err := publishPicture(t, svc, r.Dir, "in-out", pngFile(t, out, "out.png", 1, 1)); err != nil {
		t.Errorf("a file in the approved root: %v", err)
	}

	r.Commit("spiffa.json", `{"roots":["~/out","~/more"]}`, "more")
	refresh(t, svc, id)
	onePending(t, svc)
	more := filepath.Join(home, "more")
	if err := os.Mkdir(more, 0o755); err != nil {
		t.Fatal(err)
	}
	path := pngFile(t, more, "more.png", 1, 1)
	refusedAsOutside(t, publishPicture(t, svc, r.Dir, "in-more", path), path, out, "none")
}

// A symlink in a checkout that leads into another project's checkout, and
// a path that goes up out of the checkout, are refused (Review Focus 5).
func TestASymlinkOutOfTheFoldersIsRefused(t *testing.T) {
	svc := foldersService(t, nil)
	r, _ := knownProject(t, svc)
	other, _ := knownProject(t, svc)
	target := pngFile(t, other.Dir, "x.png", 1, 1)
	link := filepath.Join(r.Dir, "link.png")
	testenv.Symlink(t, target, link)
	refusedAsOutside(t, publishPicture(t, svc, r.Dir, "linked", link), link, "none", "none")

	beside := filepath.Join(filepath.Dir(r.Dir), "other")
	if err := os.Mkdir(beside, 0o755); err != nil {
		t.Fatal(err)
	}
	pngFile(t, beside, "x.png", 1, 1)
	up := r.Dir + "/../other/x.png"
	refusedAsOutside(t, publishPicture(t, svc, r.Dir, "up", up), up, "none", "none")
}

// A project behind a link, as one in a home folder on another disk, is
// published from by both its names, and as the folder of the publish by
// either. A link in it that leads out, and Spiffa's home in a root, are
// refused by both.
func TestAProjectBehindALink(t *testing.T) {
	base := t.TempDir()
	way := filepath.Join(base, "way")
	kept := filepath.Join(t.TempDir(), "disk") // where the shared root really is
	if err := os.Mkdir(kept, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := links.Dir(kept, way); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(way, "reviews"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := testConfig
	cfg.Home, cfg.Roots = filepath.Join(way, "reviews"), []string{way}
	fs, err := files.Open(cfg.Home)
	if err != nil {
		t.Fatal(err)
	}
	svc := service.New(cfg, st, fs)
	r, _ := knownProject(t, svc)
	if err := links.Dir(filepath.Dir(r.Dir), filepath.Join(base, "projects")); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(base, "projects", filepath.Base(r.Dir))
	if err := links.Dir(t.TempDir(), filepath.Join(r.Dir, "out")); err != nil {
		t.Fatal(err)
	}
	pngFile(t, filepath.Join(r.Dir, "out"), "not-yours.png", 1, 1)
	pngFile(t, r.Dir, "in-project.png", 1, 1)
	pngFile(t, kept, "shared.png", 1, 1)
	pngFile(t, cfg.Home, "kept.png", 1, 1)
	for i, folder := range []string{r.Dir, linked} {
		for j, from := range []string{r.Dir, linked} {
			slug := fmt.Sprintf("x-%d-%d", i, j)
			if err := publishPicture(t, svc, folder, slug, filepath.Join(from, "in-project.png")); err != nil {
				t.Errorf("the project %s from %s: %v", folder, from, err)
			}
			out := filepath.Join(from, "out", "not-yours.png")
			refusedAsOutside(t, publishPicture(t, svc, folder, slug+"-out", out), out, "none", way)
		}
		for j, from := range []string{way, kept} {
			if err := publishPicture(t, svc, folder, fmt.Sprintf("shared-%d-%d", i, j), filepath.Join(from, "shared.png")); err != nil {
				t.Errorf("the root %s from %s: %v", way, from, err)
			}
			own := filepath.Join(from, "reviews", "kept.png")
			refusedAsOutside(t, publishPicture(t, svc, folder, "own", own), own, "none", way)
		}
	}
}

// SPIFFA_ROOTS is every project's.
func TestMachineRootsApplyToEveryProject(t *testing.T) {
	shared := t.TempDir()
	svc := foldersService(t, []string{shared})
	one, id := knownProject(t, svc)
	two, _ := knownProject(t, svc)
	if got, err := svc.AllowedFolders(t.Context(), service.Scope{ID: id}); err != nil || !slices.Equal(got, []string{one.Dir, shared}) {
		t.Errorf("AllowedFolders = %q, %v, want the checkout, then SPIFFA_ROOTS", got, err)
	}
	if got, err := svc.AllowedFolders(t.Context(), service.Scope{}); err != nil || !slices.Equal(got, []string{shared}) {
		t.Errorf("AllowedFolders of no project = %q, %v, want SPIFFA_ROOTS alone", got, err)
	}
	if err := publishPicture(t, svc, one.Dir, "one", pngFile(t, shared, "one.png", 1, 1)); err != nil {
		t.Errorf("project one from SPIFFA_ROOTS: %v", err)
	}
	if err := publishPicture(t, svc, two.Dir, "two", pngFile(t, shared, "two.png", 1, 1)); err != nil {
		t.Errorf("project two from SPIFFA_ROOTS: %v", err)
	}
}

// A folder in no git repository named as the project is no checkout: none
// of its files becomes publishable, nor does any other.
func TestAFolderOutsideGitIsNoCheckout(t *testing.T) {
	svc := foldersService(t, nil)
	dir := t.TempDir()
	sc, err := svc.ScopeOf(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := svc.AllowedFolders(t.Context(), sc); err != nil || len(got) != 0 {
		t.Errorf("AllowedFolders = %q, %v, want none", got, err)
	}
	deep := filepath.Join(dir, "deep", "secret")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := pngFile(t, deep, "s.png", 1, 1)
	refusedAsOutside(t, publishPicture(t, svc, dir, "probe", secret), secret, "none", "none")
}

// A call in no project is refused a file outside SPIFFA_ROOTS in words
// that name SPIFFA_ROOTS alone.
func TestNoProjectRefusalNamesMachineRootsAlone(t *testing.T) {
	shared := t.TempDir()
	svc := foldersService(t, []string{shared})
	temp := pngFile(t, t.TempDir(), "temp.png", 1, 1)
	want := temp + " is outside the allowed folders; a call in no project publishes from SPIFFA_ROOTS (" + shared + ")"
	if err := publishPicture(t, svc, "", "loose", temp); !errors.Is(err, service.ErrForbidden) || err.Error() != want {
		t.Errorf("publishing in no project: %v, want ErrForbidden: %s", err, want)
	}
}

// A home folder kept in git is no project: an agent in a folder of it is
// refused, and nothing in it is publishable, as Spiffa's database would be.
func TestHomeRepositoryIsNoProject(t *testing.T) {
	r := gittest.New(t)
	testenv.SetHome(t, r.Dir)
	svc, st := foldersServiceStore(t, nil)
	downloads := filepath.Join(r.Dir, "Downloads")
	if err := os.Mkdir(downloads, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{r.Dir, downloads} {
		if _, err := svc.ScopeOf(t.Context(), folder); !errors.Is(err, service.ErrForbidden) {
			t.Errorf("ScopeOf(%s): %v, want ErrForbidden", folder, err)
		}
		if _, err := svc.AddProject(t.Context(), agent, folder); !errors.Is(err, service.ErrForbidden) {
			t.Errorf("AddProject(%s): %v, want ErrForbidden", folder, err)
		}
	}
	secret := pngFile(t, r.Dir, "secret.png", 1, 1)
	_, err := svc.Publish(t.Context(), agent, "", "secret", service.PublishInput{Kind: "image", Folder: downloads,
		Files: []service.FileInput{{Path: secret, Role: "image"}}})
	if !errors.Is(err, service.ErrForbidden) {
		t.Errorf("publishing from the home repository: %v, want ErrForbidden", err)
	}
	if list, err := st.Projects(t.Context()); err != nil || len(list) != 0 {
		t.Errorf("projects = %v, %v; want none", list, err)
	}
}

// Spiffa's home is never read from: not when a root holds it, nor through
// a symlink in a root, nor as the checkout of a repository that holds it.
func TestSpiffaHomeIsNeverPublishable(t *testing.T) {
	r := gittest.New(t)
	home := filepath.Join(r.Dir, ".app")
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	fs, err := files.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	cfg := testConfig
	cfg.Home, cfg.Roots = home, []string{r.Dir, other}
	svc := service.New(cfg, st, fs)

	if _, err := svc.ScopeOf(t.Context(), r.Dir); !errors.Is(err, service.ErrForbidden) {
		t.Errorf("ScopeOf of the repository that holds Spiffa's home: %v, want ErrForbidden", err)
	}
	inside := pngFile(t, home, "kept.png", 1, 1)
	link := filepath.Join(other, "link.png")
	testenv.Symlink(t, inside, link)
	for _, path := range []string{inside, link, filepath.Join(home, "spiffa.db")} {
		_, err := svc.Publish(t.Context(), agent, "", "x", service.PublishInput{Kind: "image",
			Files: []service.FileInput{{Path: path, Role: "image"}}})
		if !errors.Is(err, service.ErrForbidden) || !strings.Contains(err.Error(), "outside the allowed folders") {
			t.Errorf("publishing %s: %v, want ErrForbidden, outside the allowed folders", path, err)
		}
	}
	if err := publishPicture(t, svc, "", "fine", pngFile(t, other, "fine.png", 1, 1)); err != nil {
		t.Errorf("a file in a root beside Spiffa's home: %v", err)
	}
}

// With no SPIFFA_ROOTS, which names no folder by default since 0.2.0, the
// server warns of the projects with no approved settings as it starts, and
// passes on the warnings of its settings.
func TestStartupWarnsOfProjectsWithNoRoots(t *testing.T) {
	svc := foldersService(t, nil)
	if got, err := svc.StartupWarnings(t.Context()); err != nil || len(got) != 0 {
		t.Errorf("warnings with no project = %q, %v; want none", got, err)
	}
	knownProject(t, svc)
	got, err := svc.StartupWarnings(t.Context())
	if err != nil || len(got) != 1 || !strings.Contains(got[0], "SPIFFA_ROOTS is not set") || !strings.Contains(got[0], "repo") {
		t.Errorf("warnings with a project with no settings = %q, %v; want one that names repo", got, err)
	}
	if got, err := foldersService(t, []string{t.TempDir()}).StartupWarnings(t.Context()); err != nil || len(got) != 0 {
		t.Errorf("warnings with SPIFFA_ROOTS = %q, %v; want none", got, err)
	}

	cfg := testConfig
	cfg.Home, cfg.Roots, cfg.Warnings = t.TempDir(), []string{t.TempDir()}, []string{"SPIFFA_SCENE_STYLE is set"}
	if got, err := service.New(cfg, nil, nil).StartupWarnings(t.Context()); err != nil || !slices.Equal(got, cfg.Warnings) {
		t.Errorf("warnings = %q, want the settings' own", got)
	}
}

// A hard link to a file of Spiffa's home is refused as the file in the home
// is, wherever the link is; a hard-linked file of no home still publishes.
func TestHardLinkToSpiffaHomeIsRefused(t *testing.T) {
	root := t.TempDir()
	svc, _ := foldersServiceStore(t, []string{root})
	home := service.HomeOf(svc)
	for _, name := range []string{"spiffa.db", "spiffa.env"} {
		path := filepath.Join(home, name)
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		link := filepath.Join(root, name+".png")
		if err := os.Link(path, link); err != nil {
			t.Fatal(err)
		}
		err := publishPicture(t, svc, "", "x", link)
		if !errors.Is(err, service.ErrForbidden) || !strings.Contains(err.Error(), "outside the allowed folders") ||
			!strings.Contains(err.Error(), "Spiffa's home") {
			t.Errorf("publishing a hard link to %s: %v, want ErrForbidden, outside the allowed folders, naming Spiffa's home", name, err)
		}
	}
	fine := pngFile(t, t.TempDir(), "fine.png", 1, 1)
	link := filepath.Join(root, "fine.png")
	if err := os.Link(fine, link); err != nil {
		t.Fatal(err)
	}
	if err := publishPicture(t, svc, "", "fine", link); err != nil {
		t.Errorf("an ordinary hard-linked file: %v", err)
	}
}

// Spiffa's home reached through a link (a junction on Windows, a symlink
// elsewhere) is guarded as it is by its own path: a hard link to its
// database is refused. The home's name is one of its folders' not looked
// in, which leaves the home itself looked in.
func TestHardLinkToSymlinkedHomeIsRefused(t *testing.T) {
	root := t.TempDir()
	real := t.TempDir()
	home := filepath.Join(t.TempDir(), "cache")
	if err := links.Dir(real, home); err != nil {
		t.Fatal(err)
	}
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
	cfg.Home, cfg.Roots = home, []string{root}
	svc := service.New(cfg, st, fs)
	link := filepath.Join(root, "db.png")
	if err := os.Link(filepath.Join(real, "spiffa.db"), link); err != nil {
		t.Fatal(err)
	}
	if err := publishPicture(t, svc, "", "x", link); !errors.Is(err, service.ErrForbidden) || !strings.Contains(err.Error(), "Spiffa's home") {
		t.Errorf("publishing a hard link to the database of a symlinked home: %v, want ErrForbidden naming Spiffa's home", err)
	}
}
