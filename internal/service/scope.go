package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/git"
	"github.com/spiffa/spiffa/internal/store"
)

// Scope is the project a call works in: its id, handle and main folder,
// and Folder, the caller's checkout of it ("" when the call named the
// project by its handle). The zero Scope is no project: every project's.
// None is no project too, but a read of an asset by its slug finds only
// the one in no project (NoProjectRef).
type Scope struct {
	ID, Handle, Main, Folder string
	None                     bool
}

// NoProjectRef is the project ref, and the reserved handle in page
// addresses (/p/-/a/<slug>), of the assets in no project: a lookup of an
// asset by its slug finds only the one in no project, even when a
// project's asset has the slug too (lookup); anything else is in no
// project, as with no ref.
const NoProjectRef = store.InNoProject

// lookup is the project id a lookup of an asset by its slug is given
// (store.AssetBySlug): store.InNoProject for None, else ID.
func (sc Scope) lookup() string {
	if sc.None {
		return store.InNoProject
	}
	return sc.ID
}

// ScopeOf is the project ref names: "" none (Scope{}), a project's handle,
// or an absolute folder of a checkout of it, whose project is learnt as a
// publish learns it (learn). Anything else that is not absolute, a folder
// that is not there, and one in a repository but in none of its checkouts
// (such as one inside .git) are refused. The project's settings are read
// again when its HEAD moved (RefreshSettings).
func (s *Service) ScopeOf(ctx context.Context, ref string) (Scope, error) {
	sc, err := s.scopeOf(ctx, ref)
	if err != nil || sc.ID == "" {
		return sc, err
	}
	return sc, s.refreshSettings(ctx, sc.ID, false)
}

// readScopeOf is ScopeOf for a call that only reads, such as a GET: a
// folder of a project Spiffa does not know yet is that project's scope,
// with no handle, and is not learnt, so the call creates no project and
// takes no handle; it finds nothing in it.
func (s *Service) readScopeOf(ctx context.Context, ref string) (Scope, error) {
	sc, err := s.scope(ctx, ref, false)
	if err != nil || sc.ID == "" || sc.Handle == "" {
		return sc, err
	}
	return sc, s.refreshSettings(ctx, sc.ID, false)
}

// scopeOf is ScopeOf without reading the settings.
func (s *Service) scopeOf(ctx context.Context, ref string) (Scope, error) {
	return s.scope(ctx, ref, true)
}

// scope is scopeOf, which learns the project of a folder when learn says
// so; else an unknown one is its scope with no handle.
func (s *Service) scope(ctx context.Context, ref string, learn bool) (Scope, error) {
	switch {
	case ref == "":
		return Scope{}, nil
	case ref == NoProjectRef:
		return Scope{None: true}, nil
	}
	if !filepath.IsAbs(ref) {
		if store.HandleFor(ref, "") != ref {
			return Scope{}, invalidf("project %q: give a project's handle, or an absolute folder of its checkout: your working directory", ref)
		}
		p, err := s.st.ProjectByHandle(ctx, ref)
		if errors.Is(err, store.ErrNotFound) {
			return Scope{}, notFoundf("no project %s", ref)
		}
		if err != nil {
			return Scope{}, err
		}
		return Scope{ID: p.ID, Handle: p.Handle, Main: p.Main}, nil
	}
	if err := s.mayOpen(ctx, ref); err != nil {
		return Scope{}, err
	}
	notCheckout := invalidf("%s is no checkout of a project: give your working directory", ref)
	if _, err := os.Stat(ref); err != nil {
		return Scope{}, notCheckout
	}
	c, err := checkoutAt(ctx, ref)
	if err != nil {
		return Scope{}, err
	}
	if c.Folder == "" || c.Folder != c.Project && c.Folder != c.Main && !slices.Contains(c.trees, c.Folder) {
		return Scope{}, notCheckout
	}
	if err := s.refuseHome(c); err != nil {
		return Scope{}, err
	}
	if !learn {
		p, err := s.st.Project(ctx, c.Project)
		switch {
		case errors.Is(err, store.ErrNotFound):
			return Scope{ID: c.Project, Main: c.Main, Folder: c.Folder}, nil
		case err != nil:
			return Scope{}, err
		}
		return Scope{ID: p.ID, Handle: p.Handle, Main: p.Main, Folder: c.Folder}, nil
	}
	p, err := s.learnt(ctx, c)
	if err != nil {
		return Scope{}, err
	}
	return Scope{ID: p.ID, Handle: p.Handle, Main: p.Main, Folder: c.Folder}, nil
}

// learnt is the project of the checkout c, kept first (learn) unless it is
// there as c has it.
func (s *Service) learnt(ctx context.Context, c checkout) (store.Project, error) {
	p, err := s.st.Project(ctx, c.Project)
	if err == nil && p.Main == c.Main && p.Handle != "" {
		return p, nil
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return store.Project{}, err
	}
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		var err error
		p, err = tx.EnsureProject(store.Project{ID: c.Project, Main: c.Main})
		return err
	})
	return p, err
}

// KnowProjects gives every project a handle, as a server starts: first
// those with none, the oldest first, then a projects row to each project
// assets name that has none, its main folder learnt from the project as a
// publish learns it (checkoutAt), else the project's id.
func (s *Service) KnowProjects(ctx context.Context) error {
	if err := s.st.Write(ctx, func(tx *store.Tx) error { return tx.GiveHandles() }); err != nil {
		return err
	}
	unknown, err := s.st.UnknownProjects(ctx)
	if err != nil {
		return err
	}
	for _, id := range unknown {
		main := id
		if c, err := checkoutAt(ctx, id); err == nil && c.Project == id {
			main = c.Main
		} else if ctx.Err() != nil {
			return ctx.Err()
		}
		err := s.st.Write(ctx, func(tx *store.Tx) error {
			_, err := tx.EnsureProject(store.Project{ID: id, Main: main})
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// treesOf lists the folders of the checkouts of the repository at dir, as
// git lists them; none outside a repository.
func treesOf(ctx context.Context, dir string) []string {
	trees, _ := git.Worktrees(ctx, dir)
	out := make([]string, len(trees))
	for i, w := range trees {
		out[i] = w.Path
	}
	return out
}

// StartupWarnings are what the server logs as it starts: the warnings of
// its settings (config.Config.Warnings), and with no SPIFFA_ROOTS, which
// no longer defaults to any folder, the projects with no approved settings,
// whose agents publish from their checkouts alone.
func (s *Service) StartupWarnings(ctx context.Context) ([]string, error) {
	out := slices.Clone(s.cfg.Warnings)
	if len(s.cfg.Roots) > 0 {
		return out, nil
	}
	list, err := s.st.Projects(ctx)
	if err != nil {
		return nil, err
	}
	var without []string
	for _, p := range list {
		if p.Settings == nil {
			without = append(without, cmp.Or(p.Handle, p.ID))
		}
	}
	if len(without) > 0 {
		out = append(out, fmt.Sprintf("SPIFFA_ROOTS is not set, and since 0.2.0 it names no folder by default: %s publish from their checkouts alone "+
			"until the owner allows the roots their spiffa.json gives; set SPIFFA_ROOTS in %s for folders every project publishes from",
			strings.Join(without, ", "), filepath.Join(s.cfg.Home, config.SettingsFile)))
	}
	return out, nil
}
