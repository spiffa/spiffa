package cli

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/service"
)

var (
	errArchiveUsage      = errors.New("usage: spiffa archive ASSET [--reason TEXT] [--session ID]")
	errRequestPurgeUsage = errors.New("usage: spiffa request purge ASSET N [--reason TEXT] [--session ID]")
)

// archive archives an asset: the owner's at once, and an agent's own asset
// that has nothing of the owner's on it; for any other, an agent's archive
// asks the owner, in its --session, with its --reason.
func (c *command) archive(ctx context.Context) error {
	if len(c.opts.args) != 1 {
		return errArchiveUsage
	}
	slug := c.opts.args[0]
	if err := c.connect(ctx); err != nil {
		return err
	}
	reason, _ := c.value("reason")
	session, _ := c.value("session")
	var got api.Archived
	if err := c.client.Do(ctx, http.MethodPost, assetPath(slug)+"/-/archive", service.ArchiveInput{Reason: reason, Session: session}, &got); err != nil {
		return err
	}
	if got.Request != nil {
		c.println(service.AskedWords(*got.Request))
		return nil
	}
	c.println("Archived " + slug + ".")
	return nil
}

// request asks the owner, as an agent, to remove the files of version N of
// an asset (request purge), in its --session, with its --reason. The owner
// purges at once (spiffa purge).
func (c *command) request(ctx context.Context) error {
	args := c.opts.args
	if len(args) != 3 || args[0] != "purge" {
		return errRequestPurgeUsage
	}
	n, err := strconv.Atoi(args[2])
	if err != nil || n < 1 {
		return errRequestPurgeUsage
	}
	if c.agent == "" {
		return errors.New("the owner purges at once: spiffa purge ASSET N")
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	reason, _ := c.value("reason")
	session, _ := c.value("session")
	var r api.Request
	in := service.RequestInput{Kind: "purge", Asset: args[1], Version: n, Reason: reason, Session: session}
	if err := c.client.Do(ctx, http.MethodPost, "/api/requests", in, &r); err != nil {
		return err
	}
	c.println(service.AskedWords(r))
	return nil
}

// requests lists the requests waiting for the owner, the newest first,
// and with --all the decided ones after them.
func (c *command) requests(ctx context.Context) error {
	if len(c.opts.args) != 0 {
		return errors.New("usage: spiffa requests [--all]")
	}
	status := "pending"
	if c.has("all") {
		status = "all"
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	var list []api.Request
	if err := c.client.Do(ctx, http.MethodGet, "/api/requests?status="+status, nil, &list); err != nil {
		return err
	}
	c.println(service.RequestsText(list, c.has("all")))
	return nil
}
