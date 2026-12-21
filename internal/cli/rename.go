package cli

import (
	"context"
	"errors"
	"net/http"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/service"
)

var errRenameUsage = errors.New("usage: spiffa rename OLD NEW [--entry-of ASSET] [--reason TEXT] [--session ID]")

// rename renames an asset to a flat slug, with its parts, the old slugs
// leading on to them; with --entry-of it takes that asset's assets.json
// entry. An agent's asks the owner, in its --session, with its --reason;
// the owner's renames at once.
func (c *command) rename(ctx context.Context) error {
	if len(c.opts.args) != 2 {
		return errRenameUsage
	}
	from, to := c.opts.args[0], c.opts.args[1]
	if err := c.connect(ctx); err != nil {
		return err
	}
	entryOf, _ := c.value("entry-of")
	if c.agent != "" {
		reason, _ := c.value("reason")
		session, _ := c.value("session")
		var r api.Request
		in := service.RequestInput{Kind: "rename", Asset: from, To: to, EntryOf: entryOf, Reason: reason, Session: session}
		if err := c.client.Do(ctx, http.MethodPost, "/api/requests", in, &r); err != nil {
			return err
		}
		c.println(service.AskedWords(r))
		return nil
	}
	var got api.Renamed
	if err := c.client.Do(ctx, http.MethodPost, assetPath(from)+"/-/rename", service.RenameInput{To: to, EntryOf: entryOf}, &got); err != nil {
		return err
	}
	c.println("Renamed " + got.From + " to " + got.Slug + ".")
	for _, p := range got.Parts {
		c.println("Renamed " + p.From + " to " + p.To + ".")
	}
	if got.Message != "" {
		c.println(got.Message)
	}
	return nil
}
