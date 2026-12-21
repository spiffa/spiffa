package cli

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

var errCategoryUsage = errors.New("usage: spiffa category ASSET [CATEGORY | --clear]")

// category prints an asset's category, a part's with its root's name; with
// a category it sets it, and --clear sets none, writing it into the
// asset's entry in this checkout's assets.json (api.CategorySet).
func (c *command) category(ctx context.Context) error {
	args := c.opts.args
	clear := c.has("clear")
	if len(args) == 0 || len(args) > 2 || clear && len(args) == 2 {
		return errCategoryUsage
	}
	slug := args[0]
	if len(args) == 1 && !clear {
		return c.showCategory(ctx, slug)
	}
	var category string
	if !clear {
		category = args[1]
	}
	folder, err := c.folder(ctx)
	if err != nil {
		return err
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	var set api.CategorySet
	in := map[string]string{"category": category, "folder": folder}
	if err := c.client.Do(ctx, http.MethodPut, assetPath(slug)+"/-/category", in, &set); err != nil {
		return err
	}
	c.println(service.CategoryWords(set, category))
	return nil
}

// showCategory prints `<slug>  <category>`, none when it has none, and a
// part's with `(<root>'s)` after it.
func (c *command) showCategory(ctx context.Context, slug string) error {
	if err := c.connect(ctx); err != nil {
		return err
	}
	var a api.AssetDetail
	if err := c.client.Do(ctx, http.MethodGet, assetPath(slug), nil, &a); err != nil {
		return err
	}
	line := a.Slug + "  " + cmp.Or(a.Category, "none")
	if a.Kind != "code" && strings.Contains(a.Slug, "/") && a.Category != "" {
		line += "  (" + store.RootOf(a.Slug) + "'s)"
	}
	c.println(line)
	return nil
}
