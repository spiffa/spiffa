package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/store"
)

// folders are the folders a call reads files from by path (allowed), and
// for its refusal, the roots its project's approved spiffa.json gives, the
// machine's, SPIFFA_ROOTS (config.Roots), whether the call is in a
// project, and why roots of its approved settings are left out, if any
// are (projectSettings). No file is read from except, Spiffa's home, even
// in an allowed folder (spared).
type folders struct {
	allowed, roots, machine, except []string
	inProject                       bool
	leftOut                         error
}

// AllowedFolders are the folders an agent of the project sc may publish
// files from, cleaned, each once, in this order: the project's checkouts,
// its main checkout and worktrees as git lists them (none for a folder
// in no git repository); the roots its approved spiffa.json gives, resolved
// (projectfile.Resolve); and SPIFFA_ROOTS (config.Roots), every project's.
// No project (Scope{}) has SPIFFA_ROOTS alone.
func (s *Service) AllowedFolders(ctx context.Context, sc Scope) ([]string, error) {
	f, err := s.foldersOf(ctx, sc.ID)
	return f.allowed, err
}

// foldersOf are the folders of the project with that id (AllowedFolders),
// "" (or store.InNoProject) for none. A project Spiffa has no row of yet, as the first publish
// from a checkout, has the checkouts of its id, the folder git shares
// among them, and no roots.
func (s *Service) foldersOf(ctx context.Context, projectID string) (folders, error) {
	f := s.machineFolders()
	if projectID == "" || projectID == store.InNoProject {
		return f, nil
	}
	f.inProject = true
	main := projectID
	p, err := s.st.Project(ctx, projectID)
	switch {
	case err == nil:
		main = p.Main
		var settings *api.ProjectSettings
		if settings, f.leftOut = projectSettings(p, s.baseOf(ctx, p), s.cfg.Home); settings != nil {
			f.roots = settings.Roots
		}
	case !errors.Is(err, store.ErrNotFound):
		return folders{}, err
	}
	// Only git's checkouts count: a folder in no repository named as the
	// project has none, so naming one (or $HOME, or /) allows nothing.
	// A checkout that is a home folder, the user's or one that holds
	// Spiffa's, is none (refuseHome).
	var checkouts []string
	if main != "" {
		checkouts = slices.DeleteFunc(treesOf(ctx, main), s.homeFolder)
	}
	f.allowed = unique(slices.Concat(checkouts, f.roots, f.machine))
	return f, nil
}

// machineFolders are the folders of a call in no project: SPIFFA_ROOTS
// (config.Roots) alone, and Spiffa's home among those no file is read
// from.
func (s *Service) machineFolders() folders {
	var except []string
	if s.cfg.Home != "" {
		except = []string{s.cfg.Home}
	}
	return folders{allowed: unique(s.cfg.Roots), machine: s.cfg.Roots, except: except}
}

// profileFolders are the folders a build of the profile p is read from:
// those of its project (foldersOf; SPIFFA_ROOTS alone for a profile of
// none) and its own folder, which approving the profile approved.
func (s *Service) profileFolders(ctx context.Context, p store.Profile) (folders, error) {
	f, err := s.foldersOf(ctx, p.Project)
	if err != nil {
		return folders{}, err
	}
	dir := p.Path
	if p.Form == "file" {
		dir = filepath.Dir(p.Path)
	}
	f.allowed = unique(append(f.allowed, dir))
	return f, nil
}

// unique is list cleaned, each folder once, in its order, and none empty.
func unique(list []string) []string {
	var out []string
	for _, dir := range list {
		if dir == "" {
			continue
		}
		if dir = filepath.Clean(dir); !slices.Contains(out, dir) {
			out = append(out, dir)
		}
	}
	return out
}

// refusal is err of reading a path as Spiffa answers it: one outside the
// allowed folders is forbidden (outside), one with no file to read there
// is invalid, and any other error stays as it is.
func (f folders) refusal(err error) error {
	switch {
	case errors.Is(err, files.ErrOutsideRoots):
		return f.outside(err)
	case errors.Is(err, files.ErrBadPath):
		return invalidf("%v", err)
	}
	return err
}

// outside is the refusal of a path outside the allowed folders
// (files.ErrOutsideRoots), which names the three kinds of them, and why
// approved roots are left out; a call in no project names SPIFFA_ROOTS
// alone.
func (f folders) outside(err error) error {
	if !f.inProject {
		return forbiddenf("%v; a call in no project publishes from SPIFFA_ROOTS (%s)", err, listOrNone(f.machine))
	}
	leftOut := ""
	if f.leftOut != nil {
		leftOut = "; " + f.leftOut.Error()
	}
	return forbiddenf("%v; this project publishes from its checkouts, the roots its spiffa.json gives (%s) and SPIFFA_ROOTS (%s)%s",
		err, listOrNone(f.roots), listOrNone(f.machine), leftOut)
}

// listOrNone is list joined by commas, or "none".
func listOrNone(list []string) string {
	if len(list) == 0 {
		return "none"
	}
	return strings.Join(list, ", ")
}

// spared refuses path, a file or folder named by an absolute path, before it
// is opened: first when no allowed folder holds it, by its name or by where it
// leads (files.InRoots), so that a path on the network (links.OnNetwork) that
// none has by name is not even looked at; then when it is inside a folder Spiffa
// never reads from (except), Spiffa's home, told the same way, or is a hard
// link to a file there (homeLink): a root that holds Spiffa's home, such as a
// home folder kept in git or named in SPIFFA_ROOTS, still never gives out its
// database or stored files.
func (f folders) spared(path string) error {
	if !filepath.IsAbs(path) {
		return nil // the open refuses it
	}
	if !slices.ContainsFunc(f.allowed, func(dir string) bool { return links.Inside(dir, path) }) && !files.InRoots(path, f.allowed) {
		return f.outside(fmt.Errorf("%s is %w", path, files.ErrOutsideRoots))
	}
	for _, dir := range f.except {
		if links.Holds(dir, path) {
			return f.outside(fmt.Errorf("%s is %w", path, files.ErrOutsideRoots))
		}
		if file := homeLink(dir, path); file != "" {
			return f.outside(fmt.Errorf("%s is a hard link to %s in Spiffa's home, %w", path, file, files.ErrOutsideRoots))
		}
	}
	return nil
}

// unwalked are the folders of Spiffa's home homeLink does not look in:
// what Spiffa stored or was given (blobs, imports), scratch (tmp) and the
// tools' caches (cache, the default SPIFFA_CACHE), none of them its own
// secrets, and the most files.
var unwalked = []string{"blobs", "tmp", "imports", "cache"}

// homeLink is the file in home, Spiffa's home, that path is a hard link to,
// "" for none. Only a regular file with another name is looked up (as
// files.Links counts them; one whose names cannot be counted has none),
// among the home's files but those of the unwalked folders. The home is
// walked where it leads, so a home reached through a link is walked: a
// symlink, or a junction on Windows.
func homeLink(home, path string) string {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	if n, err := files.Links(path); err != nil || n <= 1 {
		return ""
	}
	found := ""
	// fs.WalkDir stats its root, following a link, where filepath.WalkDir
	// takes a link for no folder.
	fs.WalkDir(os.DirFS(home), ".", func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return nil // a folder Spiffa cannot read holds nothing to give out
		case d.IsDir() && slices.Contains(unwalked, p): // the home's own folders only
			return fs.SkipDir
		case !d.Type().IsRegular():
			return nil
		}
		file := filepath.Join(home, filepath.FromSlash(p))
		if other, err := os.Lstat(file); err == nil && os.SameFile(info, other) {
			found = file
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// homeFolder tells whether dir, a folder of a checkout, is the user's
// home folder or holds Spiffa's home (Config.Home).
func (s *Service) homeFolder(dir string) bool {
	if dir == "" {
		return false
	}
	if user, err := os.UserHomeDir(); err == nil && user != "" && links.Same(dir, user) {
		return true
	}
	return links.Holds(dir, s.cfg.Home)
}

// refuseHome refuses the checkout c as a project when its main folder, or
// any checkout of it, is the user's home folder or holds Spiffa's home
// (homeFolder): a home folder kept in git would make every file in it
// publishable, Spiffa's own database too. A folder in no repository has no
// checkouts to publish from, so it is not refused.
func (s *Service) refuseHome(c checkout) error {
	if c.Folder == c.Project && c.Main == c.Project {
		return nil // in no repository
	}
	for _, dir := range append([]string{c.Main, c.Folder}, c.trees...) {
		if s.homeFolder(dir) {
			return forbiddenf("%s is a home folder, yours or Spiffa's (%s), and no project: "+
				"give the folder of a project's own checkout", dir, s.cfg.Home)
		}
	}
	return nil
}
