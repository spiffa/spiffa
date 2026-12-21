package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spiffa/spiffa/internal/agents"
	"github.com/spiffa/spiffa/internal/install"
	"github.com/spiffa/spiffa/internal/mcp"
	"github.com/spiffa/spiffa/internal/store"
)

var (
	errConnectUsage = errors.New("usage: spiffa connect [CLIENT...] [--hook | --no-hook] [--no-skill] | spiffa connect CLIENT --print [--windows] | spiffa connect --list | spiffa connect --instructions")
	errNotInWSL     = errors.New("--windows is for a Spiffa in WSL: WSL_DISTRO_NAME is not set")
)

// connectClients is spiffa connect: it connects agent clients, the ones
// named, else every one found here. With --print, --list or --instructions
// it only prints: how to add Spiffa to a client, the clients it knows, or
// the instructions for a client without skills. It needs no server.
func (c *command) connectClients(ctx context.Context) error {
	snippet, list, instructions := c.has("print"), c.has("list"), c.has("instructions")
	choices := c.has("hook") || c.has("no-hook") || c.has("no-skill")
	args := c.opts.args
	switch {
	case c.has("hook") && c.has("no-hook"), c.has("windows") && !snippet, choices && (snippet || list || instructions):
	case !snippet && !list && !instructions:
		return c.connectTo(ctx, args)
	case snippet && !list && !instructions && len(args) == 1:
		return c.printSnippet(args[0])
	case list && !snippet && !instructions && len(args) == 0:
		return c.listClients(ctx)
	case instructions && !snippet && !list && len(args) == 0:
		first, _, _ := strings.Cut(mcp.Instructions, "\n\n")
		c.println(first)
		return nil
	}
	return errConnectUsage
}

// connectTo connects the clients ids, else every one found (install.Connect).
func (c *command) connectTo(ctx context.Context, ids []string) error {
	for _, id := range ids {
		if _, ok := agents.Lookup(id); !ok && agents.ValidID(id) {
			return fmt.Errorf("unknown client %s (spiffa connect --list); for any other MCP client: spiffa connect %s --print", id, id)
		}
	}
	env, err := install.FromOS(c.cfg, c.stdout)
	if err != nil {
		return err
	}
	opts := install.ConnectOptions{Skill: !c.has("no-skill")}
	if hook := c.has("hook"); hook || c.has("no-hook") {
		opts.Hook = &hook
	}
	reports, err := install.Connect(ctx, env, ids, opts)
	if err != nil {
		return err
	}
	var not, unsure, says []string
	for _, r := range reports {
		// a client named is to have the entry in the end
		switch {
		case len(r.Failed) == 0 && (len(ids) == 0 || r.Connected()):
		case len(r.Failed) == 0 && r.Unsure:
			unsure = append(unsure, r.Client.Name)
		default:
			not = append(not, r.Client.Name)
		}
	}
	if len(not) > 0 {
		says = append(says, "not connected, or not in full: "+strings.Join(not, ", "))
	}
	if len(unsure) > 0 {
		says = append(says, "Spiffa cannot tell of: "+strings.Join(unsure, ", "))
	}
	if len(says) > 0 {
		return errors.New(strings.Join(says, "; "))
	}
	return nil
}

// disconnect takes what connect gave the clients named back
// (install.Disconnect).
func (c *command) disconnect(ctx context.Context) error {
	if len(c.opts.args) == 0 {
		return errors.New("usage: spiffa disconnect CLIENT...")
	}
	env, err := install.FromOS(c.cfg, c.stdout)
	if err != nil {
		return err
	}
	return install.Disconnect(ctx, env, c.opts.args)
}

// printSnippet prints how to add Spiffa to the client name, one of the
// table's, else any MCP client as the agent name; with --windows to one on
// the Windows side of this WSL.
func (c *command) printSnippet(name string) error {
	if err := store.CheckAgent(name); err != nil {
		return err
	}
	env, err := install.FromOS(c.cfg, io.Discard)
	if err != nil {
		return err
	}
	target, err := install.LocalTarget(env)
	if err != nil {
		return err
	}
	if c.has("windows") {
		if env.Distro == "" {
			return errNotInWSL
		}
		target = target.WindowsSide(env.Distro)
	}
	if client, ok := agents.Lookup(name); ok {
		c.println(install.SnippetFor(client, target).String())
	} else {
		c.println(install.GenericSnippet(name, target).String())
	}
	return nil
}

// listClients prints a line for each client of the table: whether it is on
// this machine and connected, how Spiffa is added to it, and whether someone
// tried it.
func (c *command) listClients(ctx context.Context) error {
	env, err := install.FromOS(c.cfg, io.Discard)
	if err != nil {
		return err
	}
	states, err := install.States(ctx, env)
	if err != nil {
		return err
	}
	for _, s := range states {
		state, how, tried := "not found", "a printed snippet", "untried"
		switch {
		case s.Connected:
			state = "connected"
		case s.Disconnected:
			state = "disconnected"
		case s.Unsure:
			state = "maybe connected"
		case s.Windows:
			state = "on the Windows side"
		case s.Here:
			state = "found"
		}
		switch {
		case s.Windows:
			how = "spiffa connect " + s.Client.ID + " --print --windows"
		case s.Client.Method == agents.TOMLTable:
			how = "its TOML config"
		case s.Client.Method == agents.OwnCommand && (!s.Here || env.Has(s.Client.Add[0])):
			// one found without its add command gets the snippet
			how = "its own command"
		}
		if s.Client.Tried {
			tried = "tried"
		}
		c.println(fmt.Sprintf("%-12s  %s  %s  %s  %s", s.Client.ID, s.Client.Name, state, how, tried))
	}
	return nil
}
