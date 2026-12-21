package service

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/git"
	"github.com/spiffa/spiffa/internal/store"
)

// checkout is where a folder is: the root of its checkout, the branch it
// is on ("" for none or detached), its project, as assets record it, and
// that project's main folder; trees are the folders of the repository's
// checkouts, as git lists them. A folder in no repository is a checkout
// and a project of its own.
type checkout struct {
	Folder, Branch, Project, Main string
	trees                         []string
}

// checkoutAt is the checkout of dir, an absolute folder of it, or a file
// in it, any of them through symlinks (folderOf). A folder in a git
// directory, such as the one a project is named by, is in the project but
// in no checkout: its Folder is "".
func checkoutAt(ctx context.Context, dir string) (checkout, error) {
	folder, err := folderOf("folder", "an absolute folder of the checkout", dir)
	if err != nil {
		return checkout{}, err
	}
	if info, err := os.Stat(folder); err == nil && !info.IsDir() {
		folder = filepath.Dir(folder)
	}
	common, err := git.CommonDir(ctx, folder)
	if err != nil {
		if ctx.Err() != nil {
			return checkout{}, ctx.Err()
		}
		return checkout{Folder: folder, Project: folder, Main: folder}, nil // in no repository, or gone
	}
	c := checkout{Project: common, Main: folder}
	if top, err := git.Toplevel(ctx, folder); err == nil {
		c.Folder, c.Main = top, top
		if branch, err := git.CurrentBranch(ctx, top); err == nil && branch != "HEAD" {
			c.Branch = branch
		}
	}
	list, _ := git.Worktrees(ctx, folder)
	for _, w := range list {
		c.trees = append(c.trees, w.Path)
	}
	if len(list) > 0 {
		c.Main = mainTree(ctx, common, list)
	}
	return c, ctx.Err()
}

// mainTree is the main checkout among trees, the checkouts of the git
// directory common as git lists them: the first, the main worktree; for a
// bare repository, whose linked worktrees git lists by path, the one on
// the default branch HEAD names there (as settingsBase), else the first.
func mainTree(ctx context.Context, common string, trees []git.Worktree) string {
	if trees[0].Path != filepath.Dir(common) && git.IsBare(ctx, common) { // a main worktree holds its git directory
		if head, err := git.HeadBranch(ctx, common); err == nil {
			for _, w := range trees {
				if w.Branch == head {
					return w.Path
				}
			}
		}
	}
	return trees[0].Path
}

// learn keeps the project of the checkout c, its main folder as c has it.
func learn(tx *store.Tx, c checkout) error {
	_, err := tx.EnsureProject(store.Project{ID: c.Project, Main: c.Main})
	return err
}

// AddProject makes the project of folder, an existing folder of its
// checkout, known to Spiffa, as a publish from it does, and returns it. Only
// agents and the owner on the local machine add projects, and the owner alone
// one on the network that Spiffa does not know (mayOpen).
func (s *Service) AddProject(ctx context.Context, who Who, folder string) (api.Project, error) {
	if !who.IsOwner() && s.mayOpen(ctx, folder) != nil {
		return api.Project{}, forbiddenf("only the owner can make a folder on the network a project: the owner runs spiffa project add %s in a terminal, or names it in SPIFFA_ROOTS", folder)
	}
	if err := localFolder(who, folder); err != nil {
		return api.Project{}, err
	}
	c, err := checkoutAt(ctx, folder)
	if err != nil {
		return api.Project{}, err
	}
	if err := s.refuseHome(c); err != nil {
		return api.Project{}, err
	}
	if err := s.st.Write(ctx, func(tx *store.Tx) error { return learn(tx, c) }); err != nil {
		return api.Project{}, err
	}
	p, err := s.st.Project(ctx, c.Project)
	if err != nil {
		return api.Project{}, err
	}
	return s.apiProject(ctx, p)
}

// CheckSettings reads the settings of the project of folder, an absolute
// folder of its checkout, again (RefreshSettings, forced), and returns the
// project. Only agents and the owner on the local machine check them.
func (s *Service) CheckSettings(ctx context.Context, who Who, folder string) (api.Project, error) {
	if err := s.mayOpen(ctx, folder); err != nil {
		return api.Project{}, err
	}
	if err := localFolder(who, folder); err != nil {
		return api.Project{}, err
	}
	sc, err := s.scopeOf(ctx, folder)
	if err != nil {
		return api.Project{}, err
	}
	return s.RefreshSettings(ctx, sc.ID, true)
}

// localFolder refuses a caller not on the local machine, and a folder that
// is not an existing absolute folder.
func localFolder(who Who, folder string) error {
	if !who.Local {
		return forbiddenf("only agents and the owner on the local machine can change projects")
	}
	if info, err := os.Stat(folder); !filepath.IsAbs(folder) || err != nil || !info.IsDir() {
		return invalidf("folder %q: give an absolute folder of the project's checkout", folder)
	}
	return nil
}

// ProjectQuery picks the projects Projects lists. Listed keeps those the
// project list shows (store.ProjectCount.Listed); a Slug keeps those that
// have an asset of that slug or an alias of it, listed or not, since that
// is why the list is asked for.
type ProjectQuery struct {
	Listed bool
	Slug   string
}

// Projects lists the projects Spiffa knows that q picks, each with its
// checkouts now and what waits in it, the one changed last first.
func (s *Service) Projects(ctx context.Context, q ProjectQuery) ([]api.Project, error) {
	list, err := s.st.Projects(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := s.st.ProjectCounts(ctx, q.Slug)
	if err != nil {
		return nil, err
	}
	out := []api.Project{}
	for _, p := range list {
		c, ok := counts[p.ID]
		if !ok || q.Listed && q.Slug == "" && !c.Listed {
			continue
		}
		ap, err := s.apiProject(ctx, p)
		if err != nil {
			return nil, err
		}
		ap.AwaitingOwner, ap.PendingRequests, ap.Changed = c.AwaitingOwner, c.PendingRequests, c.Changed
		out = append(out, ap)
	}
	slices.SortStableFunc(out, func(a, b api.Project) int { return strings.Compare(b.Changed, a.Changed) })
	return out, nil
}

// apiProject is p as the API answers it, with its approved settings, its
// pending settings request, and its checkouts as git lists them now; a
// project git lists none of has its main folder alone, unless that is a
// bare repository, which is no checkout. Approved settings
// Spiffa cannot all use add why to its settings error (projectSettings).
func (s *Service) apiProject(ctx context.Context, p store.Project) (api.Project, error) {
	out := api.Project{ID: p.ID, Handle: p.Handle, Name: p.Name, Main: p.Main, AssetsPath: p.AssetsPath, Use: make([]api.UseRule, len(p.UseRules)),
		SettingsError: p.SettingsError}
	for i, r := range p.UseRules {
		out.Use[i] = api.UseRule{Match: r.Match, Use: r.Use}
	}
	trees, bare := s.projectTrees(ctx, p)
	for _, w := range trees {
		out.Checkouts = append(out.Checkouts, api.Checkout{Folder: w.Path, Branch: w.Branch})
	}
	if len(out.Checkouts) == 0 && !bare {
		out.Checkouts = []api.Checkout{{Folder: p.Main}}
	}
	var unusable error
	// a settings error that says why already, as a read of a changed
	// spiffa.json against these settings keeps it, says it once
	if out.Settings, unusable = projectSettings(p, s.baseOf(ctx, p), s.cfg.Home); unusable != nil && !strings.Contains(p.SettingsError, unusable.Error()) {
		out.SettingsError = strings.TrimPrefix(p.SettingsError+"; "+unusable.Error(), "; ")
	}
	pending, err := s.st.PendingRequest(ctx, settingsTarget(p.ID))
	switch {
	case err == nil:
		out.SettingsRequest = pending.ID
	case !errors.Is(err, store.ErrNotFound):
		return api.Project{}, err
	}
	return out, nil
}

// useFor is the use the first of rules whose glob matches name gives, else
// game.
func useFor(rules []store.UseRule, name string) string {
	for _, r := range rules {
		if ok, _ := path.Match(r.Match, name); ok {
			return r.Use
		}
	}
	return "game"
}
