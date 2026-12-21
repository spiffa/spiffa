package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/service"
)

var errURLUsage = errors.New("usage: spiffa url [ASSET [N]] [--thread ID] [--json]")

// urls prints the links to a page as MCP's get_link gives them, the local
// and the remote one (service.LinkLines), or with --json the API's answer
// (api.LinkAnswer): the Assets page, an asset at its newest or version N of
// it, and with --thread a thread on it, or on its own asset without ASSET,
// at its version unless N is given.
func (c *command) urls(ctx context.Context) error {
	args := c.opts.args
	if len(args) > 2 {
		return errURLUsage
	}
	slug, n := "", 0
	if len(args) > 0 {
		slug = args[0]
	}
	if len(args) == 2 {
		var err error
		if n, err = strconv.Atoi(args[1]); err != nil || n < 1 {
			return errURLUsage
		}
	}
	thread, _ := c.value("thread")
	if err := c.connect(ctx); err != nil {
		return err
	}
	var l api.LinkAnswer
	if err := c.client.Do(ctx, http.MethodGet, linkPath(slug, n, thread), nil, &l); err != nil {
		return err
	}
	if c.has("json") {
		return c.printJSON(l)
	}
	c.println(service.LinkLines(l))
	return nil
}

// withRemote is the link to an asset, or version n of it, as publish,
// promote and open print it: the local link, then its remote link while
// remote access is up (service.WithRemote). When the server cannot tell the links
// it is the local link alone, the asset's old address (/a/<slug>), which
// leads to it, and stderr says why in one line: the action the link
// follows is done, and must not seem to have failed.
func (c *command) withRemote(ctx context.Context, slug string, n int) string {
	var l api.LinkAnswer
	if err := c.client.Do(ctx, http.MethodGet, linkPath(slug, n, ""), nil, &l); err != nil {
		fmt.Fprintf(c.stderr, "spiffa: remote link unavailable: %v\n", err)
		return api.OldAssetURL(c.cfg.URL(), slug, n)
	}
	return service.WithRemote(l.Links)
}

// linkPath is the API path of a page's links (GET /api/link).
func linkPath(slug string, n int, thread string) string {
	q := url.Values{}
	if slug != "" {
		q.Set("asset", slug)
	}
	if n > 0 {
		q.Set("version", strconv.Itoa(n))
	}
	if thread != "" {
		q.Set("thread", thread)
	}
	return "/api/link?" + q.Encode()
}
