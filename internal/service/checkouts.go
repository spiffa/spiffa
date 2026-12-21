package service

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spiffa/spiffa/internal/git"
	"github.com/spiffa/spiffa/internal/store"
)

// cachedTrees are the checkouts git listed for a project's main folder,
// whether the project's git directory is a bare repository, and the stamp
// of the files git listed them from (treesStamp).
type cachedTrees struct {
	stamp string
	trees []git.Worktree
	bare  bool
	head  string // the branch HEAD names in a bare git directory
}

// projectTrees are the checkouts of the project p as git lists them
// (git.Worktrees), and whether its git directory, the project's id, is a
// bare repository (git.IsBare), whose linked worktrees are its checkouts;
// both are read again only when the files git reads them from changed
// (treesStamp), so that a project list polled by the tray and the page
// runs no git while nothing moved.
func (s *Service) projectTrees(ctx context.Context, p store.Project) (trees []git.Worktree, bare bool) {
	c := s.cachedTrees(ctx, p)
	return c.trees, c.bare
}

// cachedTrees is what projectTrees reads, with the branch HEAD names in a
// bare git directory, read again only when treesStamp changed.
func (s *Service) cachedTrees(ctx context.Context, p store.Project) cachedTrees {
	stamp := treesStamp(p)
	if c, ok := s.trees.Load(p.Main); ok && c.(cachedTrees).stamp == stamp {
		return c.(cachedTrees)
	}
	c := cachedTrees{stamp: stamp}
	from := p.Main
	if _, err := os.Stat(from); err != nil {
		from = p.ID // a main gone, as a bare repository's first worktree removed: its git directory lists the others
	}
	var err error
	if c.trees, err = git.Worktrees(ctx, from); err != nil {
		c.trees = nil
	}
	if c.bare = git.IsBare(ctx, p.ID); c.bare {
		c.head, _ = git.HeadBranch(ctx, p.ID)
	}
	if ctx.Err() == nil {
		s.trees.Store(p.Main, c)
	}
	return c
}

// treesStamp is what changes when a project's checkouts or their branches
// do: the time and size of the HEAD in its git directory (the project's
// id), of its worktrees folder and each worktree's HEAD and gitdir there,
// of the folder each gitdir names, and of its main folder and the .git
// there, so a git init, a worktree added, removed or gone, and a checkout
// of another branch each change it.
func treesStamp(p store.Project) string {
	var b strings.Builder
	stat := func(path string) {
		if info, err := os.Stat(path); err == nil {
			fmt.Fprintf(&b, "%s %d %d %v\n", path, info.ModTime().UnixNano(), info.Size(), info.IsDir())
		} else {
			fmt.Fprintf(&b, "%s -\n", path)
		}
	}
	stat(p.Main)
	stat(filepath.Join(p.Main, ".git"))
	stat(filepath.Join(p.ID, "HEAD"))
	worktrees := filepath.Join(p.ID, "worktrees")
	stat(worktrees)
	entries, _ := os.ReadDir(worktrees)
	for _, e := range entries {
		dir := filepath.Join(worktrees, e.Name())
		stat(filepath.Join(dir, "HEAD"))
		stat(filepath.Join(dir, "gitdir"))
		if gitdir, err := os.ReadFile(filepath.Join(dir, "gitdir")); err == nil {
			stat(strings.TrimSpace(string(gitdir)))
		}
	}
	return b.String()
}

// settingsBase is the folder the relative roots and profile paths of the
// settings of p resolve against (projectfile.Resolve): its main checkout;
// for a project whose git directory is bare, its linked worktree that has
// the default branch, the one HEAD names there, checked out. With none,
// it is "" with why: relative paths need a checkout of that branch.
func (s *Service) settingsBase(ctx context.Context, p store.Project) (string, error) {
	c := s.cachedTrees(ctx, p)
	if !c.bare {
		return p.Main, nil
	}
	for _, w := range c.trees {
		if c.head != "" && w.Branch == c.head {
			return w.Path, nil
		}
	}
	return "", fmt.Errorf("relative paths need a checkout of %s: add a worktree of it, then run spiffa project check",
		cmp.Or(c.head, "the default branch"))
}

// settingsFolder is the folder the settings of p are read from: its git
// directory when that is a bare repository, whose HEAD names its default
// branch, never the branch of a linked worktree; else its main checkout.
func (s *Service) settingsFolder(ctx context.Context, p store.Project) string {
	if _, bare := s.projectTrees(ctx, p); bare {
		return p.ID
	}
	return p.Main
}
