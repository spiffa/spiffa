package cli

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/agents"
)

// ownerLine is whoami's first line for the owner.
const ownerLine = "the owner: no agent is named (--as, SPIFFA_AGENT, AI_AGENT) and no known agent's marker is set\n"

// whoami says who spiffa runs as here, from what, and the other agents'
// markers it saw; --json says it all, with every name it reads.
func TestWhoami(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if out := e.ok("whoami"); out != ownerLine {
		t.Errorf("whoami as the owner: %q, want %q", out, ownerLine)
	}

	var codex whoamiAnswer
	if err := json.Unmarshal([]byte(e.with("CODEX_THREAD_ID=x").ok("whoami", "--json")), &codex); err != nil {
		t.Fatal(err)
	}
	if codex.Agent != "codex" || codex.Name != "Codex" || codex.Source != "CODEX_THREAD_ID" || codex.MaxWaitS != 100 || codex.Also != nil {
		t.Errorf("whoami --json in Codex: %+v", codex)
	}
	for _, name := range []string{"CLAUDECODE", "GEMINI_CLI", "AI_AGENT", "SPIFFA_AGENT"} {
		if !slices.Contains(codex.Markers, name) {
			t.Errorf("whoami --json: markers %q lack %s", codex.Markers, name)
		}
	}

	nested := e.with("CLAUDECODE=1", "CODEX_THREAD_ID=x").ok("whoami")
	if want := "claude-code (Claude Code), from CLAUDECODE\nalso set: CODEX_THREAD_ID (codex)\nwaits for feedback up to 3600 s in MCP calls\n"; nested != want {
		t.Errorf("whoami in Codex in Claude Code: %q, want %q", nested, want)
	}
	if out := e.with("SPIFFA_AGENT=bot-1").ok("whoami", "--as", "gemini-cli"); out != "gemini-cli (Gemini CLI), from --as\nwaits for feedback up to 540 s in MCP calls\n" {
		t.Errorf("whoami --as gemini-cli: %q", out)
	}

	var owner whoamiAnswer
	if err := json.Unmarshal([]byte(e.ok("whoami", "--json")), &owner); err != nil {
		t.Fatal(err)
	}
	if owner.Agent != "" || owner.Name != "the owner" || owner.Source != "" || owner.MaxWaitS != 0 || !slices.Equal(owner.Markers, agents.MarkerEnv()) {
		t.Errorf("whoami --json as the owner: %+v", owner)
	}

	// a name no agent can have is refused, as every command refuses it
	if got := e.with("SPIFFA_AGENT=Bot").fails("whoami"); !strings.HasPrefix(got, `spiffa: agent "Bot": `) {
		t.Errorf("whoami with SPIFFA_AGENT=Bot: %q", got)
	}
	if got := e.fails("whoami", "x"); got != "spiffa: usage: spiffa whoami [--as NAME] [--json]\n" {
		t.Errorf("whoami x: %q", got)
	}
}

// whoami, like version, needs no settings: it reads only the environment.
func TestWhoamiNeedsNoSettings(t *testing.T) {
	vars := []string{"SPIFFA_PORT=abc"}
	for _, name := range append(agents.MarkerEnv(), agents.PathEnv()...) {
		if name != "SPIFFA_PORT" {
			vars = append(vars, name+"=")
		}
	}
	if out, errOut, code := runHere(t, vars, "whoami"); code != 0 || out != ownerLine || errOut != "" {
		t.Errorf("whoami with a bad SPIFFA_PORT: exit %d %q %q", code, out, errOut)
	}
	if out, errOut, code := runHere(t, append(vars, "KILO=1"), "whoami"); code != 0 || out != "kilocode (Kilo Code), from KILO\nwaits for feedback up to 55 s in MCP calls\n" || errOut != "" {
		t.Errorf("whoami in Kilo Code with a bad SPIFFA_PORT: exit %d %q %q", code, out, errOut)
	}
}

// The owner's commands that act at once are owner-only: pair, remote with a
// mode, token list and revoke, purge, rename, archive, gc and assets init without
// --dry-run, profile record, assets adopt and install with --remote; the
// ones that only look, ask or answer are not.
func TestOwnerOnly(t *testing.T) {
	for args, want := range map[string]bool{
		"pair":                                  true,
		"purge x 1":                             true,
		"gc --dry-run":                          false,
		"gc":                                    true,
		"token --headers-json --agent a":        false,
		"token list":                            true,
		"token revoke 1":                        true,
		"rename a b":                            true,
		"archive a":                             true,
		"assets init . --dry-run":               false,
		"assets init .":                         true,
		"assets adopt":                          true,
		"assets pending":                        false,
		"profile build p":                       false,
		"profile record p --dir . --entry a.js": true,
		"profile list":                          false,
		"publish hero --file model=a.glb":       false,
		"request purge x 1":                     false,
		"inbox --hook":                          false,
		"whoami":                                false,
		"connect cursor --print":                false,
		"install":                               false,
		"install --remote off":                  true,
		"remote":                                false,
		"remote quick-tunnel":                   true,
	} {
		words := strings.Fields(args)
		o, err := parse(words[1:])
		if err != nil {
			t.Fatalf("%s: %v", args, err)
		}
		if got := ownerOnly(words[0], o); got != want {
			t.Errorf("ownerOnly(%s) = %v, want %v", args, got, want)
		}
	}
}

// In the owner's terminal the owner's commands run without --owner.
func TestOwnerGateWithATerminal(t *testing.T) {
	o, _ := parse([]string{"x", "1"})
	c := &command{opts: o, terminal: true}
	if err := c.ownerGate("purge"); err != nil {
		t.Errorf("purge in a terminal: %v", err)
	}
}

// The gate's order: --owner where an agent runs is refused, whatever the
// command and the terminal; an agent then gets each command's own rule; the
// owner's command needs a terminal or --owner.
func TestOwnerGateOrder(t *testing.T) {
	codex := agents.Identity{Agent: "codex", Source: "CODEX_THREAD_ID"}
	for _, row := range []struct {
		name     string
		args     []string
		identity agents.Identity
		terminal bool
		want     string // "" for nil
	}{
		{"purge", []string{"x", "1"}, agents.Identity{}, false, "purge is the owner's, and spiffa runs without a terminal here"},
		{"purge", []string{"x", "1", "--owner"}, agents.Identity{}, false, ""},
		{"publish", []string{"x"}, agents.Identity{}, false, ""},
		{"token", []string{"list"}, agents.Identity{}, false, "token list is the owner's, and"},
		{"assets", []string{"adopt"}, agents.Identity{}, false, "assets adopt is the owner's, and"},
		{"profile", []string{"record", "p"}, agents.Identity{}, false, "profile record is the owner's, and"},
		{"purge", []string{"x", "1"}, codex, false, ""},
		{"purge", []string{"x", "1", "--owner"}, codex, true, "--owner: spiffa runs as codex here (from CODEX_THREAD_ID); the owner's commands run in the owner's own terminal"},
		{"publish", []string{"x", "--owner"}, codex, false, "--owner: spiffa runs as codex here"},
	} {
		o, err := parse(row.args)
		if err != nil {
			t.Fatal(err)
		}
		c := &command{opts: o, identity: row.identity, agent: row.identity.Agent, terminal: row.terminal}
		err = c.ownerGate(row.name)
		switch {
		case row.want == "" && err != nil:
			t.Errorf("%s %v as %q (terminal %v): %v, want none", row.name, row.args, row.identity.Agent, row.terminal, err)
		case row.want != "" && (err == nil || !strings.HasPrefix(err.Error(), row.want)):
			t.Errorf("%s %v as %q (terminal %v): %v, want %q", row.name, row.args, row.identity.Agent, row.terminal, err, row.want)
		}
		if row.identity.Agent != "" && slices.Contains(row.args, "--owner") && !errors.Is(err, errOwnerWithAgent) {
			t.Errorf("%s %v as %s: %v is not errOwnerWithAgent", row.name, row.args, row.identity.Agent, err)
		}
	}
}

// Only a terminal on stdin counts: /dev/null is a character device, and a
// pipe or a reader is no terminal either.
func TestOwnerGateDevNullIsNoTerminal(t *testing.T) {
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	for name, stdin := range map[string]io.Reader{"/dev/null": null, "a pipe": r, "a reader": strings.NewReader("x"), "none": nil} {
		if isTerminal(stdin) {
			t.Errorf("%s is taken for a terminal", name)
		}
	}
}

// Without a terminal (the tests' stdin is a pipe) and with no agent named,
// the owner's commands need --owner; --owner where an agent runs is refused.
func TestOwnerOnlyCommandsNeedATerminalOrOwner(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	want := "spiffa: purge is the owner's, and spiffa runs without a terminal here: an agent names itself with --as NAME or SPIFFA_AGENT (spiffa whoami); the owner's own script adds --owner\n"
	if got := e.fails("purge", "a", "1"); got != want {
		t.Errorf("purge without a terminal: %q, want %q", got, want)
	}
	if got := e.fails("token", "list"); !strings.HasPrefix(got, "spiffa: token list is the owner's, and spiffa runs without a terminal here") {
		t.Errorf("token list without a terminal: %q", got)
	}
	e.ok("gc", "--dry-run")
	if got := e.with("CLAUDECODE=1").fails("gc", "--owner"); !strings.HasPrefix(got, "spiffa: --owner: spiffa runs as claude-code here (from CLAUDECODE)") {
		t.Errorf("gc --owner in Claude Code: %q", got)
	}
	e.ok("token", "list", "--owner")

	for _, row := range []struct {
		env       *env
		args      []string
		ownerOnly bool
	}{
		{e, []string{"whoami", "--json"}, false},
		{e, []string{"whoami", "--json", "--owner"}, true},
		{e.with("SPIFFA_AGENT=bot-1"), []string{"whoami", "--json", "--owner"}, false},
	} {
		var got whoamiAnswer
		if err := json.Unmarshal([]byte(row.env.ok(row.args...)), &got); err != nil {
			t.Fatal(err)
		}
		if got.Terminal || got.OwnerOnly != row.ownerOnly {
			t.Errorf("%s with %v: terminal %v, ownerOnly %v, want false, %v", strings.Join(row.args, " "), row.env.vars, got.Terminal, got.OwnerOnly, row.ownerOnly)
		}
	}
}
