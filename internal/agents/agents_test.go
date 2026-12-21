package agents_test

import (
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/agents"
)

var oses = []string{"linux", "darwin", "windows"}

// Every row of both tables is complete and agrees with itself.
func TestTableIsWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range agents.Clients {
		if !agents.ValidID(c.ID) {
			t.Errorf("client %q: not a valid agent ID", c.ID)
		}
		if seen[c.ID] {
			t.Errorf("client %q: twice", c.ID)
		}
		seen[c.ID] = true
		if c.Name == "" {
			t.Errorf("%s: no Name", c.ID)
		}
		if len(c.Sources) == 0 {
			t.Errorf("%s: no Sources", c.ID)
		}
		if len(c.Commands) == 0 && len(c.Dirs) == 0 {
			t.Errorf("%s: nothing to find it by (no Commands, no Dirs)", c.ID)
		}
		for _, goos := range oses {
			if c.Config.For(goos) == "" {
				t.Errorf("%s: no Config on %s", c.ID, goos)
			}
			for i, d := range c.Dirs {
				if d.For(goos) == "" {
					t.Errorf("%s: Dirs[%d] is empty on %s", c.ID, i, goos)
				}
			}
		}
		if c.Method == agents.OwnCommand && (len(c.Add) == 0 || len(c.Remove) == 0) {
			t.Errorf("%s: its own command, but Add %q, Remove %q", c.ID, c.Add, c.Remove)
		}
		if c.Hook != agents.NoHook && c.HookFile == (agents.Paths{}) {
			t.Errorf("%s: a hook with no HookFile", c.ID)
		}
		if c.ToolTimeout > 0 && c.WaitLimit > c.ToolTimeout-20*time.Second {
			t.Errorf("%s: WaitLimit %v leaves under 20 s of ToolTimeout %v", c.ID, c.WaitLimit, c.ToolTimeout)
		}
		if c.WaitLimit <= 0 || c.WaitLimit > agents.MaxWaitLimit {
			t.Errorf("%s: WaitLimit %v, want (0, %v]", c.ID, c.WaitLimit, agents.MaxWaitLimit)
		}
		if want := c.ID == "claude-code" || c.ID == "codex"; c.Tried != want {
			t.Errorf("%s: Tried %v, want %v", c.ID, c.Tried, want)
		}
		// a timeout in its own add command is the one ToolTimeout says
		if i := slices.Index(c.Add, "--timeout"); i >= 0 {
			if i+1 == len(c.Add) || c.Add[i+1] != strconv.FormatInt(c.ToolTimeout.Milliseconds(), 10) {
				t.Errorf("%s: Add %q gives a --timeout other than ToolTimeout %v", c.ID, c.Add, c.ToolTimeout)
			}
		}
	}
	for _, h := range agents.Harnesses {
		if !agents.ValidID(h.ID) {
			t.Errorf("harness %q: not a valid agent ID", h.ID)
		}
		if seen[h.ID] {
			t.Errorf("harness %q: twice in the tables", h.ID)
		}
		seen[h.ID] = true
		if h.Name == "" || len(h.Markers) == 0 || len(h.Sources) == 0 {
			t.Errorf("harness %s: Name %q, %d markers, %d sources", h.ID, h.Name, len(h.Markers), len(h.Sources))
		}
	}
	for _, id := range []string{"claude-code", "codex", "gemini-cli", "copilot", "cursor", "devin", "windsurf", "opencode", "zed", "cline", "goose"} {
		if _, ok := agents.Lookup(id); !ok {
			t.Errorf("Lookup(%s): not found", id)
		}
	}
	if _, ok := agents.Lookup("kilocode"); ok {
		t.Error("Lookup(kilocode) found a harness: only clients are looked up")
	}
}

// The ID rule is the one store.CheckAgent always had.
func TestValidID(t *testing.T) {
	for _, id := range []string{"a", "claude-code", "bot-1", "my-agent-2", strings.Repeat("a", 40)} {
		if !agents.ValidID(id) {
			t.Errorf("ValidID(%q) = false", id)
		}
	}
	for _, id := range []string{"", "Gemini", "-x", "1a", "a/b", "../x", ".x", "x y", "a_b", strings.Repeat("a", 41)} {
		if agents.ValidID(id) {
			t.Errorf("ValidID(%q) = true", id)
		}
	}
}

func TestWaitLimit(t *testing.T) {
	for id, want := range map[string]time.Duration{"claude-code": time.Hour, "codex": 100 * time.Second,
		"gemini-cli": 540 * time.Second, "cursor": 55 * time.Second, "codex-2": 55 * time.Second, "bot-1": 55 * time.Second,
		"kilocode": agents.DefaultWaitLimit} {
		if got := agents.WaitLimit(id); got != want {
			t.Errorf("WaitLimit(%s) = %v, want %v", id, got, want)
		}
	}
}

func TestDisplayName(t *testing.T) {
	for id, want := range map[string]string{"copilot": "VS Code / GitHub Copilot", "gemini-cli": "Gemini CLI",
		"claude-code": "Claude Code", "kilocode": "Kilo Code", "bot-1": "bot-1"} {
		if got := agents.DisplayName(id); got != want {
			t.Errorf("DisplayName(%s) = %q, want %q", id, got, want)
		}
	}
}

func TestExpand(t *testing.T) {
	env := map[string]string{"CODEX_HOME": "", "APPDATA": `C:\Users\u\AppData\Roaming`}
	getenv := func(name string) string { return env[name] }
	cases := []struct{ in, want string }{
		{"~/.cursor/mcp.json", "/h/.cursor/mcp.json"},
		{"${CODEX_HOME:-~/.codex}/config.toml", "/h/.codex/config.toml"},
		{`%APPDATA%\Zed\settings.json`, `C:\Users\u\AppData\Roaming\Zed\settings.json`},
		{`%USERPROFILE%\.cursor\mcp.json`, `%USERPROFILE%\.cursor\mcp.json`},
		{`~\.cursor\mcp.json`, `/h\.cursor\mcp.json`},
		{"/etc/x~/y", "/etc/x~/y"},
		// a default is a template of its own
		{"${CLAUDE_CONFIG_DIR:-~}/.claude.json", "/h/.claude.json"},
		{`${CODEX_HOME:-%APPDATA%\x}\config.toml`, `C:\Users\u\AppData\Roaming\x\config.toml`},
		{`${CODEX_HOME:-%USERPROFILE%\.codex}\config.toml`, `%USERPROFILE%\.codex\config.toml`},
	}
	for _, c := range cases {
		if got := agents.Expand(c.in, "/h", getenv); got != c.want {
			t.Errorf("Expand(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	env["CODEX_HOME"] = "/c"
	if got := agents.Expand("${CODEX_HOME:-~/.codex}/config.toml", "/h", getenv); got != "/c/config.toml" {
		t.Errorf("Expand with CODEX_HOME=/c = %q, want /c/config.toml", got)
	}
	// a value is used as it is, never read again for templates
	env["CODEX_HOME"] = "%APPDATA%"
	if got := agents.Expand("${CODEX_HOME:-~/.codex}/config.toml", "/h", getenv); got != "%APPDATA%/config.toml" {
		t.Errorf("Expand with CODEX_HOME=%%APPDATA%% = %q, want it as it is", got)
	}
	// with no home, ~ stays as written, like an unset %NAME%
	if got := agents.Expand("${XDG_CONFIG_HOME:-~/.config}/zed", "", getenv); got != "~/.config/zed" {
		t.Errorf("Expand with no home = %q, want ~/.config/zed", got)
	}
}

// A client's files move together: where a variable moves its folder, it moves
// the config, the skills and the hook too, on every OS.
func TestAMovedClientMovesWhole(t *testing.T) {
	for id, name := range map[string]string{"claude-code": "CLAUDE_CONFIG_DIR", "codex": "CODEX_HOME", "copilot": "COPILOT_HOME"} {
		c, _ := agents.Lookup(id)
		getenv := func(n string) string { return map[string]string{name: "/moved"}[n] }
		for _, goos := range oses {
			for _, p := range append([]agents.Paths{c.Config, c.SkillDir, c.HookFile}, c.Dirs...) {
				if got := agents.Expand(p.For(goos), "/h", getenv); got != "" && !strings.HasPrefix(got, "/moved") {
					t.Errorf("%s on %s with %s=/moved: %s", id, goos, name, got)
				}
			}
		}
	}
}

// The variable that has a client find its file where it is, whatever this
// environment has: none where the file is at home.
func TestMovedTo(t *testing.T) {
	getenv := func(n string) string {
		return map[string]string{"CLAUDE_CONFIG_DIR": "/elsewhere", "USERPROFILE": `C:\Users\u`}[n]
	}
	const claude, windows = "${CLAUDE_CONFIG_DIR:-~}/.claude.json", `${CLAUDE_CONFIG_DIR:-%USERPROFILE%}\.claude.json`
	for _, c := range []struct {
		template, path, name, value string
		ok                          bool
	}{
		{claude, "/h/.claude.json", "CLAUDE_CONFIG_DIR", "", true},
		{claude, "/work/cfg/.claude.json", "CLAUDE_CONFIG_DIR", "/work/cfg", true},
		{claude, "/work/cfg/other.json", "", "", false},
		{windows, `C:\Users\u\.claude.json`, "CLAUDE_CONFIG_DIR", "", true},
		{windows, `D:\cfg\.claude.json`, "CLAUDE_CONFIG_DIR", `D:\cfg`, true},
		{"~/.gemini/settings.json", "/h/.gemini/settings.json", "", "", false},
	} {
		if name, value, ok := agents.MovedTo(c.template, c.path, "/h", getenv); name != c.name || value != c.value || ok != c.ok {
			t.Errorf("MovedTo(%s, %s) = %q, %q, %v; want %q, %q, %v", c.template, c.path, name, value, ok, c.name, c.value, c.ok)
		}
	}
}

func TestPathsFor(t *testing.T) {
	p := agents.Paths{Linux: "l", Darwin: "d", Windows: "w"}
	for goos, want := range map[string]string{"linux": "l", "darwin": "d", "windows": "w", "freebsd": "l"} {
		if got := p.For(goos); got != want {
			t.Errorf("For(%s) = %q, want %q", goos, got, want)
		}
	}
}

// templateVar is a variable a template reads: ${NAME:-…} or %NAME%.
var templateVar = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*):-|%([A-Za-z_][A-Za-z0-9_]*)%`)

// Every variable any template reads is in PathEnv, so a test can blank them
// all and never reach a live client's config.
func TestPathEnvListsEveryTemplateVariable(t *testing.T) {
	env := agents.PathEnv()
	if !slices.IsSorted(env) || len(slices.Compact(slices.Clone(env))) != len(env) {
		t.Errorf("PathEnv() = %q, want sorted, each once", env)
	}
	if want := []string{"APPDATA", "CLAUDE_CONFIG_DIR", "CLINE_MCP_SETTINGS_PATH", "CODEX_HOME", "COPILOT_HOME", "USERPROFILE", "XDG_CONFIG_HOME"}; !slices.Equal(env, want) {
		t.Errorf("PathEnv() = %q, want %q", env, want)
	}
	var templates []string
	paths := func(p agents.Paths) { templates = append(templates, p.Linux, p.Darwin, p.Windows) }
	paths(agents.AgentsSkills)
	// every field of type Paths or []Paths, found by reflection so that a
	// new one is read too
	pathsType := reflect.TypeFor[agents.Paths]()
	for _, c := range agents.Clients {
		v := reflect.ValueOf(c)
		for i := range v.NumField() {
			switch f := v.Field(i); {
			case f.Type() == pathsType:
				paths(f.Interface().(agents.Paths))
			case f.Kind() == reflect.Slice && f.Type().Elem() == pathsType:
				for _, p := range f.Interface().([]agents.Paths) {
					paths(p)
				}
			}
		}
	}
	for _, tmpl := range templates {
		for _, m := range templateVar.FindAllStringSubmatch(tmpl, -1) {
			name := m[1] + m[2]
			if !slices.Contains(env, name) {
				t.Errorf("%q reads %s, which PathEnv() = %q lacks", tmpl, name, env)
			}
		}
	}
}

// Who runs spiffa: --as, then SPIFFA_AGENT, then AI_AGENT, then the markers
// in table order; the other agents' markers that are set are named too.
func TestIdentify(t *testing.T) {
	for _, c := range []struct {
		as     string
		env    []string
		agent  string
		source string
		also   []string
	}{
		{"", nil, "", "", nil},
		{"bot-2", []string{"SPIFFA_AGENT=bot-1"}, "bot-2", "--as", nil},
		{"", []string{"SPIFFA_AGENT=bot-1", "CLAUDECODE=1"}, "bot-1", "SPIFFA_AGENT", []string{"CLAUDECODE (claude-code)"}},
		{"", []string{"AI_AGENT=Claude Code"}, "claude-code", "AI_AGENT", nil},
		{"", []string{"AI_AGENT=github-copilot-cli"}, "copilot", "AI_AGENT", nil},
		{"", []string{"AI_AGENT=1"}, "agent", "AI_AGENT", nil},
		{"", []string{"AI_AGENT=false", "GEMINI_CLI=1"}, "gemini-cli", "GEMINI_CLI", nil},
		{"", []string{"CLAUDECODE=0"}, "", "", nil},
		{"", []string{"CODEX_HOME=/x"}, "", "", nil},
		{"", []string{"CODEX_THREAD_ID=019b"}, "codex", "CODEX_THREAD_ID", nil},
		{"", []string{"OPENCODE=yes"}, "", "", nil},
		{"", []string{"OPENCODE=1"}, "opencode", "OPENCODE", nil},
		{"", []string{"CURSOR_TRACE_ID=x"}, "", "", nil},
		{"", []string{"CURSOR_AGENT=1"}, "cursor", "CURSOR_AGENT", nil},
		{"", []string{"KILO=1"}, "kilocode", "KILO", nil},
		{"", []string{"CLAUDECODE=1", "CODEX_THREAD_ID=x"}, "claude-code", "CLAUDECODE", []string{"CODEX_THREAD_ID (codex)"}},
		// more of AI_AGENT: falsy values, case and space, a slug cut to 40,
		// and the NAME_VERSION_KIND form Claude Code sets, whose name is the
		// agent so that each version is not an agent of its own
		{"", []string{"AI_AGENT= Off ", "CLAUDECODE=1"}, "claude-code", "CLAUDECODE", nil},
		{"", []string{"AI_AGENT=0"}, "", "", nil},
		{"", []string{"AI_AGENT=claude-code_2-1-341_agent", "CLAUDECODE=1"}, "claude-code", "AI_AGENT", nil},
		{"", []string{"AI_AGENT=claude-code/2.1.341/agent"}, "claude-code", "AI_AGENT", nil},
		{"", []string{"AI_AGENT=My_Agent"}, "my-agent", "AI_AGENT", nil},
		{"", []string{"AI_AGENT=github-copilot"}, "copilot", "AI_AGENT", nil},
		{"", []string{"AI_AGENT=--Bot--"}, "bot", "AI_AGENT", nil},
		{"", []string{"AI_AGENT=" + strings.Repeat("a", 39) + " b"}, strings.Repeat("a", 39), "AI_AGENT", nil},
		{"", []string{"AI_AGENT=Ägent"}, "gent", "AI_AGENT", nil},
		{"", []string{"AI_AGENT=cursor", "CURSOR_AGENT=1"}, "cursor", "AI_AGENT", nil},
		// several markers of one other agent are each named; a value must match
		{"", []string{"CLAUDECODE=1", "CODEX_SANDBOX=seccomp", "CODEX_THREAD_ID=x", "COPILOT_CLI=0"}, "claude-code", "CLAUDECODE",
			[]string{"CODEX_THREAD_ID (codex)", "CODEX_SANDBOX (codex)"}},
		{"", []string{"PI_CODING_AGENT=true", "GROK_AGENT=1"}, "grok", "GROK_AGENT", []string{"PI_CODING_AGENT (pi)"}},
	} {
		env := map[string]string{}
		for _, kv := range c.env {
			k, v, _ := strings.Cut(kv, "=")
			env[k] = v
		}
		got := agents.Identify(c.as, func(name string) string { return env[name] })
		if got.Agent != c.agent || got.Source != c.source || !slices.Equal(got.Also, c.also) {
			t.Errorf("Identify(%q, %q) = %+v, want agent %q from %q, also %q", c.as, c.env, got, c.agent, c.source, c.also)
		}
	}
}

// MarkerEnv names every variable Identify reads, so a test can blank them
// all and run as the owner inside any agent's shell.
func TestMarkerEnvListsEveryNameIdentifyReads(t *testing.T) {
	env := agents.MarkerEnv()
	if !slices.IsSorted(env) || len(slices.Compact(slices.Clone(env))) != len(env) {
		t.Errorf("MarkerEnv() = %q, want sorted, each once", env)
	}
	want := []string{"SPIFFA_AGENT", "AI_AGENT"}
	for _, c := range agents.Clients {
		for _, m := range c.Markers {
			want = append(want, m.Env)
		}
	}
	for _, h := range agents.Harnesses {
		for _, m := range h.Markers {
			want = append(want, m.Env)
		}
	}
	for _, name := range want {
		if !slices.Contains(env, name) {
			t.Errorf("MarkerEnv() = %q lacks %s", env, name)
		}
	}
	// and it reads nothing else: with every name it lists blank, no agent
	read := map[string]bool{}
	agents.Identify("", func(name string) string { read[name] = true; return "" })
	for name := range read {
		if !slices.Contains(env, name) {
			t.Errorf("Identify reads %s, which MarkerEnv() = %q lacks", name, env)
		}
	}
}
