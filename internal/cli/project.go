package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/projectfile"
)

var errProjectUsage = errors.New("usage: spiffa project | spiffa project add FOLDER | spiffa project check [FOLDER]")

// projects shows the project of this checkout and its checkouts, makes the
// project of a folder known to Spiffa (add), as a publish from it does, or
// reads its spiffa.json again (check).
func (c *command) projects(ctx context.Context) error {
	args := c.opts.args
	switch {
	case len(args) == 0:
		return c.showProject(ctx)
	case args[0] == "add" && len(args) == 2:
		p, err := c.sendProject(ctx, "/api/projects", args[1])
		if err != nil {
			return err
		}
		c.printProject(p)
		return nil
	case args[0] == "check" && len(args) <= 2:
		return c.checkProject(ctx, args[1:])
	}
	return errProjectUsage
}

// sendProject posts the folder, made absolute, to path, and returns the
// project answered.
func (c *command) sendProject(ctx context.Context, path, folder string) (api.Project, error) {
	abs, err := filepath.Abs(folder)
	if err != nil {
		return api.Project{}, fmt.Errorf("resolving %s: %w", folder, err)
	}
	if err := c.connect(ctx); err != nil {
		return api.Project{}, err
	}
	var p api.Project
	err = c.client.Do(ctx, http.MethodPost, path, struct {
		Folder string `json:"folder"`
	}{abs}, &p)
	return p, err
}

// checkProject has the project of the folder given, else of this
// checkout, read its spiffa.json again, and prints whether its settings
// are as allowed, changed and waiting for the owner, or cannot be read.
func (c *command) checkProject(ctx context.Context, args []string) error {
	var folder string
	if len(args) == 1 {
		folder = args[0]
	} else {
		var err error
		if folder, err = c.folder(ctx); err != nil {
			return err
		}
	}
	p, err := c.sendProject(ctx, "/api/projects/check", folder)
	if err != nil {
		return err
	}
	switch {
	case p.SettingsError != "":
		c.println(p.Handle + ": " + projectfile.FileName + ": " + strings.TrimPrefix(p.SettingsError, projectfile.FileName+": "))
	case p.SettingsRequest != "":
		c.println(p.Handle + ": settings changed: request " + p.SettingsRequest[:min(8, len(p.SettingsRequest))] + " waits for the owner")
	default:
		c.println(p.Handle + ": settings as allowed")
	}
	return nil
}

// showProject prints the project whose checkout this folder's is.
func (c *command) showProject(ctx context.Context) error {
	folder, err := c.folder(ctx)
	if err != nil {
		return err
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	var list []api.Project
	if err := c.client.Do(ctx, http.MethodGet, "/api/projects", nil, &list); err != nil {
		return err
	}
	for _, p := range list {
		if slices.ContainsFunc(p.Checkouts, func(co api.Checkout) bool { return co.Folder == folder }) {
			c.printProject(p)
			return nil
		}
	}
	return fmt.Errorf("Spiffa knows no project of %s yet: a publish from it, or spiffa project add, makes it known", folder)
}

// printProject prints a project, its settings and its checkouts.
func (c *command) printProject(p api.Project) {
	rules := make([]string, len(p.Use))
	for i, r := range p.Use {
		rules[i] = r.Match + "=" + r.Use
	}
	use := "game"
	if len(rules) > 0 {
		use = strings.Join(rules, ", ") + ", else game"
	}
	c.println("Project "+p.ID, "  main folder: "+p.Main, "  assets.json: "+p.AssetsPath, "  use: "+use, "  checkouts:")
	for _, co := range p.Checkouts {
		branch := co.Branch
		if branch == "" {
			branch = "no branch"
		}
		c.println("    " + co.Folder + " (" + branch + ")")
	}
}
