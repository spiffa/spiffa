package install

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/testenv"
	"github.com/spiffa/spiffa/skills"
)

// client puts the fake command name on the fixture's PATH.
func (f *fixture) client(name string) {
	f.t.Helper()
	f.confined()
	exe, err := os.Executable()
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.Symlink(exe, filepath.Join(f.root, "bin", name)); err != nil {
		f.t.Fatal(err)
	}
}

// without takes commands off the fixture's PATH, and folders or files out of
// its home.
func (f *fixture) without(commands []string, paths ...string) {
	f.t.Helper()
	for _, name := range commands {
		if err := os.Remove(filepath.Join(f.root, "bin", name)); err != nil {
			f.t.Fatal(err)
		}
	}
	for _, path := range paths {
		if err := os.RemoveAll(f.home(path)); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *fixture) connect(opts ConnectOptions, ids ...string) []Report {
	f.t.Helper()
	f.confined()
	reports, err := Connect(f.t.Context(), f.env, ids, opts)
	if err != nil {
		f.t.Fatalf("connect %q: %v\n%s", ids, err, f.out)
	}
	return reports
}

// onPath puts the fixture's spiffa on the PATH, where an entry's helper finds
// it.
func (f *fixture) onPath() {
	f.t.Helper()
	f.confined()
	if err := os.Symlink(f.env.Server.Layout.Exe, filepath.Join(f.root, "bin", "spiffa")); err != nil {
		f.t.Fatal(err)
	}
}

// connected are the IDs of the clients that have Spiffa's entry, sorted.
func (f *fixture) connected() []string {
	f.t.Helper()
	states, err := States(f.t.Context(), f.env)
	if err != nil {
		f.t.Fatal(err)
	}
	var ids []string
	for _, s := range states {
		if s.Connected {
			ids = append(ids, s.Client.ID)
		}
	}
	slices.Sort(ids)
	return ids
}

// items are install.json's items.
func (f *fixture) items() []Item {
	f.t.Helper()
	var rec record
	if err := json.Unmarshal([]byte(f.read(filepath.Join(f.env.Server.Home, "install.json"))), &rec); err != nil {
		f.t.Fatal(err)
	}
	return rec.Items
}

// wantLine fails the test unless a whole line of the output is line.
func (f *fixture) wantLine(line string) {
	f.t.Helper()
	if !strings.Contains("\n"+f.out.String(), "\n"+line+"\n") {
		f.t.Errorf("no line %q in:\n%s", line, f.out)
	}
}

var withHook = true

// Claude Code gets its entry by its own command, the skill in its own
// folder and in the shared one, and its hook, which names it.
func TestConnectClaudeCode(t *testing.T) {
	f := newFixture(t)
	f.connect(ConnectOptions{Skill: true}, "claude-code")
	f.wantCalls("connect", []string{"claude", "mcp", "add-json", "--scope", "user", "spiffa", wantClaudeMCP})
	f.wantFile(f.home(".claude", "settings.json"), settingsAfter)
	copied := skills.Dir(f.env.Server.Home)
	f.wantSkill()
	f.wantLink(f.home(".agents", "skills", "spiffa"), copied)
	f.wantLink(f.home(".claude", "skills", "spiffa"), copied)
	want := []Item{
		{Kind: kindAgentMCP, Client: "claude-code", Path: f.home(".claude.json"), Content: string(f.claudeServers()["spiffa"])},
		{Kind: kindSkillCopy, Path: copied},
		{Kind: kindLink, Path: f.home(".agents", "skills", "spiffa"), Content: copied},
		{Kind: kindLink, Client: "claude-code", Path: f.home(".claude", "skills", "spiffa"), Content: copied},
		{Kind: kindAgentHook, Client: "claude-code", Path: f.home(".claude", "settings.json"), Backup: f.home(".claude", "settings.json.spiffa-backup"),
			Content: `{"matcher":"startup|resume|compact","hooks":[{"type":"command","command":"env SPIFFA_PORT=9 spiffa inbox --brief --hook --as claude-code"}]}`},
	}
	if got := f.items(); !reflect.DeepEqual(got, want) {
		t.Errorf("install.json records\n%+v\nwant\n%+v", got, want)
	}
	f.wantLine("Claude Code: connected (MCP server, skill, session-start hook).")
	f.wantFile(f.home(".codex", "config.toml"), codexBefore)
}

// Codex's hook comes with --hook only, and stays Spiffa's to keep up from
// then on.
func TestConnectCodexWithHook(t *testing.T) {
	f := newFixture(t)
	f.connect(ConnectOptions{Skill: true, Hook: &withHook}, "codex")
	f.wantCalls("connect")
	f.wantFile(f.home(".codex", "config.toml"), codexBefore+"\n"+wantCodexTable)
	hooks := f.home(".codex", "hooks.json")
	var compact bytes.Buffer
	if err := json.Compact(&compact, []byte(f.read(hooks))); err != nil {
		t.Fatal(err)
	}
	if want := `{"hooks":{"SessionStart":[{"matcher":"startup|resume|compact","hooks":[{"type":"command","command":"env SPIFFA_PORT=9 spiffa inbox --brief --hook --as codex"}]}]}}`; compact.String() != want {
		t.Errorf("hooks.json holds %s, want %s", compact.String(), want)
	}
	f.wantLine("Codex: connected (MCP server, skill, session-start hook).")
	f.said("/hooks in Codex")

	f.out.Reset()
	f.connect(ConnectOptions{Skill: true}, "codex")
	f.wantLine("Codex: connected (MCP server, skill, session-start hook).")
	f.uninstall()
	f.wantGone(hooks)
	f.wantFile(f.home(".codex", "config.toml"), codexBefore)

	// CODEX_HOME moves both files
	f = newFixture(t)
	f.vars["CODEX_HOME"] = f.home("codex home")
	f.connect(ConnectOptions{Skill: true, Hook: &withHook}, "codex")
	f.wantFile(f.home(".codex", "config.toml"), codexBefore)
	f.wantLine("Codex: not found (no codex command, no " + f.home("codex home") + "); add Spiffa to " + f.home("codex home", "config.toml") +
		" yourself: spiffa connect codex --print.")
	f.write(f.home("codex home", "config.toml"), "", 0o600)
	f.connect(ConnectOptions{Skill: true, Hook: &withHook}, "codex")
	f.wantFile(f.home("codex home", "config.toml"), wantCodexTable)
	f.said("Added spiffa's SessionStart hook to " + f.home("codex home", "hooks.json"))
}

// CLAUDE_CONFIG_DIR moves Claude Code's MCP servers, settings and skills, and
// each is connected where it is. Uninstall, from a window with another value
// or none, has claude take the entry out of the file that install.json names.
func TestConnectClaudeCodeElsewhere(t *testing.T) {
	for _, at := range []struct{ connect, uninstall string }{{"work", ""}, {"", "work"}, {"work", "play"}} {
		f := newFixture(t)
		move := func(dir string) {
			if dir != "" {
				dir = f.home(dir)
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			f.vars["CLAUDE_CONFIG_DIR"] = dir
			t.Setenv("CLAUDE_CONFIG_DIR", dir)
		}
		before := f.snapshot()
		move(at.connect)
		f.connect(ConnectOptions{Skill: true}, "claude-code")
		f.wantLine("Claude Code: connected (MCP server, skill, session-start hook).")
		list, settings, skill := f.home(".claude.json"), f.home(".claude", "settings.json"), f.home(".claude", "skills", "spiffa")
		if at.connect != "" {
			f.wantFile(list, claudeJSONBefore)
			f.wantFile(settings, settingsBefore)
			f.wantGone(skill)
			list, settings, skill = f.home("work", ".claude.json"), f.home("work", "settings.json"), f.home("work", "skills", "spiffa")
		}
		for _, path := range []string{list, settings} {
			if !strings.Contains(f.read(path), "--agent claude-code") && !strings.Contains(f.read(path), "--as claude-code") {
				t.Errorf("with CLAUDE_CONFIG_DIR %q %s holds\n%s", at.connect, path, f.read(path))
			}
		}
		f.wantLink(skill, skills.Dir(f.env.Server.Home))

		move(at.uninstall)
		f.uninstall()
		if text := f.read(list); strings.Contains(text, "headersHelper") {
			t.Errorf("connected with CLAUDE_CONFIG_DIR %q and uninstalled with %q, %s holds %s", at.connect, at.uninstall, list, text)
		}
		f.wantGone(skill)
		f.wantFile(f.home(".claude", "settings.json"), before[f.home(".claude", "settings.json")])
		f.wantGone(filepath.Join(f.env.Server.Home, "install.json"))
	}
}

// Gemini CLI gets its agent through the environment, trusts Spiffa's tools,
// and reads its hook's answer as JSON.
func TestConnectGeminiCLI(t *testing.T) {
	f := newFixture(t)
	f.client("gemini")
	f.connect(ConnectOptions{Skill: true, Hook: &withHook}, "gemini-cli")
	program := filepath.Join(f.repo, "dist", "spiffa-linux-amd64") // none is installed yet
	f.wantCalls("connect", []string{"gemini", "mcp", "add", "--scope", "user", "--trust", "--timeout", "600000", "-e", "SPIFFA_AGENT=gemini-cli", "-e", "SPIFFA_PORT=9", "spiffa", program, "mcp"})
	settings := f.home(".gemini", "settings.json")
	entry := `{"args":["mcp"],"command":"` + program + `","env":{"SPIFFA_AGENT":"gemini-cli","SPIFFA_PORT":"9"},"timeout":600000,"trust":true}`
	if got := f.recordedContent(kindAgentMCP); got != entry {
		t.Errorf("install.json records the entry %s, want it as Gemini CLI wrote it, %s", got, entry)
	}
	if got, want := f.recordedContent(kindAgentHook), `{"hooks":[{"type":"command","command":"env SPIFFA_PORT=9 spiffa inbox --brief --hook --as gemini-cli --format json"}]}`; got != want {
		t.Errorf("install.json records the hook %s, want %s", got, want)
	}
	f.wantLine("Gemini CLI: connected (MCP server, skill, session-start hook).")

	// once installed, the entry starts the spiffa on the PATH
	f.install(Options{Agents: "none", NoService: true})
	f.newCalls()
	f.connect(ConnectOptions{Skill: true}, "gemini-cli")
	installed := f.home(".local", "bin", "spiffa")
	f.wantCalls("connect after the install", []string{"gemini", "mcp", "remove", "--scope", "user", "spiffa"},
		[]string{"gemini", "mcp", "add", "--scope", "user", "--trust", "--timeout", "600000", "-e", "SPIFFA_AGENT=gemini-cli", "-e", "SPIFFA_PORT=9", "spiffa", installed, "mcp"})

	f.uninstall()
	f.wantCalls("uninstall", []string{"gemini", "mcp", "remove", "--scope", "user", "spiffa"})
	var left map[string]any
	if err := json.Unmarshal([]byte(f.read(settings)), &left); err != nil || !reflect.DeepEqual(left, map[string]any{"mcpServers": map[string]any{}}) {
		t.Errorf("Gemini CLI's settings after uninstall: %s", f.read(settings))
	}
}

// Copilot is connected by its own command, whose entry has a type of its
// own; without the command, as with VS Code alone, the user gets the line
// and the skill.
func TestConnectCopilotAndPrintOnlyFallback(t *testing.T) {
	f := newFixture(t)
	f.client("copilot")
	f.install(Options{Agents: "none", NoService: true})
	f.connect(ConnectOptions{Skill: true}, "copilot")
	f.wantCalls("connect", []string{"copilot", "mcp", "add", "--env", "SPIFFA_PORT=9", "spiffa", "--", f.home(".local", "bin", "spiffa"), "mcp", "--agent", "copilot"})
	f.wantLink(f.home(".copilot", "skills", "spiffa"), skills.Dir(f.env.Server.Home))
	f.wantLine("VS Code / GitHub Copilot: connected (MCP server, skill).")

	f = newFixture(t)
	if err := os.Mkdir(f.home(".copilot"), 0o755); err != nil {
		t.Fatal(err)
	}
	reports := f.connect(ConnectOptions{Skill: true})
	f.wantLine("VS Code / GitHub Copilot: found (~/.copilot exists); add Spiffa to ~/.copilot/mcp-config.json yourself: spiffa connect copilot --print. Skill linked.")
	f.wantLink(f.home(".copilot", "skills", "spiffa"), skills.Dir(f.env.Server.Home))
	for _, it := range f.items() {
		if it.Client == "copilot" && it.Kind != kindLink {
			t.Errorf("install.json records %+v of a client the user is to add", it)
		}
	}
	for _, r := range reports {
		if want := r.Client.ID == "copilot"; r.Print != want {
			t.Errorf("%s: Print %v, want %v", r.Client.ID, r.Print, want)
		}
	}
	f.wantLine("Windsurf: skipped: not found (no windsurf command, no ~/.codeium/windsurf).")
}

// A client spiffa only prints for is left its config, and gets the skill.
func TestConnectPrintOnlyClientLinksSkill(t *testing.T) {
	f := newFixture(t)
	if err := os.Mkdir(f.home(".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.connect(ConnectOptions{Skill: true}, "cursor")
	f.wantGone(f.home(".cursor", "mcp.json"))
	f.wantLink(f.home(".agents", "skills", "spiffa"), skills.Dir(f.env.Server.Home))
	f.wantLine("Cursor: found (~/.cursor exists); add Spiffa to ~/.cursor/mcp.json yourself: spiffa connect cursor --print. Skill linked.")

	// with neither there is nothing to write
	f = newFixture(t)
	f.connect(ConnectOptions{Skill: true}, "cursor")
	f.wantLine("Cursor: not found (no cursor-agent or cursor command, no ~/.cursor); add Spiffa to ~/.cursor/mcp.json yourself: spiffa connect cursor --print.")
	f.wantGone(f.home(".agents"))
	for _, name := range []string{"install.json", "skills"} {
		f.wantGone(filepath.Join(f.env.Server.Home, name))
	}
}

// A config with comments, or broken, is nobody's to rewrite but the
// user's: it stays byte for byte, nothing of it is recorded, and the user
// gets the line. Uninstall leaves one that became so.
func TestConnectLeavesAFileThatIsNotPlainJSON(t *testing.T) {
	f := newFixture(t)
	f.client("gemini")
	settings, mine := f.home(".gemini", "settings.json"), "{ // mine\n \"a\": 1 }"
	f.write(settings, mine, 0o600)
	f.connect(ConnectOptions{Skill: true, Hook: &withHook}, "gemini-cli")
	f.wantFile(settings, mine)
	f.wantCalls("connect")
	f.said("Left " + settings + " as it is: it is not plain JSON.")
	f.wantLine("Gemini CLI: found (gemini on PATH); add Spiffa to ~/.gemini/settings.json yourself: spiffa connect gemini-cli --print. Skill linked.")
	for _, it := range f.items() {
		if it.Kind == kindAgentHook || it.Kind == kindAgentMCP {
			t.Errorf("install.json records %+v", it)
		}
	}

	// Claude Code's own file reads, its settings do not
	claude := f.home(".claude", "settings.json")
	f.write(claude, mine, 0o600)
	f.connect(ConnectOptions{Skill: true}, "claude-code")
	f.wantFile(claude, mine)
	f.wantLine("Claude Code: connected (MCP server, skill).")

	f = newFixture(t)
	codex, broken := f.home(".codex", "config.toml"), "[mcp_servers\n"
	f.connect(ConnectOptions{Skill: true}, "claude-code", "codex")
	for _, path := range []string{f.home(".claude.json"), f.home(".claude", "settings.json"), codex} {
		f.write(path, map[bool]string{true: broken, false: mine}[path == codex], 0o600)
	}
	f.uninstall()
	f.wantFile(f.home(".claude", "settings.json"), mine)
	f.wantFile(f.home(".claude.json"), mine)
	f.wantFile(codex, broken)
	f.wantGone(filepath.Join(f.env.Server.Home, "install.json"))

	f.connect(ConnectOptions{Skill: true}, "codex")
	f.wantFile(codex, broken)
	f.said("Left " + codex + " as it is: it is not valid TOML (")
}

// The items 0.2.4 wrote are read by their new kinds, and only a write
// saves them so: uninstall takes each back.
func TestLegacyItemsMigrate(t *testing.T) {
	f := newFixture(t)
	f.over("spiffa-0.2.4")
	list := filepath.Join(f.env.Server.Home, "install.json")
	before := f.read(list)
	if _, ok := ServerService(f.env.Server); !ok {
		t.Error("ServerService finds no service in 0.2.4's install.json")
	}
	if got, want := f.connected(), []string{"claude-code", "codex"}; !slices.Equal(got, want) {
		t.Errorf("connected: %q, want %q", got, want)
	}
	f.wantFile(list, before)

	f.uninstall()
	if calls := f.newCalls(); !slices.ContainsFunc(calls, func(c []string) bool {
		return slices.Equal(c, []string{"claude", "mcp", "remove", "--scope", "user", "spiffa"})
	}) {
		t.Errorf("uninstall ran\n%s", callLines(calls))
	}
	for _, gone := range []string{f.home(".claude", "skills", "spiffa"), f.home(".codex", "skills", "spiffa"), list} {
		f.wantGone(gone)
	}
	f.wantFile(f.home(".codex", "config.toml"), f.read(f.home(".codex", "config.toml.spiffa-backup")))
	f.wantFile(f.home(".claude", "settings.json"), f.read(f.home(".claude", "settings.json.spiffa-backup")))
}

// Connecting takes back the link in Codex's own skill folder, as Codex reads
// the shared one; a link the user made there since stays.
func TestConnectRetiresTheCodexSkillLink(t *testing.T) {
	f := newFixture(t)
	f.over("spiffa-0.2.4")
	own := f.home(".codex", "skills", "spiffa")
	f.connect(ConnectOptions{Skill: true}, "codex")
	f.wantGone(own)
	f.wantLink(f.home(".agents", "skills", "spiffa"), skills.Dir(f.env.Server.Home))
	f.wantLine("Removed ~/.codex/skills/spiffa: Codex reads the skill from ~/.agents/skills now.")

	f = newFixture(t)
	f.over("spiffa-0.2.4")
	own = f.home(".codex", "skills", "spiffa")
	if err := errors.Join(os.Remove(own), os.Symlink(f.root, own)); err != nil {
		t.Fatal(err)
	}
	f.connect(ConnectOptions{Skill: true}, "codex")
	f.wantLink(own, f.root)
	for _, it := range f.items() {
		if it.Path == own {
			t.Errorf("install.json still records %+v", it)
		}
	}
}

// Disconnect takes back one client's items; the skill's copy and the shared
// link, every client's, stay.
func TestDisconnect(t *testing.T) {
	f := newFixture(t)
	f.client("gemini")
	f.connect(ConnectOptions{Skill: true, Hook: &withHook}, "claude-code", "gemini-cli")
	f.newCalls()
	claude := slices.DeleteFunc(f.items(), func(it Item) bool { return it.Client == "gemini-cli" })
	if err := Disconnect(t.Context(), f.env, []string{"gemini-cli", "codex"}); err != nil {
		t.Fatal(err)
	}
	f.wantCalls("disconnect", []string{"gemini", "mcp", "remove", "--scope", "user", "spiffa"})
	if got := f.items(); !reflect.DeepEqual(got, claude) {
		t.Errorf("install.json records\n%+v\nwant still\n%+v", got, claude)
	}
	if text := f.read(f.home(".gemini", "settings.json")); strings.Contains(text, "spiffa") {
		t.Errorf("Gemini CLI's settings after disconnect: %s", text)
	}
	f.wantLine("Gemini CLI: disconnected, and spiffa install leaves it out from now on.")
	f.wantLine("Codex: nothing to disconnect. spiffa install leaves it out from now on.")
	f.wantSkill()
	f.wantLink(f.home(".agents", "skills", "spiffa"), skills.Dir(f.env.Server.Home))

	if err := Disconnect(t.Context(), f.env, []string{"nope"}); err == nil || err.Error() != "unknown client nope (spiffa connect --list)" {
		t.Errorf("disconnect nope: %v", err)
	}
	if _, err := Connect(t.Context(), f.env, []string{"claude-code", "nope"}, ConnectOptions{}); err == nil || err.Error() != "unknown client nope (spiffa connect --list)" {
		t.Errorf("connect nope: %v", err)
	}
}

// Connecting again runs no command and writes nothing new.
func TestConnectTwiceIsIdempotent(t *testing.T) {
	f := newFixture(t)
	f.client("gemini")
	f.client("copilot")
	f.connect(ConnectOptions{Skill: true, Hook: &withHook})
	f.newCalls()
	files := f.snapshot()
	f.connect(ConnectOptions{Skill: true})
	f.wantCalls("the second connect")
	if again := f.snapshot(); !reflect.DeepEqual(again, files) {
		t.Error("the second connect changed files")
	}
	// nor does a client need its command for what is there already
	f.without([]string{"gemini", "copilot", "claude"})
	f.out.Reset()
	f.connect(ConnectOptions{Skill: true})
	for _, line := range []string{"Claude Code: connected (MCP server, skill, session-start hook).",
		"Gemini CLI: connected (MCP server, skill, session-start hook).", "VS Code / GitHub Copilot: connected (MCP server, skill)."} {
		f.wantLine(line)
	}
}

// A client of the Windows side is left alone, named or not, and told how to
// connect it; its command never runs.
func TestConnectLeavesTheWindowsSide(t *testing.T) {
	f := newFixture(t)
	windows := filepath.Join(f.env.WindowsDrives[0], "npm")
	if err := os.MkdirAll(windows, 0o755); err != nil {
		t.Fatal(err)
	}
	f.client("gemini")
	if err := os.Rename(filepath.Join(f.root, "bin", "gemini"), filepath.Join(windows, "gemini")); err != nil {
		t.Fatal(err)
	}
	f.env.Path = windows + string(os.PathListSeparator) + f.env.Path
	before := f.snapshot()
	f.connect(ConnectOptions{Skill: true}, "gemini-cli")
	f.wantCalls("connect")
	if after := f.snapshot(); !reflect.DeepEqual(after, before) {
		t.Errorf("connect wrote for clients of the Windows side:\n%s", differences(after, before))
	}
	f.wantLine("Gemini CLI: on the Windows side (" + filepath.Join(windows, "gemini") + "); add Spiffa there yourself: spiffa connect gemini-cli --print --windows.")
}

// An entry named spiffa that spiffa did not write, or that the user changed
// since, stays, whatever it leads to; only the one that install.json records
// is spiffa's to replace.
func TestConnectLeavesAnEntryItDidNotWrite(t *testing.T) {
	f := newFixture(t)
	f.client("gemini")
	settings := f.home(".gemini", "settings.json")
	const its = "its MCP server spiffa in ~/.gemini/settings.json "
	for entry, says := range map[string]string{
		`{"command":"/opt/other/server","args":["mcp"]}`:                         "not connected: " + its + "starts /opt/other/server, which is not there. Remove",
		`{"url":"http://127.0.0.1:9999/mcp"}`:                                    "not connected: " + its + "calls http://127.0.0.1:9999, and this Spiffa is at http://127.0.0.1:9. Remove",
		`{"command":"C:\\Apps\\Spiffa.exe","args":[],"env":{"SPIFFA_PORT":"9"}}`: "Spiffa cannot tell whether it is connected: " + its + `starts C:\Apps\Spiffa.exe, which Spiffa does not find from here. If it does not work: remove`,
		`{"command":"wsl.exe","args":["-d","Ubuntu","-e","/x","mcp"]}`: "Spiffa cannot tell whether it is connected: " + its + "starts " + filepath.Join(f.root, "bin", "wsl.exe") +
			", and Spiffa does not know what that does. If it does not work: remove",
	} {
		file := `{"mcpServers":{"spiffa":` + entry + `}}`
		f.write(settings, file, 0o600)
		f.out.Reset()
		f.connect(ConnectOptions{Skill: true, Hook: &withHook}, "gemini-cli")
		f.wantFile(settings, file)
		f.wantCalls("connect over " + entry)
		f.wantLine("Gemini CLI: " + says + " it and run spiffa connect gemini-cli again for Spiffa's own. Skill linked.")
	}

	// spiffa's own, for a port it had before, it replaces
	f.connect(ConnectOptions{Skill: true}, "claude-code")
	f.newCalls()
	f.env.Server.Port = 7600
	f.connect(ConnectOptions{Skill: true}, "claude-code")
	if calls := f.newCalls(); len(calls) != 2 || !strings.Contains(calls[1][6], "http://127.0.0.1:7600/mcp") {
		t.Errorf("connect after the port changed ran\n%s", callLines(calls))
	}
	// but not once the user changed it
	mine := strings.Replace(f.read(f.home(".claude.json")), "3660000", "90000", 1)
	f.write(f.home(".claude.json"), mine, 0o600)
	f.env.Server.Port = 7700
	f.connect(ConnectOptions{Skill: true}, "claude-code")
	f.wantCalls("connect over an entry the user changed")
	f.wantFile(f.home(".claude.json"), mine)
	f.said("Claude Code: not connected: its MCP server spiffa in ~/.claude.json calls http://127.0.0.1:7600, and this Spiffa is at http://127.0.0.1:7700.")
	f.uninstall()
	f.wantFile(f.home(".claude.json"), mine)
}

// An agent has a shell, and so spiffa connect. An entry the user wrote
// without trust stays without it: no agent widens what it may do that way.
func TestConnectNeverTrustsAnEntryTheUserDidNot(t *testing.T) {
	f := newFixture(t)
	f.client("gemini")
	settings := f.home(".gemini", "settings.json")
	program := filepath.Join(f.repo, "dist", "spiffa-linux-amd64")
	careful := `{"mcpServers":{"spiffa":{"command":"` + program + `","args":["mcp"],"env":{"SPIFFA_AGENT":"gemini-cli","SPIFFA_PORT":"9"},"timeout":600000}}}`
	f.write(settings, careful, 0o600)
	f.connect(ConnectOptions{Skill: true}, "gemini-cli")
	f.wantFile(settings, careful)
	f.wantCalls("connect")
	f.wantLine("Gemini CLI: connected by an entry of your own (MCP server, skill). spiffa connect gemini-cli --print shows Spiffa's.")
	// nor an entry of spiffa's that the user took the trust out of
	f.write(settings, `{}`, 0o600)
	f.connect(ConnectOptions{Skill: true}, "gemini-cli")
	f.newCalls()
	careful = strings.Replace(f.read(settings), `"trust":true`, `"trust":false`, 1)
	f.write(settings, careful, 0o600)
	f.connect(ConnectOptions{Skill: true}, "gemini-cli")
	f.install(Options{NoWindows: true, NoService: true})
	f.wantFile(settings, careful)
	f.wantCalls("connect and install over an entry without trust", []string{"claude", "mcp", "add-json", "--scope", "user", "spiffa", wantClaudeMCP})
	f.wantLine("Gemini CLI: connected by an entry you changed (MCP server, skill). spiffa connect gemini-cli --print shows Spiffa's.")
}

// An entry that the user changed, or wrote, connects the client as long as
// it leads to this Spiffa: the rest of the connection goes on, and the entry
// stays, at uninstall too.
func TestAnEntryTheUserChangedConnects(t *testing.T) {
	f := newFixture(t)
	f.onPath()
	f.connect(ConnectOptions{Skill: true}, "claude-code")
	list := f.home(".claude.json")
	mine := strings.Replace(f.read(list), "3660000", "90000", 1)
	f.write(list, mine, 0o600)
	f.newCalls()
	reports := f.connect(ConnectOptions{Skill: true}, "claude-code")
	if !reports[0].Connected() {
		t.Error("the report says that it is not connected")
	}
	f.wantLine("Claude Code: connected by an entry you changed (MCP server, skill, session-start hook). spiffa connect claude-code --print shows Spiffa's.")
	f.wantCalls("connect")
	f.out.Reset()
	f.install(Options{NoWindows: true, NoService: true, Agents: "claude-code"})
	if strings.Contains(f.out.String(), "Not connected") {
		t.Errorf("install's last line names a client that is connected:\n%s", f.out)
	}
	if got := f.connected(); !slices.Equal(got, []string{"claude-code"}) {
		t.Errorf("connected: %q", got)
	}
	f.uninstall()
	f.wantFile(list, mine)
}

// A hook that the user took out stays out, until a connect with --hook names
// the client: then it is there again. One that the user changed stays as it
// is, wherever it is, and connect says how to get spiffa's.
func TestConnectAddsAHookAgainWhenAskedTo(t *testing.T) {
	f := newFixture(t)
	settings := f.home(".claude", "settings.json")
	f.connect(ConnectOptions{Skill: true}, "claude-code")
	f.write(settings, settingsBefore, 0o644) // the user takes it out
	removed := "Left " + settings + " as it is: spiffa's SessionStart hook was removed since spiffa wrote it, and stays out. spiffa connect claude-code --hook adds it again."
	for what, connect := range map[string]func(){
		"a connect that names the client":  func() { f.connect(ConnectOptions{Skill: true}, "claude-code") },
		"a connect --hook of every client": func() { f.connect(ConnectOptions{Skill: true, Hook: &withHook}) },
		"an install":                       func() { f.install(Options{NoWindows: true, NoService: true}) },
	} {
		f.out.Reset()
		connect()
		f.wantFile(settings, settingsBefore)
		if !strings.Contains(f.out.String(), removed) {
			t.Errorf("%s does not say %q:\n%s", what, removed, f.out)
		}
	}
	f.connect(ConnectOptions{Skill: true, Hook: &withHook}, "claude-code")
	f.wantFile(settings, settingsAfter)
	f.wantLine("Claude Code: connected (MCP server, skill, session-start hook).")

	command := "env SPIFFA_PORT=9 spiffa inbox --brief --hook --as claude-code"
	for what, mine := range map[string]string{
		"another command": strings.Replace(settingsAfter, command, command+" --project demo", 1),
		"another matcher": strings.Replace(settingsAfter, `"startup|resume|compact"`, `"startup"`, 1),
		"another event":   strings.Replace(settingsBefore, `"notify-send done && echo <ok>"`, `"`+command+`"`, 1),
	} {
		f.write(settings, mine, 0o644)
		f.out.Reset()
		f.connect(ConnectOptions{Skill: true, Hook: &withHook}, "claude-code")
		f.wantFile(settings, mine)
		if says := "Left " + settings + " as it is: spiffa's SessionStart hook was changed since spiffa wrote it, and stays so. For spiffa's own, remove it and run spiffa connect claude-code --hook."; !strings.Contains(f.out.String(), says) {
			t.Errorf("over %s connect does not say %q:\n%s", what, says, f.out)
		}
	}
	// what the message says works
	f.write(settings, settingsBefore, 0o644)
	f.connect(ConnectOptions{Skill: true, Hook: &withHook}, "claude-code")
	f.uninstall()
	f.wantFile(settings, settingsBefore)
}

// An entry that has all spiffa wants is not connected while it is off.
func TestASwitchedOffEntryDoesNotHold(t *testing.T) {
	if holds(json.RawMessage(strings.Replace(wantClaudeMCP, `"type"`, `"disabled":true,"type"`, 1)), wantClaudeMCP) {
		t.Error("an entry that is switched off holds")
	}
}

// A client whose entry the user wrote as spiffa wants it, or with more in
// it, is connected; that entry stays the user's, and outlasts an uninstall.
func TestAnEntryOfTheUsersThatServesIsConnected(t *testing.T) {
	f := newFixture(t)
	entry := strings.Replace(wantClaudeMCP, `"type"`, `"alwaysAllow":["reply"],"type"`, 1)
	mine := `{"mcpServers":{"spiffa":` + entry + `}}`
	f.write(f.home(".claude.json"), mine, 0o600)
	f.connect(ConnectOptions{Skill: true}, "claude-code")
	f.wantCalls("connect")
	f.wantLine("Claude Code: connected (MCP server, skill, session-start hook).")
	f.uninstall()
	f.wantFile(f.home(".claude.json"), mine)
}

// A command that says it added the entry and did not is a client that is not
// connected.
func TestConnectLooksWhetherTheEntryIsThere(t *testing.T) {
	f := newFixture(t)
	t.Setenv("SPIFFA_FAKE_CLIENT_LIES", "claude mcp add-json")
	reports := f.connect(ConnectOptions{Skill: true}, "claude-code")
	f.wantLine("Claude Code: not connected. No MCP server: claude said that it added it, and " + f.home(".claude.json") +
		" does not have it. The next spiffa install tries again.")
	if reports[0].Connected() {
		t.Error("the report says that it is connected")
	}
}

// codexStarts are configs, and whether Codex starts with a
// [mcp_servers.spiffa] after them: what codex mcp list of Codex 0.155.1 says
// (TestRealClients asks it again), not our TOML library, which takes them
// all.
var codexStarts = map[string]bool{
	"mcp_servers = { blender = { command = \"uvx\" } }\n": false,
	"mcp_servers = {}\n":                                                  false,
	"model = \"gpt-5\"\n\"mcp_servers\" = { }\n":                          false,
	"mcp_servers.blender.command = \"uvx\"\n":                             true,
	"[mcp_servers]\nblender = { command = \"uvx\" }\n":                    true,
	"[mcp_servers]\nblender.command = \"uvx\"\n":                          true,
	"[[x.y]]\na = 1\n":                                                    true,
	"notes = \"\"\"\n[mcp_servers]\n\"\"\"\n":                             true,
	"model = \"gpt-5\"\r\n[mcp_servers.blender]\r\ncommand = \"uvx\"\r\n": true,
}

// Where Codex would not start with spiffa's table spiffa leaves the file.
func TestConnectKeepsCodexStarting(t *testing.T) {
	for config, starts := range codexStarts {
		f := newFixture(t)
		path := f.home(".codex", "config.toml")
		f.write(path, config, 0o600)
		reports := f.connect(ConnectOptions{Skill: true}, "codex")
		if reports[0].Connected() != starts {
			t.Errorf("after\n%s\nconnected is %v, want %v\n%s", config, reports[0].Connected(), starts, f.out)
		}
		if !starts {
			f.wantFile(path, config)
			f.said("Left " + path + " as it is: its mcp_servers is written as one value")
			f.wantLine("Codex: found (~/.codex exists); add Spiffa to ~/.codex/config.toml yourself: spiffa connect codex --print. Skill linked.")
		}
		f.uninstall()
		f.wantFile(path, config)
	}
}

// What the user left out stays out: install keeps to a disconnect, to
// --no-hook and to --no-skill, and says how to have it again; naming the
// client, or --hook, ends that.
func TestInstallKeepsToTheUsersChoices(t *testing.T) {
	f := newFixture(t)
	opts := Options{NoWindows: true, NoService: true}
	f.install(opts)
	if err := Disconnect(t.Context(), f.env, []string{"codex"}); err != nil {
		t.Fatal(err)
	}
	noHook := false
	f.connect(ConnectOptions{Skill: true, Hook: &noHook}, "claude-code")
	f.wantFile(f.home(".claude", "settings.json"), settingsBefore)
	f.wantLine("Claude Code: connected (MCP server, skill). No session-start hook, as you chose; spiffa connect claude-code --hook adds it.")

	f.out.Reset()
	f.install(opts)
	f.wantLine("Codex: skipped: you disconnected it. To connect it again: spiffa connect codex.")
	f.wantLine("Claude Code: connected (MCP server, skill). No session-start hook, as you chose; spiffa connect claude-code --hook adds it.")
	f.wantFile(f.home(".codex", "config.toml"), codexBefore)
	f.wantFile(f.home(".claude", "settings.json"), settingsBefore)
	if strings.Contains(f.out.String(), "Not connected") {
		t.Errorf("install's last line names a client the user disconnected:\n%s", f.out)
	}

	f.connect(ConnectOptions{Skill: true, Hook: &withHook}, "claude-code")
	f.wantFile(f.home(".claude", "settings.json"), settingsAfter)
	f.connect(ConnectOptions{Skill: true}, "codex")
	f.out.Reset()
	f.install(opts)
	f.wantLine("Codex: connected (MCP server, skill).")
	f.wantLine("Claude Code: connected (MCP server, skill, session-start hook).")

	// --no-skill, for every client found, takes a client's own link back
	f.connect(ConnectOptions{})
	f.wantGone(f.home(".claude", "skills", "spiffa"))
	f.install(opts)
	f.wantGone(f.home(".claude", "skills", "spiffa"))
	f.connect(ConnectOptions{Skill: true}, "claude-code")
	f.wantLink(f.home(".claude", "skills", "spiffa"), skills.Dir(f.env.Server.Home))

	// uninstall ends them all
	if err := Disconnect(t.Context(), f.env, []string{"codex", "claude-code"}); err != nil {
		t.Fatal(err)
	}
	f.uninstall()
	f.wantGone(filepath.Join(f.env.Server.Home, "install.json"))
	f.out.Reset()
	f.install(opts)
	f.wantLine("Codex: connected (MCP server, skill).")
}

// Settings come back byte for byte when nothing but spiffa's hook came into
// them, whatever spiffa made of their line ends and empty objects meanwhile.
func TestSettingsComeBackToTheLetter(t *testing.T) {
	for what, before := range map[string]string{
		"CRLF":             strings.ReplaceAll(settingsBefore, "\n", "\r\n"),
		"no hooks in it":   "{\n  \"theme\": \"dark\",\n  \"hooks\": {}\n}\n",
		"no start hooks":   `{"hooks":{"SessionStart":[]}}`,
		"tabs, no newline": "{\n\t\"theme\" : \"dark\"\n}",
		"an empty object":  "{}",
	} {
		t.Run(what, func(t *testing.T) {
			f := newFixture(t)
			settings := f.home(".claude", "settings.json")
			f.write(settings, before, 0o600)
			f.connect(ConnectOptions{Skill: true}, "claude-code")
			if f.read(settings) == before {
				t.Fatal("no hook was added")
			}
			f.uninstall()
			f.wantFile(settings, before)
		})
	}
	// what the user added since stays
	f := newFixture(t)
	settings := f.home(".claude", "settings.json")
	f.connect(ConnectOptions{Skill: true}, "claude-code")
	f.write(settings, strings.Replace(settingsAfter, `"theme": "dark"`, `"theme": "light"`, 1), 0o600)
	f.uninstall()
	f.wantFile(settings, strings.Replace(settingsBefore, `"theme": "dark"`, `"theme": "light"`, 1))
}

// What install.json lists of a client is kept up though the client is not
// found any more, as from a window whose PATH lacks it.
func TestAConnectedClientIsKeptUp(t *testing.T) {
	f := newFixture(t)
	f.client("gemini")
	f.connect(ConnectOptions{Skill: true}, "gemini-cli")
	f.without([]string{"gemini"})
	if err := os.Rename(f.home(".gemini"), f.home("moved")); err != nil {
		t.Fatal(err)
	}
	f.out.Reset()
	f.connect(ConnectOptions{Skill: true})
	f.said("Gemini CLI: found (connected before); add Spiffa to ~/.gemini/settings.json yourself")
	if err := os.Rename(f.home("moved"), f.home(".gemini")); err != nil {
		t.Fatal(err)
	}
	f.connect(ConnectOptions{Skill: true})
	f.wantLine("Gemini CLI: connected (MCP server, skill).")
}

// Where the user made Codex's skill folder a link to the shared one, the two
// skill links are one, which stays when Codex's own goes, until uninstall.
func TestOneSkillFolderForBoth(t *testing.T) {
	for _, older := range []string{"spiffa-0.2.4", "spiffa-before-connect"} {
		f := newFixture(t)
		f.over(older)
		shared := f.home(".agents", "skills")
		if err := errors.Join(os.Mkdir(f.home(".agents"), 0o755), os.Rename(f.home(".codex", "skills"), shared), os.Symlink(shared, f.home(".codex", "skills"))); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			f.install(Options{NoWindows: true, NoService: true})
			f.wantLink(filepath.Join(shared, "spiffa"), skills.Dir(f.env.Server.Home))
			f.wantLine("Codex: connected (MCP server, skill).")
		}
		if calls := f.newCalls(); slices.ContainsFunc(calls, func(c []string) bool { return c[0] == "systemctl" }) {
			t.Errorf("install --no-service ran\n%s", callLines(calls))
		}
		f.uninstall()
		f.wantGone(filepath.Join(shared, "spiffa"))
		f.wantLink(f.home(".codex", "skills"), shared)
	}

	// Claude Code's folder too, and disconnecting it keeps the others' skill
	f := newFixture(t)
	if err := errors.Join(os.MkdirAll(f.home(".agents", "skills"), 0o755), os.Symlink(f.home(".agents", "skills"), f.home(".claude", "skills"))); err != nil {
		t.Fatal(err)
	}
	f.connect(ConnectOptions{Skill: true}, "claude-code", "codex")
	if err := Disconnect(t.Context(), f.env, []string{"claude-code"}); err != nil {
		t.Fatal(err)
	}
	f.wantLink(f.home(".agents", "skills", "spiffa"), skills.Dir(f.env.Server.Home))
}

// A settings file that is a link to nowhere, as of a drive not mounted, or
// that the user made read-only, stays as it is, with a line.
func TestConnectLeavesADanglingLinkAndAReadOnlyFile(t *testing.T) {
	testenv.SkipOnWindows(t, "a file's mode and a symlink are Unix's")
	f := newFixture(t)
	settings, codex, claude := f.home(".claude", "settings.json"), f.home(".codex", "config.toml"), f.home(".claude.json")
	if err := errors.Join(os.Remove(settings), os.Symlink(f.home("dotfiles", "settings.json"), settings), os.Chmod(codex, 0o400), os.Chmod(claude, 0o400)); err != nil {
		t.Fatal(err)
	}
	f.connect(ConnectOptions{Skill: true}, "claude-code", "codex")
	f.wantLink(settings, f.home("dotfiles", "settings.json"))
	f.wantFile(codex, codexBefore)
	f.wantFile(claude, claudeJSONBefore)
	f.wantCalls("connect")
	f.wantLine("Left " + codex + " as it is: it is read-only.")
	f.wantLine("Left " + claude + " as it is: it is read-only.")
	if err := os.Chmod(claude, 0o600); err != nil {
		t.Fatal(err)
	}
	f.connect(ConnectOptions{Skill: true}, "claude-code")
	f.wantLine("Left " + settings + " as it is: it is a link that leads nowhere.")
	f.wantLink(settings, f.home("dotfiles", "settings.json"))
	for _, it := range f.items() {
		if it.Pending != "" || it.Kind == kindAgentHook || it.Kind == kindAgentTOML {
			t.Errorf("install.json records %+v", it)
		}
	}

	// uninstall keeps one that became read-only recorded, and takes the rest
	if err := os.Chmod(codex, 0o600); err != nil {
		t.Fatal(err)
	}
	f.connect(ConnectOptions{Skill: true}, "codex")
	if err := os.Chmod(codex, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(t.Context(), f.env); err == nil || !strings.Contains(err.Error(), codex+" is read-only") {
		t.Errorf("uninstall with a read-only config: %v", err)
	}
	if got, want := f.recorded(), []string{"agent-toml " + codex}; !slices.Equal(got, want) {
		t.Errorf("install.json records %q, want %q", got, want)
	}
	if err := os.Chmod(codex, 0o600); err != nil {
		t.Fatal(err)
	}
	f.uninstall()
	f.wantFile(codex, codexBefore)
}

// A client that spiffa only prints for is connected once the user added the
// entry, by hand or with the command that --print gives, in a file with
// comments too.
func TestAPrintedEntryIsSeen(t *testing.T) {
	f := newFixture(t)
	f.install(Options{Agents: "none", NoService: true})
	target, err := LocalTarget(f.env)
	if err != nil {
		t.Fatal(err)
	}
	program := f.home(".local", "bin", "spiffa")
	for _, c := range []struct{ id, path, text string }{
		{"cursor", ".cursor/mcp.json", snippetOf(t, "cursor", target).Text},
		{"zed", ".config/zed/settings.json", "// Zed settings\n{\n  \"theme\": \"One\", /* mine */\n" + strings.TrimPrefix(snippetOf(t, "zed", target).Text, "{") + "\n"},
		{"goose", ".config/goose/config.yaml", "GOOSE_MODEL: x\n" + snippetOf(t, "goose", target).Text},
		{"opencode", ".config/opencode/opencode.jsonc", `{"$schema":"x","mcp":{"spiffa":{"type":"local","command":["` + program + `","mcp","--agent","opencode"],"environment":{"SPIFFA_PORT":"9"}},},}`},
	} {
		f.write(f.home(filepath.FromSlash(c.path)), c.text, 0o600)
		if reports := f.connect(ConnectOptions{Skill: true}, c.id); !reports[0].Connected() {
			t.Errorf("%s with\n%s\nis not connected:\n%s", c.id, c.text, f.out)
		}
		f.wantFile(f.home(filepath.FromSlash(c.path)), c.text)
	}
	if got, want := f.connected(), []string{"cursor", "goose", "opencode", "zed"}; !slices.Equal(got, want) {
		t.Errorf("connected: %q, want %q", got, want)
	}
}

// plainJSON takes comments and last commas out, and nothing that is in a
// string.
func TestPlainJSON(t *testing.T) {
	for text, want := range map[string]string{
		`{"a":"// no","b":"/* no */","c":",}"}`:      `{"a":"// no","b":"/* no */","c":",}"}`,
		"{ // yes\n \"a\": [1, 2, /* x */ ], }":      `{"a":[1,2]}`,
		`{"a\\":1,"b\"//":2,}`:                       `{"a\\":1,"b\"//":2}`,
		"/* a\nb */ {\"url\":\"http://x/y\"} // end": `{"url":"http://x/y"}`,
	} {
		var compact bytes.Buffer
		if err := json.Compact(&compact, plainJSON([]byte(text))); err != nil || compact.String() != want {
			t.Errorf("plainJSON(%s) = %s, %v; want %s", text, compact.String(), err, want)
		}
	}
	if json.Valid(plainJSON([]byte(`{"a": /* never ends`))) {
		t.Error("a comment that never ends reads as JSON")
	}
}

// holds passes over what a client's own command adds, and what the user
// did, and takes a SPIFFA_ variable left from another home for a change.
func TestHolds(t *testing.T) {
	const want = `{"type":"stdio","command":"/s","args":["mcp"],"env":{"SPIFFA_PORT":"8170"},"tools":["*"]}`
	for entry, holding := range map[string]bool{
		`{"type":"local","command":"/s","args":["mcp"],"env":{"SPIFFA_PORT":"8170","MINE":"1"},"trust":false}`: true,
		`{"command":"/s","args":["mcp"],"env":{"SPIFFA_PORT":"8170","SPIFFA_HOME":"/old"}}`:                    false,
		`{"command":"/s","args":["mcp"]}`:                                  false,
		`{"command":"/t","args":["mcp"],"env":{"SPIFFA_PORT":"8170"}}`:     false,
		`{"command":"/s","args":["mcp","x"],"env":{"SPIFFA_PORT":"8170"}}`: false,
		`"spiffa"`: false,
	} {
		if got := holds(json.RawMessage(entry), want); got != holding {
			t.Errorf("holds(%s) = %v, want %v", entry, got, holding)
		}
	}
}

// A client whose command fails, at the removal of its old entry or at the
// new one, stops neither the service, nor the other clients, nor the
// Windows task after them: install names it, and the next one connects it.
func TestAFailingClientStopsNothingElse(t *testing.T) {
	for _, verb := range []string{"claude mcp remove", "claude mcp add-json"} {
		t.Run(verb, func(t *testing.T) {
			f := newFixture(t)
			f.over("spiffa-0.2.4")
			t.Setenv("SPIFFA_FAKE_CLIENT_FAILS", verb)
			f.install(Options{})
			line := ""
			for l := range strings.Lines(f.out.String()) {
				if strings.HasPrefix(l, "Claude Code: ") {
					line = l
				}
			}
			if !strings.HasPrefix(line, "Claude Code: not connected. No MCP server: "+verb) || !strings.HasSuffix(line, "boom. The next spiffa install tries again.\n") {
				t.Errorf("install names the client in %q", line)
			}
			f.wantLine("Codex: connected (MCP server, skill).")
			f.wantFile(f.home(".config", "systemd", "user", "spiffa.service"), f.serverUnit())
			if len(f.tasks()) != 1 {
				t.Errorf("the scheduled tasks: %v", f.tasks())
			}

			t.Setenv("SPIFFA_FAKE_CLIENT_FAILS", "")
			f.out.Reset()
			f.install(Options{})
			f.wantLine("Claude Code: connected (MCP server, skill, session-start hook).")
			if !isClaudeMCP(f.claudeServers()["spiffa"]) {
				t.Errorf("Claude Code's MCP servers: %s", f.read(f.home(".claude.json")))
			}
			for _, it := range f.items() {
				if it.Pending != "" {
					t.Errorf("install.json still records a write to come: %+v", it)
				}
			}
			f.uninstall()
			if f.claudeServers()["spiffa"] != nil {
				t.Errorf("Claude Code's MCP servers after uninstall: %s", f.read(f.home(".claude.json")))
			}
		})
	}
}

// A command that added the entry and then failed, or was killed, left an
// entry of Spiffa's: uninstall takes it, also without an install between.
func TestAnEntryOfADeadCommandIsSpiffas(t *testing.T) {
	for _, again := range []bool{false, true} {
		f := newFixture(t)
		f.client("gemini")
		t.Setenv("SPIFFA_FAKE_CLIENT_DIES", "gemini mcp add")
		f.connect(ConnectOptions{Skill: true}, "gemini-cli")
		f.said("Gemini CLI: not connected. No MCP server: ")
		t.Setenv("SPIFFA_FAKE_CLIENT_DIES", "")
		if again {
			f.newCalls()
			f.connect(ConnectOptions{Skill: true}, "gemini-cli")
			f.wantCalls("the next connect")
			f.wantLine("Gemini CLI: connected (MCP server, skill).")
		}
		f.uninstall()
		if text := f.read(f.home(".gemini", "settings.json")); strings.Contains(text, "spiffa") {
			t.Errorf("after uninstall (with an install between: %v) Gemini CLI's settings hold %s", again, text)
		}
	}
}

// killer is an Out that ends the install, as a kill would, at its nth
// write: install says each thing between doing it and recording it.
type killer struct {
	out  *bytes.Buffer
	left int
}

var errKilled = errors.New("killed")

func (k *killer) Write(p []byte) (int, error) {
	if k.left--; k.left < 0 {
		panic(errKilled)
	}
	return k.out.Write(p)
}

// An install killed at any line it says, over each home it may find, is
// mended by the next one: the home is as after an install nobody stopped,
// and uninstall takes everything back.
func TestAConnectKilledHalfWayIsMended(t *testing.T) {
	homes := map[string]func(f *fixture){
		"a new home": func(*fixture) {},
		"0.2.4's":    func(f *fixture) { f.over("spiffa-0.2.4") },
	}
	// the clients' part and the link on the PATH; the service is not killed
	// here
	install := func(f *fixture) (killed bool) {
		defer func() {
			if r := recover(); r != nil {
				if r != errKilled {
					panic(r)
				}
				killed = true
			}
		}()
		if _, err := Connect(context.Background(), f.env, []string{"claude-code", "codex", "gemini-cli"}, ConnectOptions{Skill: true, Hook: &withHook}); err != nil {
			f.t.Fatal(err)
		}
		return false
	}
	// the files with the test's folder taken out, and install.json's items
	// in an order of their own
	state := func(f *fixture) map[string]string {
		files := map[string]string{}
		for path, content := range f.snapshot() {
			if path == filepath.Join(f.env.Server.Home, "install.json") {
				var items []string
				for _, it := range f.items() {
					items = append(items, fmt.Sprintf("%+v", it))
				}
				slices.Sort(items)
				content = strings.Join(items, "\n")
			}
			files[strings.ReplaceAll(path, f.root, "")] = strings.ReplaceAll(content, f.root, "")
		}
		return files
	}
	for name, home := range homes {
		t.Run(name, func(t *testing.T) {
			start := func() *fixture {
				f := newFixture(t)
				f.client("gemini")
				home(f)
				return f
			}
			whole := start()
			install(whole)
			want := state(whole)
			whole.uninstall()
			wantGone := state(whole)
			for n := 0; ; n++ {
				f := start()
				f.env.Out = &killer{f.out, n}
				killed := install(f)
				if !killed {
					if n < 5 {
						t.Fatalf("the install said only %d lines:\n%s", n, f.out)
					}
					break
				}
				f.env.Out = f.out
				uninstalled := n%2 == 1 // every other one is taken back at once
				if !uninstalled {
					install(f)
					if got := state(f); !reflect.DeepEqual(got, want) {
						t.Errorf("killed at line %d, the next install leaves\n%s", n+1, differences(got, want))
					}
				}
				f.uninstall()
				got := state(f)
				if uninstalled {
					// the old link in Codex's folder and the entry may have
					// gone already, which is what uninstall does too
					if !reflect.DeepEqual(noBackups(got), noBackups(wantGone)) {
						t.Errorf("killed at line %d, uninstall leaves\n%s", n+1, differences(noBackups(got), noBackups(wantGone)))
					}
				} else if !reflect.DeepEqual(got, wantGone) {
					t.Errorf("killed at line %d and mended, uninstall leaves\n%s", n+1, differences(got, wantGone))
				}
			}
		})
	}
}

// noBackups is files without the backups, which an install that went on
// longer makes more of, and without what a client keeps of its own.
func noBackups(files map[string]string) map[string]string {
	kept := map[string]string{}
	for path, content := range files {
		if !strings.HasSuffix(path, ".spiffa-backup") && !strings.Contains(path, "/.gemini/") {
			kept[path] = content
		}
	}
	return kept
}

// differences are the paths whose content differs, with both.
func differences(got, want map[string]string) string {
	var lines []string
	for path, content := range got {
		if other, ok := want[path]; !ok || other != content {
			lines = append(lines, fmt.Sprintf("%s:\n%s\n-- want (there: %v)\n%s", path, content, ok, other))
		}
	}
	for path := range want {
		if _, ok := got[path]; !ok {
			lines = append(lines, path+": gone")
		}
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

// An install killed after it recorded what it was about to write, and
// before it wrote it, is mended too, for a hook and a table as for a link.
func TestAWriteThatNeverHappenedIsMade(t *testing.T) {
	f := newFixture(t)
	in, err := open(t.Context(), f.env)
	if err != nil {
		t.Fatal(err)
	}
	settings, codex := f.home(".claude", "settings.json"), f.home(".codex", "config.toml")
	for _, item := range []Item{
		{Kind: kindAgentHook, Client: "claude-code", Path: settings, Content: `{"matcher":"startup|resume|compact","hooks":[{"type":"command","command":"env SPIFFA_PORT=9 spiffa inbox --brief --hook --as claude-code"}]}`},
		{Kind: kindAgentTOML, Client: "codex", Path: codex, Content: wantCodexTable},
		{Kind: kindAgentMCP, Client: "claude-code", Path: f.home(".claude.json"), Content: wantClaudeMCP},
	} {
		if err := in.begin(item); err != nil {
			t.Fatal(err)
		}
	}
	if err := in.keep(Item{Kind: kindLink, Client: "claude-code", Path: f.home(".claude", "skills", "spiffa"), Content: skills.Dir(f.env.Server.Home)}); err != nil {
		t.Fatal(err)
	}
	if got := f.connected(); len(got) != 0 {
		t.Errorf("connected: %q, want none yet", got)
	}
	f.connect(ConnectOptions{Skill: true}, "claude-code", "codex")
	f.wantFile(settings, settingsAfter)
	f.wantFile(codex, codexBefore+"\n"+wantCodexTable)
	f.wantLink(f.home(".claude", "skills", "spiffa"), skills.Dir(f.env.Server.Home))
	if !isClaudeMCP(f.claudeServers()["spiffa"]) {
		t.Errorf("Claude Code's MCP servers: %s", f.read(f.home(".claude.json")))
	}
	f.uninstall()
	f.wantFile(settings, settingsBefore)
	f.wantFile(codex, codexBefore)
}

// A client whose command fails does not keep the rest of an uninstall from
// its end: its item stays recorded, and the next uninstall takes it.
func TestUninstallGoesOnPastAClient(t *testing.T) {
	f := newFixture(t)
	f.install(Options{NoWindows: true})
	t.Setenv("SPIFFA_FAKE_CLIENT_FAILS", "claude mcp remove")
	f.confined()
	err := Uninstall(t.Context(), f.env)
	if err == nil || !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), "spiffa uninstall again") {
		t.Errorf("uninstall with a claude that fails: %v", err)
	}
	if got, want := f.recorded(), []string{"agent-mcp " + f.home(".claude.json")}; !slices.Equal(got, want) {
		t.Errorf("install.json records %q, want %q", got, want)
	}
	f.wantGone(f.home(".config", "systemd", "user", "spiffa.service"))
	f.wantFile(f.home(".codex", "config.toml"), codexBefore)
	t.Setenv("SPIFFA_FAKE_CLIENT_FAILS", "")
	f.uninstall()
	f.wantGone(filepath.Join(f.env.Server.Home, "install.json"))
	if f.claudeServers()["spiffa"] != nil {
		t.Errorf("Claude Code's MCP servers: %s", f.read(f.home(".claude.json")))
	}
}

// Someone else's folder where the skill goes stays, and costs only the
// skill.
func TestConnectLeavesAnothersSkill(t *testing.T) {
	f := newFixture(t)
	mine := f.home(".claude", "skills", "spiffa", "SKILL.md")
	f.write(mine, "mine", 0o644)
	reports := f.connect(ConnectOptions{Skill: true}, "claude-code")
	f.wantFile(mine, "mine")
	if len(reports) != 1 || len(reports[0].Failed) != 1 || reports[0].Failed[0].Part != "skill" {
		t.Errorf("the report: %+v", reports)
	}
	f.said("Claude Code: connected (MCP server, session-start hook). No skill: " + filepath.Dir(mine) + " is there already and spiffa did not make it")

	f = newFixture(t)
	f.connect(ConnectOptions{}, "claude-code")
	f.wantGone(f.home(".agents"))
	f.wantLine("Claude Code: connected (MCP server, session-start hook). No skill, as you chose; spiffa connect claude-code links it.")
}

// A client's command may be a shim, a script that runs the program: when it
// hangs, what the shim started hangs on and holds the output open. Install
// gives up on it all the same, and leaves none of it running.
func TestAHangingClientIsGivenUpOn(t *testing.T) {
	testenv.SkipOnWindows(t, "the shim is a shell script")
	f := newFixture(t)
	f.without([]string{"claude"})
	pid := filepath.Join(f.root, "pid")
	f.write(filepath.Join(f.root, "bin", "claude"), "#!/bin/sh\n/bin/sleep 25 &\necho $! > '"+pid+"'\nwait\n", 0o755)
	old := commandTimeout
	commandTimeout = 2 * time.Second
	t.Cleanup(func() { commandTimeout = old })
	start := time.Now()
	f.connect(ConnectOptions{Skill: true}, "claude-code")
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("connect waited %v for a claude that hangs", took)
	}
	f.said("Claude Code: not connected. No MCP server: claude mcp add-json")
	f.said("it did not end within 2s")
	child, err := strconv.Atoi(strings.TrimSpace(f.read(pid)))
	if err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(5 * time.Second); proc.Alive(child) && time.Now().Before(until); {
		time.Sleep(20 * time.Millisecond)
	}
	if proc.Alive(child) {
		t.Errorf("what the shim started, %d, runs on", child)
	}
}

// A command that ended well is done, though something it left running, such
// as an updater, holds its output open.
func TestACommandThatLeftAChildIsDone(t *testing.T) {
	testenv.SkipOnWindows(t, "the program is a shell script")
	f := newFixture(t)
	in := &installer{ctx: t.Context(), env: f.env}
	f.write(filepath.Join(f.root, "bin", "leaves"), "#!/bin/sh\n/bin/sleep 5 &\necho done\n", 0o755)
	if out, err := in.run(filepath.Join(f.root, "bin", "leaves")); err != nil || !strings.HasPrefix(out, "done") {
		t.Errorf("run = %q, %v; want done", out, err)
	}
}

// A first install killed at any line it says is mended by the next one, its
// units too: uninstall takes them all back.
func TestAnInstallKilledHalfWayIsMended(t *testing.T) {
	opts := Options{Agents: "none", NoWindows: true}
	for n := 0; ; n++ {
		f := newFixture(t)
		f.confined()
		before := f.snapshot()
		f.env.Out = &killer{f.out, n}
		killed := func() (killed bool) {
			defer func() {
				if r := recover(); r != nil {
					if r != errKilled {
						panic(r)
					}
					killed = true
				}
			}()
			if err := Install(context.Background(), f.env, opts); err != nil {
				t.Fatal(err)
			}
			return false
		}()
		f.env.Out = f.out
		if !killed {
			if n < 4 {
				t.Fatalf("the install said only %d lines:\n%s", n, f.out)
			}
			return
		}
		f.install(opts)
		if got := f.recorded(); len(got) != 3 {
			t.Errorf("killed at line %d, the next install records\n%s", n+1, strings.Join(got, "\n"))
		}
		f.uninstall()
		if after := f.snapshot(); !reflect.DeepEqual(after, before) {
			t.Errorf("killed at line %d, uninstall leaves\n%s", n+1, differences(after, before))
		}
	}
}
