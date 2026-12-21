package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spiffa/spiffa/internal/agents"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/store"
)

// whoamiAnswer is what spiffa whoami --json prints.
type whoamiAnswer struct {
	Agent  string   `json:"agent"`
	Name   string   `json:"name"` // the agent's DisplayName, or "the owner"
	Source string   `json:"source"`
	Also   []string `json:"also,omitempty"`
	// Terminal: stdin is an interactive terminal.
	Terminal bool `json:"terminal"`
	// OwnerOnly: the owner-only commands (ownerOnly) run here: no agent is
	// named or marked, and stdin is a terminal or --owner is given.
	OwnerOnly bool     `json:"ownerOnly"`
	MaxWaitS  int      `json:"maxWaitS,omitempty"`
	Markers   []string `json:"markers"` // every name Identify reads (agents.MarkerEnv)
}

// errWhoamiUsage is the usage of spiffa whoami.
var errWhoamiUsage = errors.New("usage: spiffa whoami [--as NAME] [--json]")

// whoami says who spiffa runs as here, and why: the agent and what named
// it, the other agents' markers that are set, and how long an MCP wait for
// feedback lasts for it; or the owner. --json says it all, with every
// variable it reads, and whether the owner-only commands run here. It
// needs no settings and no server. A name no agent can have is refused, as
// every command refuses it.
func (c *command) whoami() error {
	if len(c.opts.args) > 0 {
		return errWhoamiUsage
	}
	id := c.identity
	answer := whoamiAnswer{Agent: id.Agent, Name: "the owner", Source: id.Source, Also: id.Also, Terminal: c.terminal,
		OwnerOnly: id.Agent == "" && (c.terminal || c.has("owner")), Markers: agents.MarkerEnv()}
	if id.Agent != "" {
		if err := store.CheckAgent(id.Agent); err != nil {
			return err
		}
		answer.Name = agents.DisplayName(id.Agent)
		answer.MaxWaitS = int(agents.WaitLimit(id.Agent).Seconds())
	}
	if c.has("json") {
		return c.printJSON(answer)
	}
	if id.Agent == "" {
		c.println("the owner: no agent is named (--as, SPIFFA_AGENT, AI_AGENT) and no known agent's marker is set")
		return nil
	}
	lines := []string{id.Agent + " (" + answer.Name + "), from " + id.Source}
	if len(id.Also) > 0 {
		lines = append(lines, "also set: "+strings.Join(id.Also, ", "))
	}
	lines = append(lines, "waits for feedback up to "+strconv.Itoa(answer.MaxWaitS)+" s in MCP calls")
	c.println(lines...)
	return nil
}

// ownerOnly tells whether the command is one of the owner's that act at
// once: pair, remote with a mode, token list and revoke, purge, rename,
// archive, gc and assets init without --dry-run, profile record, assets
// adopt, project add of a folder on the network, and install with --remote.
// Run as the owner, these need an interactive terminal or --owner (ownerGate).
func ownerOnly(name string, o options) bool {
	sub := ""
	if len(o.args) > 0 {
		sub = o.args[0]
	}
	switch name {
	case "pair", "purge", "rename", "archive":
		return true
	case "gc":
		return !o.set["dry-run"]
	case "install":
		_, remote := o.values["remote"]
		return remote
	case "remote":
		return sub != ""
	case "token":
		return sub == "list" || sub == "revoke"
	case "profile":
		return sub == "record"
	case "assets":
		return sub == "adopt" || (sub == "init" && !o.set["dry-run"])
	case "project":
		if sub != "add" || len(o.args) != 2 {
			return false
		}
		folder, err := filepath.Abs(o.args[1])
		return err != nil || links.OnNetwork(folder)
	}
	return false
}

// errOwnerWithAgent is ownerGate's when --owner is given where spiffa runs
// as an agent.
var errOwnerWithAgent = errors.New("--owner")

// ownerGate refuses --owner where spiffa runs as an agent, named or
// marked, whatever the command. An agent then gets each command's own rule
// for agents, a request or a refusal. Run as the owner, an owner-only
// command (ownerOnly) needs an interactive terminal or --owner: a shell
// spiffa knows no agent by, such as an unknown harness's, gets a refusal
// that says how to name the agent. So does install with a setting of the
// owner's in the environment that spiffa.env does not hold
// (config.OwnersInEnvironment).
func (c *command) ownerGate(name string) error {
	var owners []string
	if name == "install" {
		// install keeps them in spiffa.env, as it does what --remote says, or in
		// the server's service
		var err error
		if owners, err = config.OwnersInEnvironment(c.cfg.Home, os.Getenv); err != nil {
			return err
		}
	}
	if c.agent != "" {
		if _, given := c.value("remote"); len(owners) > 0 && !given {
			says := "how other devices reach Spiffa"
			if owners[0] == "SPIFFA_ROOTS" {
				says = "which folders every agent may publish from"
			}
			return fmt.Errorf("%s is set in the environment, and %s is the owner's to say: leave it out, or have the owner run install", owners[0], says)
		}
		if c.has("owner") {
			return fmt.Errorf("%w: spiffa runs as %s here (from %s); the owner's commands run in the owner's own terminal", errOwnerWithAgent, c.agent, c.identity.Source)
		}
		return nil
	}
	if !ownerOnly(name, c.opts) && len(owners) == 0 || c.terminal || c.has("owner") {
		return nil
	}
	if (name == "token" || name == "profile" || name == "assets" || name == "project") && len(c.opts.args) > 0 {
		name += " " + c.opts.args[0]
	}
	return fmt.Errorf("%s is the owner's, and spiffa runs without a terminal here: an agent names itself with --as NAME or SPIFFA_AGENT (spiffa whoami); the owner's own script adds --owner", name)
}
