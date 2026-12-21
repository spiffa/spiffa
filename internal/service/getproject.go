package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/store"
)

// ProjectView is the project ref names (ScopeOf) as an agent starts work
// on it: its handle and name, its approved guide, the decisions in its
// assets.json as Spiffa sees the main checkout's (with the changes held for
// a branch), each on the slug of the asset bound to its entry, else on the
// entry's name; the profiles it sees, its approved scene styles, the
// folders it publishes from (AllowedFolders), and its pending settings
// request and settings error. A call in no project is refused. Only a
// local agent learns the project of a folder Spiffa does not know
// yet; anyone else's read of one is a store.ErrNotFound (readScopeOf).
func (s *Service) ProjectView(ctx context.Context, who Who, project string) (api.ProjectView, error) {
	if strings.TrimSpace(project) == "" {
		return api.ProjectView{}, invalidf("project: give any folder of your checkout: your working directory")
	}
	scopeOf := s.readScopeOf
	if who.Local && who.Principal.Kind == "agent" {
		scopeOf = s.ScopeOf // an agent's first look at its checkout learns the project
	}
	sc, err := scopeOf(ctx, project)
	if err != nil {
		return api.ProjectView{}, err
	}
	p, err := s.st.Project(ctx, sc.ID)
	if err != nil {
		return api.ProjectView{}, err
	}
	ap, err := s.apiProject(ctx, p)
	if err != nil {
		return api.ProjectView{}, err
	}
	out := api.ProjectView{Handle: p.Handle, Name: p.Name, SceneStyles: []string{}, SettingsRequest: ap.SettingsRequest,
		SettingsError: ap.SettingsError}
	if ap.Settings != nil {
		out.Guide, out.SceneStyles = ap.Settings.Guide, ap.Settings.SceneStyles
	}
	if out.Decisions, err = s.projectDecisions(ctx, p); err != nil {
		return api.ProjectView{}, err
	}
	if out.Profiles, err = s.Profiles(ctx, project, ""); err != nil {
		return api.ProjectView{}, err
	}
	if out.Folders, err = s.AllowedFolders(ctx, sc); err != nil {
		return api.ProjectView{}, err
	}
	out.Folders = orNone(out.Folders)
	return out, nil
}

// projectDecisions are the decisions in the assets.json of p's main
// checkout as Spiffa sees it, in the file's order; none without the file.
func (s *Service) projectDecisions(ctx context.Context, p store.Project) ([]api.DecisionLine, error) {
	out := []api.DecisionLine{}
	_, f, err := s.readAssets(ctx, p, p.Main)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, kindError{fmt.Sprintf("%s in %s cannot be read: %v", p.AssetsPath, p.Main, err), store.ErrConflict}
	}
	for _, e := range f.Assets {
		if len(e.Decisions) == 0 {
			continue
		}
		asset := e.Name
		bound, err := s.st.AssetsByEntry(ctx, p.ID, e.ID)
		if err != nil {
			return nil, err
		}
		if len(bound) > 0 {
			asset = bound[0].Slug
		}
		for _, d := range e.Decisions {
			out = append(out, api.DecisionLine{Asset: asset, ID: d.ID, Text: d.Text})
		}
	}
	return out, nil
}

// ProjectWords is a project as get_project answers it: its handle and
// name, then a section each for its settings request or error, the folders
// it publishes from, its profiles, its scene styles and its decisions, and
// last its guide, in full.
func ProjectWords(v api.ProjectView) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Project %s", v.Handle)
	if v.Name != "" && v.Name != v.Handle {
		fmt.Fprintf(&b, " (%s)", v.Name)
	}
	b.WriteString("\n")
	if v.SettingsRequest != "" {
		fmt.Fprintf(&b, "Settings: its changed spiffa.json, request %s, waits for the owner; the allowed settings apply until then.\n", id8(v.SettingsRequest))
	}
	if v.SettingsError != "" {
		fmt.Fprintf(&b, "Settings error: %s; the allowed settings apply.\n", v.SettingsError)
	}
	section(&b, "Folders you publish from", v.Folders, func(f string) string { return f })
	section(&b, "Looks (render profiles)", v.Profiles, func(p api.Profile) string {
		if p.Title == "" || p.Title == p.ID {
			return p.ID
		}
		return p.ID + ": " + p.Title
	})
	section(&b, "Scene styles", v.SceneStyles, func(s string) string { return s })
	section(&b, "Decisions", v.Decisions, func(d api.DecisionLine) string { return d.Asset + "  " + d.ID + "  " + d.Text })
	if v.Guide == "" {
		b.WriteString("Guide: none\n")
	} else {
		b.WriteString("Guide:\n" + v.Guide)
	}
	return b.String()
}

// section writes the list under its name, an item a line, or that it has
// none.
func section[T any](b *strings.Builder, name string, list []T, line func(T) string) {
	if len(list) == 0 {
		fmt.Fprintf(b, "%s: none\n", name)
		return
	}
	b.WriteString(name + ":\n")
	for _, item := range list {
		b.WriteString("- " + line(item) + "\n")
	}
}
