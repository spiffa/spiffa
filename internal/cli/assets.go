package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/service"
)

var errAssetsUsage = errors.New("usage: spiffa assets init FOLDER [--strip PREFIX,...] [--dry-run] [--reason TEXT] [--session ID]\n" +
	"       spiffa assets pending [--project DIR] [--json] | spiffa assets pick ASSET... | spiffa assets pick --all\n" +
	"       spiffa assets adopt [--project DIR] [--reason TEXT] [--session ID]")

// assets writes the first assets.json of the project in a checkout (init),
// lists the project's assets.json changes held for a branch (pending),
// writes them into this worktree's file (pick), or holds the main
// checkout's uncommitted changes for a branch (adopt).
func (c *command) assets(ctx context.Context) error {
	args := c.opts.args
	if len(args) > 0 {
		switch args[0] {
		case "pending":
			return c.pendingAssets(ctx)
		case "pick":
			return c.pickAssets(ctx)
		case "adopt":
			return c.adoptAssets(ctx)
		}
	}
	if len(args) != 2 || args[0] != "init" {
		return errAssetsUsage
	}
	folder, err := filepath.Abs(args[1])
	if err != nil {
		return fmt.Errorf("resolving %s: %w", args[1], err)
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	reason, _ := c.value("reason")
	session, _ := c.value("session")
	body := map[string]any{"folder": folder, "strip": c.commaList("strip"), "dryRun": c.has("dry-run"), "reason": reason, "session": session}
	const path = "/api/projects/assets-init"
	switch {
	case c.has("dry-run"):
		var plan api.AssetsInitPlan
		if err := c.client.Do(ctx, http.MethodPost, path, body, &plan); err != nil {
			return err
		}
		c.println(planText(plan))
	case c.agent != "":
		var r api.Request
		if err := c.client.Do(ctx, http.MethodPost, path, body, &r); err != nil {
			return err
		}
		c.println(service.AskedWords(r))
	default:
		var w api.AssetsWrite
		if err := c.client.Do(ctx, http.MethodPost, path, body, &w); err != nil {
			return err
		}
		c.println(w.Message)
	}
	return nil
}

// projectFolder is the folder --project names, else this one, absolute.
func (c *command) projectFolder() (string, error) {
	dir, _ := c.value("project")
	abs, err := filepath.Abs(cmp.Or(dir, "."))
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", dir, err)
	}
	return abs, nil
}

// pendingAssets prints the pending assets.json changes of the project of
// --project (this folder by default), one a line, or with --json as JSON.
func (c *command) pendingAssets(ctx context.Context) error {
	if len(c.opts.args) != 1 {
		return errAssetsUsage
	}
	folder, err := c.projectFolder()
	if err != nil {
		return err
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	var list api.PendingList
	if err := c.client.Do(ctx, http.MethodGet, "/api/projects/pending?"+url.Values{"folder": {folder}}.Encode(), nil, &list); err != nil {
		return err
	}
	if c.has("json") {
		return c.printJSON(list)
	}
	c.println(service.PendingWords(list))
	return nil
}

// pickAssets writes the pending changes of the assets named, or with --all
// every one, into the assets.json of this folder's checkout, an agent's
// own worktree; never the main checkout.
func (c *command) pickAssets(ctx context.Context) error {
	names := c.opts.args[1:]
	if c.has("all") == (len(names) > 0) {
		return errAssetsUsage
	}
	here, err := filepath.Abs(".")
	if err != nil {
		return err
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	var pick api.PendingPick
	body := map[string]any{"folder": here, "assets": names, "all": c.has("all")}
	if err := c.client.Do(ctx, http.MethodPost, "/api/projects/pending/pick", body, &pick); err != nil {
		return err
	}
	c.println(service.PickWords(pick))
	return nil
}

// adoptAssets holds the uncommitted assets.json changes of the main
// checkout of the project of --project for a branch, and restores its
// file: an agent asks the owner, in its --session, with its --reason; the
// owner adopts at once.
func (c *command) adoptAssets(ctx context.Context) error {
	if len(c.opts.args) != 1 {
		return errAssetsUsage
	}
	folder, err := c.projectFolder()
	if err != nil {
		return err
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	reason, _ := c.value("reason")
	session, _ := c.value("session")
	body := map[string]any{"folder": folder, "reason": reason, "session": session}
	const path = "/api/projects/assets-adopt"
	if c.agent != "" {
		var r api.Request
		if err := c.client.Do(ctx, http.MethodPost, path, body, &r); err != nil {
			return err
		}
		c.println(service.AskedWords(r))
		return nil
	}
	var res api.AdoptResult
	if err := c.client.Do(ctx, http.MethodPost, path, body, &res); err != nil {
		return err
	}
	c.println(res.Message)
	return nil
}

// planText is the first fill's plan in words: "Strips: <prefix>, …" when
// it strips any, a line an entry, "<name>
// <kind>  <use>  <status> v<n>  ← <slug>[, <slug>]", then the merges, the
// assets kept under their full slug and those left out, each under its
// heading, when there are any.
func planText(plan api.AssetsInitPlan) string {
	var lines []string
	if len(plan.Strip) > 0 {
		lines = append(lines, "Strips: "+strings.Join(plan.Strip, ", "))
	}
	for _, e := range plan.Entries {
		lines = append(lines, fmt.Sprintf("%s  %s  %s  %s v%d  ← %s", e.Name, e.Kind, e.Use, e.Status, e.Version, strings.Join(e.From, ", ")))
	}
	if len(plan.Merges) > 0 {
		lines = append(lines, "Merges:")
		for _, m := range plan.Merges {
			lines = append(lines, "  "+m.Name+" ← "+strings.Join(m.Slugs, ", "))
		}
	}
	for _, notes := range []struct {
		heading string
		list    []api.InitNote
	}{{"Kept full slug:", plan.Kept}, {"Left out:", plan.Left}} {
		if len(notes.list) > 0 {
			lines = append(lines, notes.heading)
			for _, n := range notes.list {
				lines = append(lines, "  "+n.Slug+": "+n.Why)
			}
		}
	}
	if len(lines) == 0 {
		return "No assets to write."
	}
	return strings.Join(lines, "\n")
}
