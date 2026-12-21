package agents

import (
	"regexp"
	"slices"
	"strings"
)

// Identity is who a command runs as, and why.
type Identity struct {
	// Agent is the agent's ID, "" for the owner.
	Agent string
	// Source is what named it: "--as", "SPIFFA_AGENT", "AI_AGENT" or a
	// marker's Env; "" for the owner.
	Source string
	// Also are the other agents' markers that are set, each as "ENV (id)",
	// such as a Codex started inside Claude Code leaves.
	Also []string
}

// Identify is who a command runs as, read through getenv:
//  1. as (--as), when not empty;
//  2. else SPIFFA_AGENT, when not empty;
//  3. else AI_AGENT, unless it is falsy (aiAgent);
//  4. else the first marker that is set, in table order: Clients, then
//     Harnesses;
//  5. else the owner.
//
// The markers of agents other than the one it names go into Also.
func Identify(as string, getenv func(string) string) Identity {
	var id Identity
	switch {
	case as != "":
		id.Agent, id.Source = as, "--as"
	case getenv("SPIFFA_AGENT") != "":
		id.Agent, id.Source = getenv("SPIFFA_AGENT"), "SPIFFA_AGENT"
	default:
		if agent, ok := aiAgent(getenv("AI_AGENT")); ok {
			id.Agent, id.Source = agent, "AI_AGENT"
		}
	}
	for _, m := range markers() {
		if !m.set(getenv) {
			continue
		}
		switch {
		case id.Agent == "":
			id.Agent, id.Source = m.id, m.Env
		case m.id != id.Agent:
			id.Also = append(id.Also, m.Env+" ("+m.id+")")
		}
	}
	return id
}

// MarkerEnv is every variable Identify reads (SPIFFA_AGENT, AI_AGENT and
// every marker's), sorted, each once: a test blanks them, so that it runs
// as the owner inside any agent's shell.
func MarkerEnv() []string {
	names := []string{"SPIFFA_AGENT", "AI_AGENT"}
	for _, m := range markers() {
		names = append(names, m.Env)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// marker is a Marker with the ID of the client or harness it names.
type marker struct {
	Marker
	id string
}

// set reports whether the marker is set: its variable holds its Value, or
// any value when Value is "".
func (m Marker) set(getenv func(string) string) bool {
	v := getenv(m.Env)
	return v != "" && (m.Value == "" || v == m.Value)
}

// markers are the markers of both tables in identity order: Clients, then
// Harnesses.
func markers() []marker {
	var all []marker
	for _, c := range Clients {
		for _, m := range c.Markers {
			all = append(all, marker{m, c.ID})
		}
	}
	for _, h := range Harnesses {
		for _, m := range h.Markers {
			all = append(all, marker{m, h.ID})
		}
	}
	return all
}

// versioned is an AI_AGENT value of the form NAME_VERSION_KIND or
// NAME/VERSION/KIND, as Claude Code sets it (claude-code_2-1-341_agent):
// its NAME (1) is the agent, so that each version is not an agent of its
// own.
var versioned = regexp.MustCompile(`^(.+?)[_/][0-9][^_/]*[_/][^_/]+$`)

// notSlug is a run of characters an ID does not have.
var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

// aiAgent is the agent an AI_AGENT value names; false when the value is
// falsy (empty, 0, false, no or off). The value is trimmed and lowercased,
// and taken as NAME when it is NAME_VERSION_KIND (versioned). github-copilot
// and github-copilot-cli are copilot. Any other value becomes a slug: runs
// of characters outside a-z and 0-9 become '-', which is trimmed from both
// ends, then it is cut to 40 characters and trimmed again. A slug that is
// not a valid ID, such as 1's, is the agent "agent".
func aiAgent(value string) (string, bool) {
	v := strings.ToLower(strings.TrimSpace(value))
	switch v {
	case "", "0", "false", "no", "off":
		return "", false
	}
	if m := versioned.FindStringSubmatch(v); m != nil {
		v = m[1]
	}
	if v == "github-copilot" || v == "github-copilot-cli" {
		return "copilot", true
	}
	slug := strings.Trim(notSlug.ReplaceAllString(v, "-"), "-")
	slug = strings.Trim(slug[:min(len(slug), 40)], "-")
	if !ValidID(slug) {
		return "agent", true
	}
	return slug, true
}
