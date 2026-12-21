package cli

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/service"
)

var errDecisionUsage = errors.New("usage: spiffa decision list ASSET | spiffa decision add ASSET --text T --from THREAD[,THREAD] [--ref UUID]... [--retire ID]... | " +
	"spiffa decision update ASSET ID --text T --from THREAD | spiffa decision delete ASSET ID --for THREAD")

// decision lists an asset's decisions in its project's assets.json, or
// adds, updates or deletes one in answer to the owner's Make a decision on
// a thread (--from, --for).
func (c *command) decision(ctx context.Context) error {
	args := c.opts.args
	if len(args) < 2 {
		return errDecisionUsage
	}
	sub, slug := args[0], args[1]
	path := assetPath(slug) + "/-/decisions"
	text, _ := c.value("text")
	from, _ := c.value("from")
	switch {
	case sub == "list" && len(args) == 2:
		return c.listDecisions(ctx, slug, path)
	case sub == "add" && len(args) == 2 && text != "" && from != "":
		return c.writeDecision(ctx, path, service.DecisionInput{Asset: slug, Text: text, From: strings.Split(from, ","),
			Refs: c.opts.values["ref"], Retire: c.opts.values["retire"]})
	case sub == "update" && len(args) == 3 && text != "" && from != "":
		return c.writeDecision(ctx, path, service.DecisionInput{Asset: slug, ID: args[2], Text: text, From: strings.Split(from, ",")})
	case sub == "delete" && len(args) == 3:
		forThread, _ := c.value("for")
		if err := c.connect(ctx); err != nil {
			return err
		}
		var w api.AssetsWrite
		if err := c.client.Do(ctx, http.MethodDelete, path+"/"+url.PathEscape(args[2])+"?for="+url.QueryEscape(forThread), nil, &w); err != nil {
			return err
		}
		c.println(w.Message)
		return nil
	}
	return errDecisionUsage
}

// listDecisions prints the asset's decisions, one a line
// (service.DecisionLine).
func (c *command) listDecisions(ctx context.Context, slug, path string) error {
	if err := c.connect(ctx); err != nil {
		return err
	}
	var log api.DecisionLog
	if err := c.client.Do(ctx, http.MethodGet, path, nil, &log); err != nil {
		return err
	}
	if len(log.Decisions) == 0 {
		c.println("No decisions on " + slug + " yet.")
	}
	for _, d := range log.Decisions {
		c.println(service.DecisionLine(d))
	}
	return nil
}

// writeDecision sends the decision and prints what was written.
func (c *command) writeDecision(ctx context.Context, path string, in service.DecisionInput) error {
	if err := c.connect(ctx); err != nil {
		return err
	}
	var w api.DecisionWrite
	if err := c.client.Do(ctx, http.MethodPost, path, in, &w); err != nil {
		return err
	}
	c.println(service.DecisionWritten(in.Asset, w))
	return nil
}
