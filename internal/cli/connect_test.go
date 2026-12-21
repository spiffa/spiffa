package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/agents"
	spiffamcp "github.com/spiffa/spiffa/internal/mcp"
	"github.com/spiffa/spiffa/internal/testenv"
)

// spiffa connect prints how to add Spiffa to a client, one of the table's
// or any other by a name of its own, and the instructions for a client
// without skills. It starts no server.
func TestConnectPrint(t *testing.T) {
	e := newEnv(t)
	home, err := json.Marshal(e.home)
	if err != nil {
		t.Fatal(err)
	}
	bot := []string{`"--agent","my-bot"`}
	if runtime.GOOS != "windows" { // which has no env to give the helper this home
		bot = append(bot, "spiffa token --headers-json --agent my-bot")
	}
	for _, row := range []struct {
		args, want []string
	}{
		{[]string{"cursor", "--print"}, []string{filepath.Join(".cursor", "mcp.json"), `"--agent","cursor"`, `"SPIFFA_HOME":` + string(home)}},
		{[]string{"my-bot", "--print"}, bot},
	} {
		out := e.ok(append([]string{"connect"}, row.args...)...)
		for _, want := range row.want {
			if !strings.Contains(out, want) {
				t.Errorf("connect %q lacks %s:\n%s", row.args, want, out)
			}
		}
	}
	if got := e.fails("connect", "cursor", "--print", "--windows"); got != "spiffa: --windows is for a Spiffa in WSL: WSL_DISTRO_NAME is not set\n" {
		t.Errorf("connect --windows outside WSL: %q", got)
	}
	windows := e.with("WSL_DISTRO_NAME=Ubuntu", "USERPROFILE=/mnt/c/Users/u").ok("connect", "cursor", "--print", "--windows")
	for _, want := range []string{`%USERPROFILE%\.cursor\mcp.json:`, `"command":"wsl.exe","args":["-d","Ubuntu","-e",`} {
		if !strings.Contains(windows, want) {
			t.Errorf("connect cursor --print --windows lacks %s:\n%s", want, windows)
		}
	}
	first, _, _ := strings.Cut(spiffamcp.Instructions, "\n\n")
	if got := e.ok("connect", "--instructions"); got != first+"\n" {
		t.Errorf("connect --instructions: %q, want the first paragraph %q", got, first)
	}
	if e.health() != nil {
		t.Error("spiffa connect started the server")
	}
}

// spiffa connect --list gives every client of the table a line: whether it
// is found, how spiffa connects it and whether someone tried it. One found
// without its own command gets a snippet.
func TestConnectList(t *testing.T) {
	e := newEnv(t).with("PATH=" + t.TempDir())
	lines := strings.Split(strings.TrimSuffix(e.ok("connect", "--list"), "\n"), "\n")
	if len(lines) != len(agents.Clients) {
		t.Fatalf("connect --list: %d lines, want %d:\n%s", len(lines), len(agents.Clients), strings.Join(lines, "\n"))
	}
	for i, c := range agents.Clients {
		if !strings.HasPrefix(lines[i], c.ID+" ") || !strings.Contains(lines[i], "  "+c.Name+"  ") {
			t.Errorf("line %d: %q, want %s's", i+1, lines[i], c.ID)
		}
	}
	for _, row := range []struct {
		vars []string
		want string
	}{
		{nil, "codex         Codex  not found  its TOML config  tried"},
		{nil, "gemini-cli    Gemini CLI  not found  its own command  untried"},
		{nil, "cursor        Cursor  not found  a printed snippet  untried"},
		{[]string{"COPILOT_HOME=" + t.TempDir()}, "copilot       VS Code / GitHub Copilot  found  a printed snippet  untried"},
	} {
		if out := e.with(append(row.vars, "HOME="+t.TempDir())...).ok("connect", "--list"); !strings.Contains("\n"+out, "\n"+row.want+"\n") {
			t.Errorf("connect --list with %q lacks %q:\n%s", row.vars, row.want, out)
		}
	}
}

// spiffa connect writes for the clients of this home, here Codex, which
// needs no command of its own; --list tells it is connected; and spiffa
// disconnect takes it back. Neither starts the server. The home and the PATH
// are the test's: connect writes a client's own config.
func TestConnectAndDisconnect(t *testing.T) {
	e, home := newEnv(t), t.TempDir()
	e = e.with("HOME="+home, "USERPROFILE="+home, "PATH="+t.TempDir())
	config := filepath.Join(home, ".codex", "config.toml")
	if err := os.Mkdir(filepath.Dir(config), 0o755); err != nil {
		t.Fatal(err)
	}
	out := e.ok("connect", "--hook")
	connected, entry := "Codex: connected (MCP server, skill, session-start hook).\n", "SPIFFA_PORT="+strconv.Itoa(e.port)+" spiffa token --headers-json --agent codex"
	if runtime.GOOS == "windows" {
		// no env there gives a command line this home: an MCP entry that
		// starts spiffa, and no hook
		connected, entry = "Codex: connected (MCP server, skill).\n", `SPIFFA_PORT = "`+strconv.Itoa(e.port)+`"`
	}
	for _, want := range []string{connected, "Claude Code: skipped: not found (no claude command, no ~/.claude).\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("connect --hook lacks %q:\n%s", want, out)
		}
	}
	if text, err := os.ReadFile(config); err != nil || !strings.Contains(string(text), entry) {
		t.Errorf("config.toml after connect: %v\n%s", err, text)
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "skills", "spiffa", "SKILL.md")); err != nil {
		t.Errorf("the skill after connect: %v", err)
	}
	if want, out := "codex         Codex  connected  its TOML config  tried\n", e.ok("connect", "--list"); !strings.Contains(out, want) {
		t.Errorf("connect --list lacks %q:\n%s", want, out)
	}
	if out := e.ok("disconnect", "codex"); !strings.HasSuffix(out, "Codex: disconnected, and spiffa install leaves it out from now on.\n") {
		t.Errorf("disconnect codex: %q", out)
	}
	if want, out := "codex         Codex  disconnected  its TOML config  tried\n", e.ok("connect", "--list"); !strings.Contains(out, want) {
		t.Errorf("connect --list lacks %q:\n%s", want, out)
	}
	if want, out := "Codex: skipped: you disconnected it. To connect it again: spiffa connect codex.\n", e.ok("connect"); !strings.Contains(out, want) {
		t.Errorf("connect after disconnect lacks %q:\n%s", want, out)
	}
	if _, err := os.Stat(config); !os.IsNotExist(err) {
		t.Errorf("config.toml, which connect made, after disconnect: %v", err)
	}
	if e.health() != nil {
		t.Error("connect or disconnect started the server")
	}
	e.ok("uninstall")
	if _, err := os.Lstat(filepath.Join(home, ".agents", "skills", "spiffa")); !os.IsNotExist(err) {
		t.Errorf("the skill's link after uninstall: %v", err)
	}
}

// The command fails when a client that was named is not connected in the
// end, once every client had its turn; one that was only found and is the
// user's to add is no failure.
func TestConnectFails(t *testing.T) {
	testenv.SkipOnWindows(t, "a folder in the config's place fails otherwise there")
	e, home := newEnv(t), t.TempDir()
	e = e.with("HOME="+home, "PATH="+t.TempDir())
	if err := os.MkdirAll(filepath.Join(home, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out := e.ok("connect"); !strings.Contains(out, "Cursor: found (~/.cursor exists); add Spiffa to ~/.cursor/mcp.json yourself") {
		t.Errorf("connect says:\n%s", out)
	}
	if err := os.MkdirAll(filepath.Join(home, ".codex", "config.toml"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := e.run("connect", "codex", "cursor")
	if code != 1 || errOut != "spiffa: not connected, or not in full: Codex, Cursor\n" {
		t.Errorf("connect with a config that is a folder: exit %d %q", code, errOut)
	}
	for _, want := range []string{"Codex: not connected. No MCP server: ", "Cursor: found ("} {
		if !strings.Contains(out, want) {
			t.Errorf("connect lacks %q:\n%s", want, out)
		}
	}
	// once the user added it, Cursor is connected
	snippet := strings.Split(e.ok("connect", "cursor", "--print"), "\n")
	if err := os.WriteFile(filepath.Join(home, ".cursor", "mcp.json"), []byte(snippet[2]), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := e.ok("connect", "cursor"); !strings.Contains(out, "Cursor: connected (MCP server, skill).\n") {
		t.Errorf("connect cursor after its entry was added: %s", out)
	}
	if got := e.fails("connect"); got != "spiffa: not connected, or not in full: Codex\n" {
		t.Errorf("connect with a client that fails: %q", got)
	}
}

// A client that the user's own changes to Spiffa's entry leave connected is
// no failure of a connect that names it.
func TestConnectByAnEntryTheUserChanged(t *testing.T) {
	e, home, bin := newEnv(t), t.TempDir(), t.TempDir()
	e = e.with("HOME="+home, "USERPROFILE="+home, "PATH="+bin)
	config := filepath.Join(home, ".codex", "config.toml")
	if err := os.Mkdir(filepath.Dir(config), 0o755); err != nil {
		t.Fatal(err)
	}
	testenv.FakeProgram(t, bin, "spiffa") // this spiffa, which the entry's helper starts
	e.ok("connect", "codex")
	text, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	mine := strings.Replace(string(text), "default_tools_approval_mode = \"approve\"\n", "", 1)
	if err := os.WriteFile(config, []byte(mine), 0o600); err != nil {
		t.Fatal(err)
	}
	if want, out := "Codex: connected by an entry you changed (MCP server, skill). spiffa connect codex --print shows Spiffa's.\n", e.ok("connect", "codex"); !strings.HasSuffix(out, want) {
		t.Errorf("connect codex: %q, want it to end %q", out, want)
	}
	if text, err := os.ReadFile(config); err != nil || string(text) != mine {
		t.Errorf("config.toml after the second connect: %v\n%s", err, text)
	}
}

// A connect that names a client with an entry of the user's fails when that
// does not lead here, and when Spiffa cannot tell, and says which; --list
// says it too.
func TestConnectByAnEntryThatDoesNotCount(t *testing.T) {
	e, home := newEnv(t), t.TempDir()
	e = e.with("HOME="+home, "USERPROFILE="+home, "PATH="+t.TempDir())
	codex, cursor := filepath.Join(home, ".codex", "config.toml"), filepath.Join(home, ".cursor", "mcp.json")
	port := strconv.Itoa(e.port)
	for path, text := range map[string]string{
		codex:  "[mcp_servers.spiffa]\nurl = \"http://127.0.0.1:" + port + "/mcp\"\nhttp_headers = { Authorization = \"Bearer old\" }\n",
		cursor: `{"mcpServers":{"spiffa":{"command":"bridge","args":["http://127.0.0.1:` + port + `/mcp"]}}}`,
	} {
		if err := errors.Join(os.Mkdir(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	out, errOut, code := e.run("connect", "codex", "cursor")
	if want := "spiffa: not connected, or not in full: Codex; Spiffa cannot tell of: Cursor\n"; code != 1 || errOut != want {
		t.Errorf("connect: exit %d %q, want 1 %q", code, errOut, want)
	}
	named := map[string]string{codex: "~/.codex/config.toml", cursor: "~/.cursor/mcp.json"}
	if runtime.GOOS == "windows" {
		named = map[string]string{codex: codex, cursor: cursor} // it has no ~
	}
	for _, want := range []string{
		"Codex: not connected: its [mcp_servers.spiffa] in " + named[codex] + " has a token that is not one of this Spiffa's. Remove it and run spiffa connect codex again for Spiffa's own. Skill linked.\n",
		"Cursor: Spiffa cannot tell whether it is connected: its MCP server spiffa in " + named[cursor] + " starts bridge, which Spiffa does not find from here. If it does not work: see spiffa connect cursor --print for Spiffa's own. Skill linked.\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("connect lacks %q:\n%s", want, out)
		}
	}
	list := e.ok("connect", "--list")
	for _, want := range []string{"codex         Codex  found  its TOML config  tried\n", "cursor        Cursor  maybe connected  a printed snippet  untried\n"} {
		if !strings.Contains(list, want) {
			t.Errorf("connect --list lacks %q:\n%s", want, list)
		}
	}
}

// What spiffa connect does not do it refuses: a client it does not know, a
// name no agent can have, two questions at once.
func TestConnectRefuses(t *testing.T) {
	e := newEnv(t).with("HOME="+t.TempDir(), "PATH="+t.TempDir())
	usage := "spiffa: " + errConnectUsage.Error() + "\n"
	for _, args := range [][]string{{"--print"}, {"cursor", "zed", "--print"}, {"cursor", "--list"}, {"--list", "--instructions"},
		{"--list", "--windows"}, {"cursor", "--windows"}, {"--hook", "--no-hook"}, {"cursor", "--print", "--hook"}, {"--list", "--no-skill"}} {
		if got := e.fails(append([]string{"connect"}, args...)...); got != usage {
			t.Errorf("connect %q: %q, want the usage", args, got)
		}
	}
	for args, want := range map[string]string{
		"connect My --print": `spiffa: agent "My": `,
		"connect My":         "spiffa: unknown client My (spiffa connect --list)\n",
		"connect my-bot":     "spiffa: unknown client my-bot (spiffa connect --list); for any other MCP client: spiffa connect my-bot --print\n",
		"disconnect":         "spiffa: usage: spiffa disconnect CLIENT...\n",
		"disconnect my-bot":  "spiffa: unknown client my-bot (spiffa connect --list)\n",
	} {
		if got := e.fails(strings.Fields(args)...); !strings.HasPrefix(got, want) {
			t.Errorf("spiffa %s: %q, want %q", args, got, want)
		}
	}
}
