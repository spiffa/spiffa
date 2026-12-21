package install

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/spiffa/spiffa/internal/agents"
)

// Target is where a client runs and the Spiffa it reaches: what an MCP
// entry depends on besides the client.
type Target struct {
	// GOOS is the client's: linux, darwin or windows.
	GOOS string
	// Spiffa is the program the client starts, by its absolute path, as an
	// app with a window often has no ~/.local/bin on its PATH.
	Spiffa string
	// Distro is set for a client on the Windows side of a Spiffa in this WSL
	// distribution, which starts Spiffa through wsl.exe.
	Distro string
	// Home is the home of the client's user; "" leaves ~ in the paths.
	Home string
	// Getenv reads the client's environment, for the paths; nil for none.
	Getenv func(string) string
	// Vars are SPIFFA_HOME=… and SPIFFA_PORT=…, when not the defaults.
	Vars []string
	// MCPURL is the server's local /mcp, for a client that calls it itself.
	MCPURL string
}

// WindowsSide is the target of a client on the Windows side of t, a Spiffa
// in the WSL distribution distro. The Windows user's folders are not known
// here, so paths keep their variables.
func (t Target) WindowsSide(distro string) Target {
	t.GOOS, t.Distro, t.Home, t.Getenv = "windows", distro, "", nil
	return t
}

// expand fills in a path template for the client.
func (t Target) expand(p agents.Paths) string {
	return agents.Expand(p.For(t.GOOS), t.Home, t.getenv)
}

// getenv is Getenv, where there is one.
func (t Target) getenv(name string) string {
	if t.Getenv == nil {
		return ""
	}
	return t.Getenv(name)
}

// shown is a path template as the user writes it, with ~ for the home.
func (t Target) shown(p agents.Paths) string {
	t.Home = ""
	return t.expand(p)
}

// runsSpiffa tells whether a command line the client runs, such as a
// headers helper or a hook, reaches spiffa (Target.command): there is no
// spiffa on the Windows side of WSL, nor an env on Windows to give it Vars.
func (t Target) runsSpiffa() bool {
	return t.Distro == "" && (t.GOOS != "windows" || len(t.Vars) == 0)
}

// command is the command line that runs spiffa with args for the client,
// with Vars. It finds spiffa on the PATH.
func (t Target) command(args string) string {
	if len(t.Vars) == 0 {
		return "spiffa " + args
	}
	words := []string{"env"}
	for _, v := range t.Vars {
		name, value, _ := strings.Cut(v, "=")
		words = append(words, name+"="+shellQuote(value))
	}
	return strings.Join(append(words, "spiffa", args), " ")
}

// StdioCommand is the command that serves Spiffa's MCP tools over stdio to
// agent, with the environment it needs. byEnv gives it the agent as
// SPIFFA_AGENT rather than --agent (agents.Client.AgentByEnv). Through
// wsl.exe, which passes on no variable unless WSLENV lists it, everything is
// in the arguments.
func StdioCommand(t Target, agent string, byEnv bool) (command string, args []string, env [][2]string) {
	if t.Distro != "" {
		args = []string{"-d", t.Distro, "-e"}
		if len(t.Vars) > 0 {
			args = append(append(args, "env"), t.Vars...)
		}
		return "wsl.exe", append(args, t.Spiffa, "mcp", "--agent", agent), nil
	}
	args = []string{"mcp"}
	if byEnv {
		env = append(env, [2]string{"SPIFFA_AGENT", agent})
	} else {
		args = append(args, "--agent", agent)
	}
	for _, v := range t.Vars {
		name, value, _ := strings.Cut(v, "=")
		env = append(env, [2]string{name, value})
	}
	return t.Spiffa, args, env
}

// addArgv fills in tmpl, the argv template of a client's own add command
// (agents.Client.Add).
func addArgv(tmpl []string, entry, program string, args []string, env [][2]string) []string {
	var argv []string
	for _, word := range tmpl {
		flag, isEnv := strings.CutPrefix(word, "{env ")
		switch {
		case isEnv:
			for _, e := range env {
				argv = append(argv, strings.TrimSuffix(flag, "}"), e[0]+"="+e[1])
			}
		case word == "{entry}":
			argv = append(argv, entry)
		case word == "{program}":
			argv = append(argv, program)
		case word == "{args}":
			argv = append(argv, args...)
		default:
			argv = append(argv, word)
		}
	}
	return argv
}

// Snippet is how to add Spiffa's MCP server to a client by hand.
type Snippet struct {
	Client agents.Client
	// File is the client's config file, "" for a client not in the table.
	File string
	// Command is the client's own add command, when it has one. It is none
	// for a client on Windows, whose shells each quote in their own way, and
	// PowerShell drops a --: the entry says the same.
	Command []string
	// Text is the entry as the file holds it: JSON, TOML or YAML.
	Text string
	// Notes are what else there is to know, a line each.
	Notes []string
	// untried: nobody ran the client with Spiffa through this entry.
	untried bool
}

// callsServer tells whether a client calls the server itself, with a headers
// helper. Where the helper would not reach spiffa (runsSpiffa), it starts
// the stdio server instead.
func (t Target) callsServer(c agents.Client) bool {
	return c.Transport == agents.HTTP && t.runsSpiffa()
}

// entry is the client's MCP entry named spiffa, in JSON, "" for one whose
// config is not JSON; and the stdio command, as its add command takes it.
func (t Target) entry(c agents.Client) (entry, program string, args []string, env [][2]string) {
	program, args, env = StdioCommand(t, c.ID, c.AgentByEnv)
	if c.Entry == "" {
		return "", program, args, env
	}
	server := stdioServer{Command: program, Args: args, Env: envObject(env), Timeout: c.ToolTimeout.Milliseconds()}
	switch c.ID {
	case "claude-code":
		if t.callsServer(c) {
			return t.claudeServer(), program, args, env
		}
		server.Type = "stdio"
	case "copilot":
		server.Type, server.Tools = "stdio", []string{"*"}
	case "cursor":
		server.Type = "stdio"
	case "gemini-cli":
		// its calls run without asking, as Codex's do (codexTable)
		server.Trust = true
	case "opencode":
		return compactJSON(opencodeServer{Type: "local", Command: append([]string{program}, args...), Environment: envObject(env)}), program, args, env
	}
	return compactJSON(server), program, args, env
}

// hookCommand is the command line of the client's session-start hook.
func (t Target) hookCommand(c agents.Client) string {
	args := "inbox --brief --hook --as " + c.ID
	if c.Hook == agents.JSONHook {
		args += " --format json"
	}
	return t.command(args)
}

// SnippetFor is the snippet of a client in the table, for t.
func SnippetFor(c agents.Client, t Target) Snippet {
	entry, program, args, env := t.entry(c)
	s := Snippet{Client: c, File: t.expand(c.Config), untried: !c.Tried || c.Transport == agents.HTTP && !t.callsServer(c)}
	switch {
	case entry != "":
		s.Text = compactJSON(nest(c.Entry, json.RawMessage(entry)))
	case c.Method == agents.TOMLTable:
		s.Text = t.codexTable(t.callsServer(c))
	default:
		s.Text = gooseYAML(program, args, env)
	}
	if len(c.Add) > 0 && t.GOOS != "windows" {
		s.Command = addArgv(c.Add, entry, program, args, env)
	}

	if s.untried {
		s.Notes = append(s.Notes, "untried: from its docs, "+c.Sources[0])
	}
	skills := c.SkillDir
	if skills == (agents.Paths{}) {
		skills = agents.AgentsSkills
	}
	s.Notes = append(s.Notes, "skill folder: "+t.expand(skills))
	if c.Hook != agents.NoHook && t.runsSpiffa() {
		s.Notes = append(s.Notes, "session-start hook: "+t.hookCommand(c)+", in "+t.expand(c.HookFile))
	}
	s.Notes = append(s.Notes, fmt.Sprintf("waits for feedback up to %.0f s in MCP calls", c.WaitLimit.Seconds()))
	if c.Verify != "" {
		s.Notes = append(s.Notes, "check it: "+c.Verify)
	}
	if c.Hint != "" {
		s.Notes = append(s.Notes, c.Hint)
	}
	return s
}

// GenericSnippet is the snippet of a client the table does not know, as the
// agent agent: the stdio command, the entry in the shape most clients read,
// and the HTTP server for one that runs a headers helper.
func GenericSnippet(agent string, t Target) Snippet {
	program, args, env := StdioCommand(t, agent, false)
	server := stdioServer{Command: program, Args: args, Env: envObject(env)}
	lines := []string{"command: " + program, "args: " + compactJSON(args)}
	if len(env) > 0 {
		lines = append(lines, "env: "+compactJSON(server.Env))
	}
	s := Snippet{Client: agents.Client{ID: agent, Name: agent}, untried: true,
		Text: strings.Join(append(lines, compactJSON(nest("/mcpServers/spiffa", server))), "\n")}
	if t.runsSpiffa() {
		s.Notes = []string{"Streamable HTTP instead, for a client that runs a header helper: " + t.MCPURL +
			", its header from: " + t.command("token --headers-json --agent "+agent)}
	}
	return s
}

// String is the snippet as spiffa connect --print prints it.
func (s Snippet) String() string {
	tried := "tried"
	if s.untried {
		tried = "untried"
	}
	lines := []string{"# " + s.Client.Name + " (" + tried + ")"}
	if s.File != "" {
		lines = append(lines, s.File+":")
	}
	lines = append(lines, strings.TrimSuffix(s.Text, "\n"))
	if line := s.commandLine(); line != "" {
		lines = append(lines, "or: "+line)
	}
	return strings.Join(append(lines, s.Notes...), "\n")
}

// commandLine is Command as a line for a shell, "" for none.
func (s Snippet) commandLine() string {
	var words []string
	for _, w := range s.Command {
		words = append(words, shellQuote(w))
	}
	return strings.Join(words, " ")
}

// claudeServer is Claude Code's user-scope MCP entry for spiffa: it asks
// spiffa for claude-code's Authorization header when it connects, and lets a
// call such as wait_for_feedback take the table's timeout.
func (t Target) claudeServer() string {
	c, _ := agents.Lookup("claude-code")
	return compactJSON(struct {
		Type          string `json:"type"`
		URL           string `json:"url"`
		HeadersHelper string `json:"headersHelper"`
		Timeout       int64  `json:"timeout"`
	}{"http", t.MCPURL, t.command("token --headers-json --agent " + c.ID), c.ToolTimeout.Milliseconds()})
}

// codexTable is Codex's MCP entry for spiffa, a table of its config.toml:
// the HTTP server with a headers helper, else the stdio server. Spiffa's
// tools are approved: they touch only Spiffa and files in the folders agents
// may publish from, and without it codex exec, whose approval policy is
// never, refuses every one of them.
func (t Target) codexTable(http bool) string {
	c, _ := agents.Lookup("codex")
	lines := []string{"[mcp_servers.spiffa]"}
	if http {
		lines = append(lines, "url = "+tomlString(t.MCPURL), "http_headers_helper = "+tomlString(t.command("token --headers-json --agent "+c.ID)))
	} else {
		program, args, env := StdioCommand(t, c.ID, c.AgentByEnv)
		lines = append(lines, "command = "+tomlString(program), "args = ["+joined(args, tomlString)+"]")
		if len(env) > 0 {
			lines = append(lines, "env = { "+joined(env, func(e [2]string) string { return e[0] + " = " + tomlString(e[1]) })+" }")
		}
	}
	return strings.Join(append(lines, fmt.Sprintf("tool_timeout_sec = %.0f", c.ToolTimeout.Seconds()),
		`default_tools_approval_mode = "approve"`), "\n") + "\n"
}

// gooseYAML is Goose's entry in its config.yaml.
func gooseYAML(program string, args []string, env [][2]string) string {
	lines := []string{"extensions:", "  spiffa:", "    name: spiffa", "    type: stdio", "    enabled: true",
		"    cmd: " + yamlWord(program), "    args: [" + joined(args, yamlWord) + "]"}
	if len(env) > 0 {
		lines = append(lines, "    envs:")
		for _, e := range env {
			lines = append(lines, "      "+e[0]+": "+yamlWord(e[1]))
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

// plainYAML is a word YAML reads as text without quotes, in a list too.
var plainYAML = regexp.MustCompile(`^-{0,2}[A-Za-z/][A-Za-z0-9/._-]*$`)

// yamlWord is s as text in YAML: as it is when that reads as text, else in
// double quotes, where YAML takes JSON's escapes.
func yamlWord(s string) string {
	notText := []string{"true", "false", "yes", "no", "on", "off", "y", "n", "null"}
	if plainYAML.MatchString(s) && !slices.Contains(notText, strings.ToLower(s)) {
		return s
	}
	return compactJSON(s)
}

// joined is each of list as word writes it, with ", " between.
func joined[T any](list []T, word func(T) string) string {
	var words []string
	for _, v := range list {
		words = append(words, word(v))
	}
	return strings.Join(words, ", ")
}

// stdioServer is a stdio MCP entry in the JSON shape most clients read, with
// the fields some of them add.
type stdioServer struct {
	Type    string            `json:"type,omitempty"`
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env,omitempty"`
	Tools   []string          `json:"tools,omitempty"`
	Timeout int64             `json:"timeout,omitempty"` // ms
	Trust   bool              `json:"trust,omitempty"`
}

// opencodeServer is opencode's MCP entry.
type opencodeServer struct {
	Type        string            `json:"type"`
	Command     []string          `json:"command"`
	Environment map[string]string `json:"environment,omitempty"`
}

// envObject is env as a JSON object, nil for none.
func envObject(env [][2]string) map[string]string {
	if len(env) == 0 {
		return nil
	}
	object := map[string]string{}
	for _, e := range env {
		object[e[0]] = e[1]
	}
	return object
}

// nest is value at a JSON pointer, in objects of their own.
func nest(pointer string, value any) any {
	keys := strings.Split(strings.TrimPrefix(pointer, "/"), "/")
	for _, key := range slices.Backward(keys) {
		value = map[string]any{key: value}
	}
	return value
}

// compactJSON is v on one line, with &, < and > as they are. What it gets,
// strings, numbers and objects of them, always encodes.
func compactJSON(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(buf.String(), "\n")
}
