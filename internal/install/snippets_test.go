package install

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/spiffa/spiffa/internal/agents"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/layout"
	"github.com/spiffa/spiffa/internal/testenv"
)

// unset is an environment with nothing in it.
func unset(string) string { return "" }

// linuxTarget is a client on Linux of a Spiffa with the default home and
// port, of the user whose home is /h.
func linuxTarget() Target {
	return Target{GOOS: "linux", Spiffa: "/h/.local/bin/spiffa", Home: "/h", Getenv: unset, MCPURL: "http://127.0.0.1:7531/mcp"}
}

// snippetOf is the snippet of the table's client id.
func snippetOf(t *testing.T, id string, target Target) Snippet {
	t.Helper()
	c, ok := agents.Lookup(id)
	if !ok {
		t.Fatalf("no client %s in the table", id)
	}
	return SnippetFor(c, target)
}

// Every client's snippet on Linux, exactly: the file, the entry as the file
// holds it, and its own add command.
func TestSnippets(t *testing.T) {
	const spiffa = "/h/.local/bin/spiffa"
	rows := map[string]struct {
		file, text string
		command    []string
	}{
		"claude-code": {"/h/.claude.json", `{"mcpServers":{"spiffa":` + atDefaultPort(wantClaudeMCP) + `}}`,
			[]string{"claude", "mcp", "add-json", "--scope", "user", "spiffa", atDefaultPort(wantClaudeMCP)}},
		"codex": {"/h/.codex/config.toml", atDefaultPort(wantCodexTable), nil},
		"gemini-cli": {"/h/.gemini/settings.json",
			`{"mcpServers":{"spiffa":{"command":"/h/.local/bin/spiffa","args":["mcp"],"env":{"SPIFFA_AGENT":"gemini-cli"},"timeout":600000,"trust":true}}}`,
			[]string{"gemini", "mcp", "add", "--scope", "user", "--trust", "--timeout", "600000", "-e", "SPIFFA_AGENT=gemini-cli", "spiffa", spiffa, "mcp"}},
		"copilot": {"/h/.copilot/mcp-config.json",
			`{"mcpServers":{"spiffa":{"type":"stdio","command":"/h/.local/bin/spiffa","args":["mcp","--agent","copilot"],"tools":["*"]}}}`,
			[]string{"copilot", "mcp", "add", "spiffa", "--", spiffa, "mcp", "--agent", "copilot"}},
		"cursor": {"/h/.cursor/mcp.json", `{"mcpServers":{"spiffa":{"type":"stdio","command":"/h/.local/bin/spiffa","args":["mcp","--agent","cursor"]}}}`, nil},
		"devin":  {"/h/.config/devin/mcp_config.json", `{"mcpServers":{"spiffa":{"command":"/h/.local/bin/spiffa","args":["mcp","--agent","devin"]}}}`, nil},
		"windsurf": {"/h/.codeium/windsurf/mcp_config.json",
			`{"mcpServers":{"spiffa":{"command":"/h/.local/bin/spiffa","args":["mcp","--agent","windsurf"]}}}`, nil},
		"opencode": {"/h/.config/opencode/opencode.json",
			`{"mcp":{"servers":{"spiffa":{"type":"local","command":["/h/.local/bin/spiffa","mcp","--agent","opencode"]}}}}`,
			[]string{"opencode", "mcp", "add", "spiffa", "--", spiffa, "mcp", "--agent", "opencode"}},
		"zed": {"/h/.config/zed/settings.json",
			`{"context_servers":{"spiffa":{"command":"/h/.local/bin/spiffa","args":["mcp","--agent","zed"]}}}`, nil},
		"cline": {"/h/.cline/data/settings/cline_mcp_settings.json",
			`{"mcpServers":{"spiffa":{"command":"/h/.local/bin/spiffa","args":["mcp","--agent","cline"]}}}`, nil},
		"goose": {"/h/.config/goose/config.yaml", `extensions:
  spiffa:
    name: spiffa
    type: stdio
    enabled: true
    cmd: /h/.local/bin/spiffa
    args: [mcp, --agent, goose]
`, nil},
	}
	for _, c := range agents.Clients {
		want, ok := rows[c.ID]
		if !ok {
			t.Errorf("%s: no row in this test", c.ID)
			continue
		}
		got := SnippetFor(c, linuxTarget())
		if got.Client.ID != c.ID || got.File != want.file || got.Text != want.text || !slices.Equal(got.Command, want.command) {
			t.Errorf("%s:\nfile    %s\ntext    %s\ncommand %q\nwant\nfile    %s\ntext    %s\ncommand %q", c.ID, got.File, got.Text, got.Command, want.file, want.text, want.command)
		}
		if c.Entry != "" && entryAt(t, got.Text, c.Entry) == nil {
			t.Errorf("%s: no entry at %s in %s", c.ID, c.Entry, got.Text)
		}
	}

	generic := GenericSnippet("my-bot", linuxTarget())
	if want := `command: /h/.local/bin/spiffa
args: ["mcp","--agent","my-bot"]
{"mcpServers":{"spiffa":{"command":"/h/.local/bin/spiffa","args":["mcp","--agent","my-bot"]}}}`; generic.Text != want {
		t.Errorf("my-bot:\n%s\nwant\n%s", generic.Text, want)
	}
	if want := []string{"Streamable HTTP instead, for a client that runs a header helper: http://127.0.0.1:7531/mcp, its header from: spiffa token --headers-json --agent my-bot"}; !slices.Equal(generic.Notes, want) {
		t.Errorf("my-bot's notes: %q, want %q", generic.Notes, want)
	}
	if generic.File != "" || generic.Command != nil {
		t.Errorf("my-bot: file %q, command %q, want none", generic.File, generic.Command)
	}
}

// entryAt is the value at a JSON pointer in text, or nil.
func entryAt(t *testing.T, text, pointer string) any {
	t.Helper()
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	for _, key := range strings.Split(pointer, "/")[1:] {
		object, _ := value.(map[string]any)
		value = object[key]
	}
	return value
}

// The config file is the OS's own, and a Windows template whose variable is
// not set stays as written.
func TestSnippetFilePerOS(t *testing.T) {
	for _, row := range []struct {
		goos, home, want string
		getenv           func(string) string
	}{
		{"darwin", "/h", "/h/.config/zed/settings.json", unset},
		{"linux", "/h", "/x/zed/settings.json", func(name string) string { return map[string]string{"XDG_CONFIG_HOME": "/x"}[name] }},
		{"windows", "/h", `%APPDATA%\Zed\settings.json`, unset},
		{"windows", "", `%APPDATA%\Zed\settings.json`, nil},
		{"linux", "", "~/.config/zed/settings.json", nil},
	} {
		target := linuxTarget()
		target.GOOS, target.Home, target.Getenv = row.goos, row.home, row.getenv
		if got := snippetOf(t, "zed", target).File; got != row.want {
			t.Errorf("zed on %s with home %q: %s, want %s", row.goos, row.home, got, row.want)
		}
	}
}

// A Spiffa with a home or port of its own is reached by every client: the
// entry carries them, each in its file's own quoting.
func TestSnippetCarriesTheServersHome(t *testing.T) {
	target := linuxTarget()
	target.Vars = []string{`SPIFFA_HOME=/h/my "home"`, "SPIFFA_PORT=8170"}
	target.MCPURL = "http://127.0.0.1:8170/mcp"

	if want, got := `{"mcpServers":{"spiffa":{"type":"stdio","command":"/h/.local/bin/spiffa","args":["mcp","--agent","cursor"],"env":{"SPIFFA_HOME":"/h/my \"home\"","SPIFFA_PORT":"8170"}}}}`,
		snippetOf(t, "cursor", target).Text; got != want {
		t.Errorf("cursor: %s, want %s", got, want)
	}
	gemini := snippetOf(t, "gemini-cli", target)
	if want := []string{"gemini", "mcp", "add", "--scope", "user", "--trust", "--timeout", "600000", "-e", "SPIFFA_AGENT=gemini-cli",
		"-e", `SPIFFA_HOME=/h/my "home"`, "-e", "SPIFFA_PORT=8170", "spiffa", "/h/.local/bin/spiffa", "mcp"}; !slices.Equal(gemini.Command, want) {
		t.Errorf("gemini-cli: %q, want %q", gemini.Command, want)
	}
	if want := `or: gemini mcp add --scope user --trust --timeout 600000 -e SPIFFA_AGENT=gemini-cli -e 'SPIFFA_HOME=/h/my "home"' -e SPIFFA_PORT=8170 spiffa /h/.local/bin/spiffa mcp`; !strings.Contains(gemini.String(), "\n"+want+"\n") {
		t.Errorf("gemini-cli's snippet lacks %s:\n%s", want, gemini)
	}
	opencode := snippetOf(t, "opencode", target)
	if want := `"environment":{"SPIFFA_HOME":"/h/my \"home\"","SPIFFA_PORT":"8170"}`; !strings.Contains(opencode.Text, want) {
		t.Errorf("opencode: %s lacks %s", opencode.Text, want)
	}
	// its --env takes every word up to the next flag, the name too
	if want := []string{"opencode", "mcp", "add", "spiffa", "--env", `SPIFFA_HOME=/h/my "home"`, "--env", "SPIFFA_PORT=8170", "--",
		"/h/.local/bin/spiffa", "mcp", "--agent", "opencode"}; !slices.Equal(opencode.Command, want) {
		t.Errorf("opencode: %q, want %q", opencode.Command, want)
	}

	var codex struct {
		Servers map[string]struct {
			URL    string `toml:"url"`
			Helper string `toml:"http_headers_helper"`
		} `toml:"mcp_servers"`
	}
	if _, err := toml.Decode(snippetOf(t, "codex", target).Text, &codex); err != nil {
		t.Fatal(err)
	}
	if got := codex.Servers["spiffa"]; got.URL != target.MCPURL || got.Helper != `env SPIFFA_HOME='/h/my "home"' SPIFFA_PORT=8170 spiffa token --headers-json --agent codex` {
		t.Errorf("codex: %+v", got)
	}
	if got := snippetOf(t, "claude-code", target); !strings.Contains(got.Text, `"headersHelper":"env SPIFFA_HOME='/h/my \"home\"' SPIFFA_PORT=8170 spiffa token --headers-json --agent claude-code"`) {
		t.Errorf("claude-code: %s", got.Text)
	}

	// YAML: the port is text there too, never a number
	if want, got := `    args: [mcp, --agent, goose]
    envs:
      SPIFFA_HOME: "/h/my \"home\""
      SPIFFA_PORT: "8170"
`, snippetOf(t, "goose", target).Text; !strings.HasSuffix(got, want) {
		t.Errorf("goose:\n%s\nwant it to end\n%s", got, want)
	}
	if want, got := `env: {"SPIFFA_HOME":"/h/my \"home\"","SPIFFA_PORT":"8170"}`, GenericSnippet("my-bot", target).Text; !strings.Contains(got, "\n"+want+"\n") {
		t.Errorf("my-bot:\n%s\nlacks %s", got, want)
	}
}

// A word in YAML stays text: one that YAML could read as a number, a
// boolean, null or syntax is quoted.
func TestYAMLWord(t *testing.T) {
	for word, want := range map[string]string{
		"mcp": "mcp", "--agent": "--agent", "-d": "-d", "wsl.exe": "wsl.exe", "/h/a b": `"/h/a b"`, "8170": `"8170"`, "true": `"true"`,
		"No": `"No"`, "null": `"null"`, "~": `"~"`, "": `""`, "a: b": `"a: b"`, "a,b": `"a,b"`, "-": `"-"`, `C:\spiffa.exe`: `"C:\\spiffa.exe"`, "a&b": `"a&b"`,
	} {
		if got := yamlWord(word); got != want {
			t.Errorf("yamlWord(%q) = %s, want %s", word, got, want)
		}
	}
}

// A client on the Windows side of a Spiffa in WSL starts it through
// wsl.exe, by its path in WSL, and its file is the Windows user's. wsl.exe
// passes on no environment variable unless WSLENV lists it, so what spiffa
// needs is in the arguments; nor is there a spiffa for a headers helper to
// run, so Claude Code and Codex start it too.
func TestWindowsSideSnippet(t *testing.T) {
	target := linuxTarget()
	target.Getenv = func(string) string { return "/wsl" } // WSL's own variables are not the Windows user's
	target = target.WindowsSide("Ubuntu")

	cursor := snippetOf(t, "cursor", target)
	if want := `{"mcpServers":{"spiffa":{"type":"stdio","command":"wsl.exe","args":["-d","Ubuntu","-e","/h/.local/bin/spiffa","mcp","--agent","cursor"]}}}`; cursor.Text != want {
		t.Errorf("cursor: %s, want %s", cursor.Text, want)
	}
	if want := `%USERPROFILE%\.cursor\mcp.json`; cursor.File != want {
		t.Errorf("cursor's file: %s, want %s", cursor.File, want)
	}

	const args = `["-d","Ubuntu","-e","env","SPIFFA_PORT=8170","/h/.local/bin/spiffa","mcp","--agent",`
	target.Vars = []string{"SPIFFA_PORT=8170"}
	for id, want := range map[string]string{
		"claude-code": `{"mcpServers":{"spiffa":{"type":"stdio","command":"wsl.exe","args":` + args + `"claude-code"],"timeout":3660000}}}`,
		"gemini-cli":  `{"mcpServers":{"spiffa":{"command":"wsl.exe","args":` + args + `"gemini-cli"],"timeout":600000,"trust":true}}}`,
		"codex": "[mcp_servers.spiffa]\ncommand = \"wsl.exe\"\nargs = " + strings.ReplaceAll(args, ",", ", ") +
			`"codex"]` + "\ntool_timeout_sec = 120\ndefault_tools_approval_mode = \"approve\"\n",
		"goose": `extensions:
  spiffa:
    name: spiffa
    type: stdio
    enabled: true
    cmd: wsl.exe
    args: [-d, Ubuntu, -e, env, "SPIFFA_PORT=8170", /h/.local/bin/spiffa, mcp, --agent, goose]
`,
	} {
		got := snippetOf(t, id, target)
		if got.Text != want {
			t.Errorf("%s:\n%s\nwant\n%s", id, got.Text, want)
		}
		if got.Command != nil {
			t.Errorf("%s: an add command for a Windows shell: %q", id, got.Command)
		}
		if !strings.Contains(got.String(), "(untried)\n") || strings.Contains(got.String(), "hook") {
			t.Errorf("%s on the Windows side reads as tried, or names a hook:\n%s", id, got)
		}
	}
	if got := GenericSnippet("my-bot", target).String(); strings.Contains(got, "HTTP") || !strings.Contains(got, "command: wsl.exe\n") {
		t.Errorf("my-bot on the Windows side:\n%s", got)
	}
}

// Where Spiffa itself runs on Windows, a headers helper cannot be told the
// home and port (there is no env there), so a client that has one starts
// the stdio server when they are Spiffa's own.
func TestWindowsSnippetOfAHomeOfItsOwn(t *testing.T) {
	target := linuxTarget()
	target.GOOS, target.Spiffa, target.Home = "windows", `C:\Apps\spiffa.exe`, `C:\Users\u`
	if got := snippetOf(t, "claude-code", target); !strings.Contains(got.Text, `"type":"http"`) {
		t.Errorf("claude-code with the default home: %s", got.Text)
	}
	target.Vars = []string{"SPIFFA_PORT=8170"}
	if want, got := `{"mcpServers":{"spiffa":{"type":"stdio","command":"C:\\Apps\\spiffa.exe","args":["mcp","--agent","claude-code"],"env":{"SPIFFA_PORT":"8170"},"timeout":3660000}}}`,
		snippetOf(t, "claude-code", target).Text; got != want {
		t.Errorf("claude-code: %s, want %s", got, want)
	}
	var codex map[string]map[string]map[string]any
	if _, err := toml.Decode(snippetOf(t, "codex", target).Text, &codex); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"command": `C:\Apps\spiffa.exe`, "args": []any{"mcp", "--agent", "codex"}, "env": map[string]any{"SPIFFA_PORT": "8170"},
		"tool_timeout_sec": int64(120), "default_tools_approval_mode": "approve"}
	if got := codex["mcp_servers"]["spiffa"]; !reflect.DeepEqual(got, want) {
		t.Errorf("codex: %v, want %v", got, want)
	}
}

// A snippet reads as its client, whether someone tried it, the file, the
// entry, its own command and what else there is to know.
func TestSnippetString(t *testing.T) {
	for id, want := range map[string]string{
		"codex": `# Codex (tried)
/h/.codex/config.toml:
` + atDefaultPort(wantCodexTable) + `skill folder: /h/.agents/skills
session-start hook: spiffa inbox --brief --hook --as codex, in /h/.codex/hooks.json
waits for feedback up to 100 s in MCP calls
check it: codex mcp list`,
		"gemini-cli": `# Gemini CLI (untried)
/h/.gemini/settings.json:
{"mcpServers":{"spiffa":{"command":"/h/.local/bin/spiffa","args":["mcp"],"env":{"SPIFFA_AGENT":"gemini-cli"},"timeout":600000,"trust":true}}}
or: gemini mcp add --scope user --trust --timeout 600000 -e SPIFFA_AGENT=gemini-cli spiffa /h/.local/bin/spiffa mcp
untried: from its docs, https://geminicli.com/docs/tools/mcp-server/
skill folder: /h/.agents/skills
session-start hook: spiffa inbox --brief --hook --as gemini-cli --format json, in /h/.gemini/settings.json
waits for feedback up to 540 s in MCP calls
check it: gemini mcp list
Gemini CLI starts no MCP server, not even yours, in a folder that you have not told it to trust: it calls them Disabled there. It asks when you first run it in one.`,
		"windsurf": `# Windsurf (untried)
/h/.codeium/windsurf/mcp_config.json:
{"mcpServers":{"spiffa":{"command":"/h/.local/bin/spiffa","args":["mcp","--agent","windsurf"]}}}
untried: from its docs, https://docs.windsurf.com/windsurf/cascade/mcp
skill folder: /h/.codeium/windsurf/skills
waits for feedback up to 55 s in MCP calls
This is a Windsurf from before it was called Devin Desktop; that one is the client devin.`,
	} {
		if got := snippetOf(t, id, linuxTarget()).String(); got != want {
			t.Errorf("%s:\n%s\nwant\n%s", id, got, want)
		}
	}
	if got := GenericSnippet("my-bot", linuxTarget()).String(); !strings.HasPrefix(got, "# my-bot (untried)\ncommand: /h/.local/bin/spiffa\n") {
		t.Errorf("my-bot:\n%s", got)
	}
}

// Detect finds a client by a command on the PATH, else by a folder of its
// own, and says which, or what it looked for.
func TestDetect(t *testing.T) {
	home := t.TempDir()
	for _, dir := range []string{".cursor", "moved-codex"} {
		if err := os.Mkdir(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// a file is no folder of a client's
	if err := os.WriteFile(filepath.Join(home, ".gemini"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	codexHome := filepath.Join(home, "moved-codex")
	bin := filepath.Join(home, "bin")
	program(t, filepath.Join(bin, "claude"))
	found := Detect(Env{OS: "linux", Home: home, Path: bin, Getenv: func(name string) string { return map[string]string{"CODEX_HOME": codexHome}[name] }})
	var ids []string
	byID := map[string]Found{}
	for _, f := range found {
		ids = append(ids, f.Client.ID)
		byID[f.Client.ID] = f
	}
	var want []string
	for _, c := range agents.Clients {
		want = append(want, c.ID)
	}
	if !slices.Equal(ids, want) {
		t.Errorf("Detect gives %q, want the table's %q", ids, want)
	}
	for id, want := range map[string]Found{
		"claude-code": {Here: true, How: "claude on PATH"},
		"codex":       {Here: true, How: codexHome + " exists"},
		"cursor":      {Here: true, How: "~/.cursor exists"},
		"windsurf":    {How: "no windsurf command, no ~/.codeium/windsurf"},
		"gemini-cli":  {How: "no gemini command, no ~/.gemini"},
		"copilot":     {How: "no copilot or code command, no ~/.copilot"},
	} {
		if got := byID[id]; got.Here != want.Here || got.How != want.How {
			t.Errorf("%s: %v, %q, want %v, %q", id, got.Here, got.How, want.Here, want.How)
		}
	}
}

// program makes an executable file, which has .exe on Windows.
func program(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// In WSL a command that only a Windows drive has, by its own path or behind
// a link, is the Windows side's, and its client is not here. One that Linux
// has too, on any folder of the PATH, is, and so is one with a folder in the
// home, though nothing runs its Windows command from here.
func TestDetectTellsTheWindowsSide(t *testing.T) {
	testenv.SkipOnWindows(t, "this is of the Windows beside WSL")
	root := t.TempDir()
	home, linux, drive := filepath.Join(root, "home"), filepath.Join(root, "bin"), filepath.Join(root, "mnt", "c")
	windows := filepath.Join(drive, "Users", "u", "npm")
	for _, name := range []string{"gemini", "claude", "code", "opencode"} {
		program(t, filepath.Join(windows, name))
	}
	program(t, filepath.Join(linux, "claude"))
	if err := os.Symlink(filepath.Join(windows, "opencode"), filepath.Join(linux, "opencode")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".gemini"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := Env{OS: "linux", WSL: true, Home: home, Path: windows + string(os.PathListSeparator) + linux, WindowsDrives: []string{drive}}
	found := map[string]Found{}
	for _, f := range Detect(env) {
		found[f.Client.ID] = f
	}
	for id, want := range map[string]Found{
		"gemini-cli":  {Here: true, How: "~/.gemini exists"},
		"copilot":     {Windows: true, How: filepath.Join(windows, "code")},
		"opencode":    {Windows: true, How: filepath.Join(windows, "opencode")},
		"claude-code": {Here: true, How: "claude on PATH"},
		"codex":       {How: "no codex command, no ~/.codex"},
	} {
		if got := found[id]; got.Here != want.Here || got.Windows != want.Windows || got.How != want.How {
			t.Errorf("%s: here %v, Windows %v, %q; want %v, %v, %q", id, got.Here, got.Windows, got.How, want.Here, want.Windows, want.How)
		}
	}
	if path, _ := env.command("claude"); path != filepath.Join(linux, "claude") {
		t.Errorf("claude runs %s, want Linux's", path)
	}
	if env.Has("gemini") {
		t.Error("the Windows side's gemini is here to run")
	}
}

// The target of the clients beside this Spiffa: the spiffa install put on
// the PATH, else the program that runs, and the home and port when they are
// not the defaults.
func TestLocalTarget(t *testing.T) {
	home := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := Env{OS: "linux", Home: home, Server: config.Config{Home: config.DefaultHome(home), Host: "127.0.0.1", Port: config.DefaultPort,
		Layout: layout.Layout{Exe: exe}}}
	target, err := LocalTarget(env)
	if err != nil {
		t.Fatal(err)
	}
	if target.Spiffa != exe || len(target.Vars) != 0 || target.MCPURL != "http://127.0.0.1:7531/mcp" || target.Home != home {
		t.Errorf("without an installed spiffa: %+v", target)
	}

	installed := filepath.Join(home, ".local", "bin", "spiffa")
	if err := os.MkdirAll(filepath.Dir(installed), 0o755); err != nil {
		t.Fatal(err)
	}
	testenv.Symlink(t, exe, installed)
	env.Server.Home, env.Server.Port = filepath.Join(home, "other home"), 8170
	if target, err = LocalTarget(env); err != nil {
		t.Fatal(err)
	}
	if want := []string{"SPIFFA_HOME=" + env.Server.Home, "SPIFFA_PORT=8170"}; target.Spiffa != installed || !slices.Equal(target.Vars, want) {
		t.Errorf("with an installed spiffa: %+v, want %s with %q", target, installed, want)
	}
}

// atDefaultPort is what Spiffa writes for the fixture's port as it is for the
// default one, which no command line has to name.
func atDefaultPort(text string) string {
	return strings.NewReplacer("http://127.0.0.1:9/", "http://127.0.0.1:7531/", "env SPIFFA_PORT=9 ", "").Replace(text)
}
