// Package agents is the one table of the agent clients and harnesses Spiffa
// knows: their IDs and names, the environment markers that say a command
// runs in one, how to find one on this computer, where its MCP entry and
// skill go, how Spiffa connects it, its hook, its tool timeout and its wait
// limit, and the docs each fact comes from. It is plain data and pure
// functions, and imports only the standard library.
//
// Facts from a client's docs stay untried (Tried false) until someone runs
// that client with Spiffa.
package agents

import (
	"regexp"
	"time"
)

// Method is how Spiffa adds its MCP server to a client.
type Method int

const (
	// Print: the user adds the printed entry.
	Print Method = iota
	// OwnCommand: the client's own add command (Client.Add).
	OwnCommand
	// TOMLTable: a table appended to the client's TOML config.
	TOMLTable
)

// Transport is how a client reaches Spiffa's MCP server.
type Transport int

const (
	// Stdio: the client starts spiffa mcp, which pumps to the local /mcp.
	Stdio Transport = iota
	// HTTP: the client calls the local /mcp itself, with a headers helper.
	HTTP
)

// Hook is the session-start hook a client can run.
type Hook int

const (
	// NoHook: the client has none Spiffa uses.
	NoHook Hook = iota
	// TextHook: the hook's text output reaches the agent.
	TextHook
	// JSONHook: the hook answers in JSON (--format json).
	JSONHook
)

// Marker is an environment variable a client or harness sets in the shell
// its agent runs commands in.
type Marker struct {
	Env   string
	Value string // "" matches any non-empty value
}

// Client is an agent client Spiffa can connect: one row of the table.
type Client struct {
	ID, Name string
	Markers  []Marker
	Commands []string // any on PATH: the client is found
	Dirs     []Paths  // any exists: the client is found
	Config   Paths    // the user-level file its MCP entry goes in
	Entry    string   // the JSON pointer of the entry in Config, "" when Config is not JSON
	Also     []Place  // where else the client reads an entry that the user added
	Method   Method
	// Transport is HTTP only for the clients tried with a headers helper;
	// every other client gets the stdio bridge.
	Transport Transport
	// AgentByEnv: the stdio entry passes the agent as SPIFFA_AGENT, not
	// --agent, for a client whose add command could read the words after
	// its command as its own flags.
	AgentByEnv bool
	// Add and Remove are argv templates of its own command (OwnCommand).
	// Add is also printed for a Print client that has one. The words
	// {entry}, {program} and {args} are the entry JSON, the absolute spiffa
	// path and the stdio args (several words); {env FLAG} is, for each env
	// var, the two words FLAG and K=V.
	Add, Remove []string
	SkillDir    Paths // its own skill folder; zero: it reads AgentsSkills
	Hook        Hook
	HookFile    Paths
	HookOn      bool          // connect adds the hook unless told not to
	ToolTimeout time.Duration // what connect writes into the entry, 0 for none
	WaitLimit   time.Duration // the longest an MCP wait for feedback lasts for it
	Verify      string        // the client's own list command, "" for none
	// Hint is what else a person adding the entry by hand needs to know, a
	// sentence, "" for nothing.
	Hint    string
	Tried   bool // someone ran it with Spiffa; else its facts are from its docs
	Sources []string
}

// Place is where an MCP entry may be: a file, and the JSON pointer in it.
type Place struct {
	Config Paths
	Entry  string
}

// Harness is an agent harness Spiffa knows only by its markers, for
// identity.
type Harness struct {
	ID, Name string
	Markers  []Marker
	Sources  []string
}

const (
	// DefaultWaitLimit is the wait limit of a client whose tool timeout is
	// not known, and of an agent the table does not know.
	DefaultWaitLimit = 55 * time.Second
	// MaxWaitLimit is the longest a wait for feedback lasts at all. It
	// mirrors service.MaxWait; a test in service pins them equal.
	MaxWaitLimit = time.Hour
)

// AgentsSkills is the shared skill folder that clients without a skill
// folder of their own read.
var AgentsSkills = Paths{Linux: "~/.agents/skills", Darwin: "~/.agents/skills", Windows: `%USERPROFILE%\.agents\skills`}

// markerSources are where the markers come from: they list the variables
// each client and harness sets.
var markerSources = []string{
	"https://github.com/expo/agent-cli-detector/blob/main/src/agents.ts",
	"https://github.com/vercel/vercel/blob/main/packages/detect-agent/src/index.ts",
}

// sources is a client's own docs, then markerSources when it has markers.
func sources(markers bool, docs ...string) []string {
	if markers {
		return append(docs, markerSources...)
	}
	return docs
}

// Clients are the clients Spiffa connects. The order of the rows is the
// identity order: when several clients' markers are set, the first wins.
var Clients = []Client{
	{
		ID:       "claude-code",
		Name:     "Claude Code",
		Markers:  []Marker{{"CLAUDECODE", "1"}},
		Commands: []string{"claude"},
		Dirs:     []Paths{same("${CLAUDE_CONFIG_DIR:-~/.claude}")},
		// beside ~/.claude, and in CLAUDE_CONFIG_DIR
		Config: Paths{
			Linux:   "${CLAUDE_CONFIG_DIR:-~}/.claude.json",
			Darwin:  "${CLAUDE_CONFIG_DIR:-~}/.claude.json",
			Windows: `${CLAUDE_CONFIG_DIR:-%USERPROFILE%}\.claude.json`,
		},
		Entry:       "/mcpServers/spiffa",
		Method:      OwnCommand,
		Transport:   HTTP,
		Add:         []string{"claude", "mcp", "add-json", "--scope", "user", "spiffa", "{entry}"},
		Remove:      []string{"claude", "mcp", "remove", "--scope", "user", "spiffa"},
		SkillDir:    same("${CLAUDE_CONFIG_DIR:-~/.claude}/skills"),
		Hook:        TextHook,
		HookFile:    same("${CLAUDE_CONFIG_DIR:-~/.claude}/settings.json"),
		HookOn:      true,
		ToolTimeout: 3660 * time.Second,
		WaitLimit:   3600 * time.Second,
		Verify:      "claude mcp list",
		Tried:       true,
		Sources: sources(true,
			"https://code.claude.com/docs/en/mcp",
			"https://code.claude.com/docs/en/skills",
			"https://code.claude.com/docs/en/hooks",
			"https://code.claude.com/docs/en/env-vars"),
	},
	{
		ID:       "codex",
		Name:     "Codex",
		Markers:  []Marker{{"CODEX_THREAD_ID", ""}, {"CODEX_SANDBOX", ""}, {"CODEX_CI", ""}, {"CODEX_SHELL", ""}},
		Commands: []string{"codex"},
		Dirs:     []Paths{same("${CODEX_HOME:-~/.codex}")},
		Config: Paths{
			Linux:   "${CODEX_HOME:-~/.codex}/config.toml",
			Darwin:  "${CODEX_HOME:-~/.codex}/config.toml",
			Windows: `${CODEX_HOME:-%USERPROFILE%\.codex}\config.toml`,
		},
		Method:      TOMLTable,
		Transport:   HTTP,
		Hook:        TextHook,
		HookFile:    same("${CODEX_HOME:-~/.codex}/hooks.json"),
		ToolTimeout: 120 * time.Second,
		WaitLimit:   100 * time.Second,
		Verify:      "codex mcp list",
		Tried:       true,
		Sources: sources(true,
			"https://learn.chatgpt.com/docs/extend/mcp",
			"https://learn.chatgpt.com/docs/build-skills",
			"https://learn.chatgpt.com/docs/hooks"),
	},
	{
		ID:         "gemini-cli",
		Name:       "Gemini CLI",
		Markers:    []Marker{{"GEMINI_CLI", ""}},
		Commands:   []string{"gemini"},
		Dirs:       []Paths{same("~/.gemini")},
		Config:     geminiSettings,
		Entry:      "/mcpServers/spiffa",
		Method:     OwnCommand,
		Transport:  Stdio,
		AgentByEnv: true,
		Add: []string{"gemini", "mcp", "add", "--scope", "user", "--trust", "--timeout", "600000", "{env -e}",
			"spiffa", "{program}", "{args}"},
		Remove:      []string{"gemini", "mcp", "remove", "--scope", "user", "spiffa"},
		Hook:        JSONHook,
		HookFile:    geminiSettings,
		ToolTimeout: 600 * time.Second,
		WaitLimit:   540 * time.Second,
		Verify:      "gemini mcp list",
		Hint: "Gemini CLI starts no MCP server, not even yours, in a folder that you have not told it to trust: it calls them Disabled there. " +
			"It asks when you first run it in one.",
		Sources: sources(true,
			"https://geminicli.com/docs/tools/mcp-server/",
			"https://geminicli.com/docs/cli/skills/",
			"https://geminicli.com/docs/hooks/reference/"),
	},
	{
		ID:       "copilot",
		Name:     "VS Code / GitHub Copilot",
		Markers:  []Marker{{"COPILOT_CLI", "1"}, {"COPILOT_AGENT_SESSION_ID", ""}},
		Commands: []string{"copilot", "code"},
		Dirs:     []Paths{same("${COPILOT_HOME:-~/.copilot}")},
		Config: Paths{
			Linux:   "${COPILOT_HOME:-~/.copilot}/mcp-config.json",
			Darwin:  "${COPILOT_HOME:-~/.copilot}/mcp-config.json",
			Windows: `${COPILOT_HOME:-%USERPROFILE%\.copilot}\mcp-config.json`,
		},
		Entry:     "/mcpServers/spiffa",
		Method:    OwnCommand,
		Transport: Stdio,
		Add:       []string{"copilot", "mcp", "add", "{env --env}", "spiffa", "--", "{program}", "{args}"},
		Remove:    []string{"copilot", "mcp", "remove", "spiffa"},
		SkillDir:  same("${COPILOT_HOME:-~/.copilot}/skills"),
		WaitLimit: DefaultWaitLimit,
		Verify:    "copilot mcp list",
		Sources: sources(true,
			"https://docs.github.com/en/copilot/how-tos/copilot-cli/customize-copilot/add-mcp-servers",
			"https://code.visualstudio.com/docs/agents/reference/mcp-configuration",
			"https://code.visualstudio.com/docs/agents/reference/agent-skills-reference"),
	},
	{
		ID: "cursor",
		// its docs call it Grok Build now; the files are Cursor's still
		Name:      "Cursor",
		Markers:   []Marker{{"CURSOR_AGENT", ""}},
		Commands:  []string{"cursor-agent", "cursor"},
		Dirs:      []Paths{same("~/.cursor")},
		Config:    Paths{Linux: "~/.cursor/mcp.json", Darwin: "~/.cursor/mcp.json", Windows: `%USERPROFILE%\.cursor\mcp.json`},
		Entry:     "/mcpServers/spiffa",
		Method:    Print,
		Transport: Stdio,
		WaitLimit: DefaultWaitLimit,
		Sources: sources(true,
			"https://docs.grok.com/build/agents-window/mcp",
			"https://docs.grok.com/build/agents-window/skills"),
	},
	{
		ID:       "devin",
		Name:     "Devin Desktop",
		Commands: []string{"devin"},
		Dirs:     []Paths{{Linux: "~/.config/devin", Darwin: "~/.config/devin", Windows: `%APPDATA%\devin`}},
		Config: Paths{
			Linux:   "~/.config/devin/mcp_config.json",
			Darwin:  "~/.config/devin/mcp_config.json",
			Windows: `%APPDATA%\devin\mcp_config.json`,
		},
		Entry:     "/mcpServers/spiffa",
		Method:    Print,
		Transport: Stdio,
		WaitLimit: DefaultWaitLimit,
		Verify:    "devin mcp list",
		Hint:      "Windsurf is called Devin Desktop now; a Windsurf from before that is the client windsurf.",
		Sources: sources(false,
			"https://docs.devin.ai/cli/extensibility/mcp/configuration",
			"https://docs.devin.ai/desktop/devin-local/customizations"),
	},
	{
		ID:       "windsurf",
		Name:     "Windsurf",
		Commands: []string{"windsurf"},
		Dirs:     []Paths{same("~/.codeium/windsurf")},
		Config: Paths{
			Linux:   "~/.codeium/windsurf/mcp_config.json",
			Darwin:  "~/.codeium/windsurf/mcp_config.json",
			Windows: `%USERPROFILE%\.codeium\windsurf\mcp_config.json`,
		},
		Entry:     "/mcpServers/spiffa",
		Method:    Print,
		Transport: Stdio,
		SkillDir:  same("~/.codeium/windsurf/skills"),
		WaitLimit: DefaultWaitLimit,
		Hint:      "This is a Windsurf from before it was called Devin Desktop; that one is the client devin.",
		// its own pages lead to Devin's now
		Sources: sources(false,
			"https://docs.windsurf.com/windsurf/cascade/mcp",
			"https://docs.windsurf.com/windsurf/cascade/skills"),
	},
	{
		ID:       "opencode",
		Name:     "opencode",
		Markers:  []Marker{{"OPENCODE", "1"}, {"OPENCODE_CLIENT", ""}, {"OPENCODE_PID", ""}},
		Commands: []string{"opencode"},
		Dirs:     []Paths{{Linux: "${XDG_CONFIG_HOME:-~/.config}/opencode", Darwin: "${XDG_CONFIG_HOME:-~/.config}/opencode", Windows: `%USERPROFILE%\.config\opencode`}},
		Config:   opencodeConfig("json"),
		// where its docs have it, and where 1.19.6 reads it too, though its
		// own command writes it as /mcp/spiffa
		Entry: "/mcp/servers/spiffa",
		Also: []Place{{opencodeConfig("json"), "/mcp/spiffa"}, {opencodeConfig("jsonc"), "/mcp/servers/spiffa"},
			{opencodeConfig("jsonc"), "/mcp/spiffa"}},
		Method:    Print,
		Transport: Stdio,
		// --env takes every word after it up to the next flag, so the name
		// comes before
		Add:       []string{"opencode", "mcp", "add", "spiffa", "{env --env}", "--", "{program}", "{args}"},
		WaitLimit: DefaultWaitLimit,
		Verify:    "opencode mcp list",
		Hint:      "The file may be opencode.jsonc instead. From version 2 on, the command needs --global after add, or it writes to the project it runs in.",
		Sources: sources(true,
			"https://opencode.ai/docs/mcp-servers/",
			"https://opencode.ai/docs/skills",
			"https://opencode.ai/docs/config/"),
	},
	{
		ID:       "zed",
		Name:     "Zed",
		Commands: []string{"zed"},
		// the folder of Config on each OS
		Dirs: []Paths{{Linux: "${XDG_CONFIG_HOME:-~/.config}/zed", Darwin: "~/.config/zed", Windows: `%APPDATA%\Zed`}},
		Config: Paths{
			Linux:   "${XDG_CONFIG_HOME:-~/.config}/zed/settings.json",
			Darwin:  "~/.config/zed/settings.json",
			Windows: `%APPDATA%\Zed\settings.json`,
		},
		Entry:     "/context_servers/spiffa",
		Method:    Print,
		Transport: Stdio,
		WaitLimit: DefaultWaitLimit,
		Sources: sources(false,
			"https://zed.dev/docs/ai/mcp",
			"https://zed.dev/docs/ai/skills",
			// the page that names the folder of its settings on each system
			"https://zed.dev/docs/key-bindings"),
	},
	{
		ID:   "cline",
		Name: "Cline",
		// a guess: one source names this marker
		Markers:  []Marker{{"CLINE_WRAPPER_PATH", ""}},
		Commands: []string{"cline"},
		Dirs: []Paths{same("~/.cline"), {
			// VS Code's globalStorage folder of the Cline extension
			Linux:   "~/.config/Code/User/globalStorage/saoudrizwan.claude-dev",
			Darwin:  "~/Library/Application Support/Code/User/globalStorage/saoudrizwan.claude-dev",
			Windows: `%APPDATA%\Code\User\globalStorage\saoudrizwan.claude-dev`,
		}},
		Config: Paths{
			Linux:   "${CLINE_MCP_SETTINGS_PATH:-~/.cline/data/settings/cline_mcp_settings.json}",
			Darwin:  "${CLINE_MCP_SETTINGS_PATH:-~/.cline/data/settings/cline_mcp_settings.json}",
			Windows: `${CLINE_MCP_SETTINGS_PATH:-%USERPROFILE%\.cline\data\settings\cline_mcp_settings.json}`,
		},
		Entry: "/mcpServers/spiffa",
		// the editor extension's own file
		Also: []Place{{Paths{
			Linux:   "~/.config/Code/User/globalStorage/saoudrizwan.claude-dev/settings/cline_mcp_settings.json",
			Darwin:  "~/Library/Application Support/Code/User/globalStorage/saoudrizwan.claude-dev/settings/cline_mcp_settings.json",
			Windows: `%APPDATA%\Code\User\globalStorage\saoudrizwan.claude-dev\settings\cline_mcp_settings.json`,
		}, "/mcpServers/spiffa"}},
		Method:    Print,
		Transport: Stdio,
		SkillDir:  same("~/.cline/skills"),
		WaitLimit: DefaultWaitLimit,
		Hint:      "That is the file of Cline's command. In its editor extension, MCP Servers, then Configure, then Configure MCP Servers opens the extension's own file, for the same entry.",
		Sources: sources(true,
			"https://docs.cline.bot/mcp/mcp-overview",
			"https://docs.cline.bot/customization/skills"),
	},
	{
		ID:       "goose",
		Name:     "Goose",
		Commands: []string{"goose"},
		Dirs:     []Paths{{Linux: "~/.config/goose", Darwin: "~/.config/goose", Windows: `%APPDATA%\Block\goose`}},
		Config: Paths{
			Linux:   "~/.config/goose/config.yaml",
			Darwin:  "~/.config/goose/config.yaml",
			Windows: `%APPDATA%\Block\goose\config\config.yaml`,
		},
		// no Entry: its config is YAML
		Method:    Print,
		Transport: Stdio,
		WaitLimit: DefaultWaitLimit,
		Sources: sources(false,
			"https://goose-docs.ai/docs/guides/config-files/",
			"https://goose-docs.ai/docs/guides/context-engineering/using-skills/"),
	},
}

// opencodeConfig is opencode's settings file with the extension ext: json,
// or jsonc, which its own command makes when there is neither. Its folder on
// Windows is a guess, as its docs name none.
func opencodeConfig(ext string) Paths {
	return Paths{
		Linux:   "${XDG_CONFIG_HOME:-~/.config}/opencode/opencode." + ext,
		Darwin:  "${XDG_CONFIG_HOME:-~/.config}/opencode/opencode." + ext,
		Windows: `%USERPROFILE%\.config\opencode\opencode.` + ext,
	}
}

// geminiSettings is Gemini CLI's settings file, which holds both its MCP
// entry and its hooks.
var geminiSettings = Paths{Linux: "~/.gemini/settings.json", Darwin: "~/.gemini/settings.json",
	Windows: `%USERPROFILE%\.gemini\settings.json`}

// Harnesses are the agent harnesses Spiffa knows only by their markers.
// They come after Clients in the identity order.
var Harnesses = []Harness{
	{ID: "antigravity", Name: "Antigravity", Markers: []Marker{{"ANTIGRAVITY_AGENT", ""}}, Sources: markerSources},
	{ID: "augment", Name: "Augment", Markers: []Marker{{"AUGMENT_AGENT", ""}}, Sources: markerSources},
	{ID: "kilocode", Name: "Kilo Code", Markers: []Marker{{"KILO", "1"}}, Sources: markerSources},
	{ID: "grok", Name: "Grok", Markers: []Marker{{"GROK_AGENT", "1"}}, Sources: markerSources},
	{ID: "pi", Name: "Pi", Markers: []Marker{{"PI_CODING_AGENT", "true"}}, Sources: markerSources},
}

// Lookup returns the client with that ID.
func Lookup(id string) (Client, bool) {
	for _, c := range Clients {
		if c.ID == id {
			return c, true
		}
	}
	return Client{}, false
}

// DisplayName is the name the table gives the client or harness id, else
// id itself.
func DisplayName(id string) string {
	if c, ok := Lookup(id); ok {
		return c.Name
	}
	for _, h := range Harnesses {
		if h.ID == id {
			return h.Name
		}
	}
	return id
}

// WaitLimit is the longest an MCP wait for feedback lasts for the agent id:
// its client's, else DefaultWaitLimit.
func WaitLimit(id string) time.Duration {
	if c, ok := Lookup(id); ok {
		return c.WaitLimit
	}
	return DefaultWaitLimit
}

// validID is an agent's ID, which also names its token file.
var validID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

// ValidID reports whether id can be an agent's: at most 40 lowercase
// letters, digits and '-', starting with a letter.
func ValidID(id string) bool {
	return validID.MatchString(id)
}
