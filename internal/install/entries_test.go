package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/store"
)

// tokens are a token of an agent's in the database of the fixture's Spiffa,
// and one that was revoked.
func (f *fixture) tokens() (good, revoked string) {
	f.t.Helper()
	st, err := store.Open(f.env.Server.Home)
	if err != nil {
		f.t.Fatal(err)
	}
	defer st.Close()
	err = st.Write(f.t.Context(), func(tx *store.Tx) error {
		if err := tx.EnsureAgent("me"); err != nil {
			return err
		}
		if revoked, err = tx.NewToken("me"); err == nil {
			good, err = tx.NewToken("me")
		}
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
	all, err := st.Tokens(f.t.Context())
	if err != nil || len(all) != 2 {
		f.t.Fatalf("tokens: %v, %v", all, err)
	}
	// the newest first
	if err := st.Write(f.t.Context(), func(tx *store.Tx) error { return tx.RevokeToken(all[1].ID) }); err != nil {
		f.t.Fatal(err)
	}
	return good, revoked
}

// What the user's own entry does for a client is told by whether it leads to
// this Spiffa and gets in: then the client is connected. Else its line says
// that it is not, and why, or that Spiffa cannot tell, and what to do. No
// program of the user's runs to find out, and no token is written anywhere.
func TestAnEntryOfTheUsersOwn(t *testing.T) {
	const (
		connected = "connected by an entry of your own"
		not       = "not connected: its MCP server spiffa in "
		unsure    = "Spiffa cannot tell whether it is connected: its MCP server spiffa in "
	)
	f := newFixture(t)
	good, revoked := f.tokens()
	home, root := f.env.Server.Home, f.root
	ran := filepath.Join(root, "ran")
	script := "#!/bin/sh\n: > '" + ran + "'\n"
	f.write(filepath.Join(root, "opt", "spiffa"), script, 0o755)     // another program
	f.write(filepath.Join(root, "text", "spiffa"), "notes\n", 0o644) // a text file
	f.write(filepath.Join(root, "folder", "spiffa", "x"), "", 0o644) // a folder
	f.write(filepath.Join(root, "bin", "helper"), script, 0o755)     // a helper of the user's
	f.onPath()
	here := f.env.Server.Layout.Exe
	in := strings.NewReplacer("<here>", here, "<root>", root, "<home>", home, "<good>", good, "<revoked>", revoked)
	const helper = `{"type":"http","url":"http://127.0.0.1:9/mcp","headersHelper":"LINE"}`
	with := func(line string) string { return strings.Replace(helper, "LINE", line, 1) }

	for _, c := range []struct{ entry, line, why string }{
		// by the address, with spiffa's own helper or a token of this Spiffa's
		{with("env SPIFFA_PORT=9 spiffa token --headers-json --agent claude-code"), connected, ""},
		{with("SPIFFA_PORT=9 '<here>' token --agent me --headers-json"), connected, ""},
		{with("env SPIFFA_HOME='<home>' SPIFFA_PORT=9 <here> token --headers-json --agent me"), connected, ""},
		{`{"type":"http","url":"http://localhost:9/mcp","headers":{"authorization":"Bearer <good>"}}`, connected, ""},
		{`{"type":"streamable-http","url":"http://127.0.0.1:9/mcp","headers":{"Authorization":"Bearer <good>"}}`, connected, ""},

		{`{"type":"http","url":"http://127.0.0.1:9/mcp"}`, not, "sends no token"},
		{`{"type":"http","url":"http://127.0.0.1:9/mcp","headers":{}}`, not, "sends no token"},
		{`{"type":"http","url":"http://127.0.0.1:9/mcp","headers":{"X-Mine":"1"}}`, not, "sends no token"},
		{`{"type":"http","url":"http://127.0.0.1:9/mcp","headers":{"Authorization":"<good>"}}`, not, "has an Authorization header that is no bearer token"},
		{`{"type":"http","url":"http://127.0.0.1:9/mcp","headers":{"Authorization":"Bearer wrong"}}`, not, "has a token that is not one of this Spiffa's"},
		{`{"type":"http","url":"http://127.0.0.1:9/mcp","headers":{"Authorization":"Bearer <revoked>"}}`, not, "has a token that is not one of this Spiffa's"},
		{with("env SPIFFA_PORT=9 SPIFFA_HOME=/other spiffa token --headers-json --agent me"), not, "has a headers helper that is for the Spiffa of /other"},
		{with("env SPIFFA_PORT=9 /gone/spiffa token --headers-json --agent me"), not, "has a headers helper that starts /gone/spiffa, which is not there"},
		{with("env SPIFFA_PORT=9 spiffa token --headers-json --agent Me"), not, "has a headers helper that has an agent name that Spiffa does not take"},
		{`{"url":"http://127.0.0.1:9/mcp","headers":{"Authorization":"Bearer <good>"}}`, not, `has no type, and Claude Code takes an address only with "type": "http"`},
		{`{"type":"sse","url":"http://127.0.0.1:9/mcp","headers":{"Authorization":"Bearer <good>"}}`, not, "has the type sse, and Spiffa speaks http"},
		{`{"type":"http","url":"http://127.0.0.1:7600/key/<good>/mcp?key=<good>","headers":{"Authorization":"Bearer <good>"}}`, not, "calls http://127.0.0.1:7600, and this Spiffa is at http://127.0.0.1:9"},
		{`{"type":"http","url":"http://127.0.0.1:9/sse","headers":{"Authorization":"Bearer <good>"}}`, not, "calls http://127.0.0.1:9, but not its /mcp"},

		{with("helper --for me"), unsure, "has a headers helper that starts " + filepath.Join(root, "bin", "helper") + ", and Spiffa does not know what that does"},
		{with("helper | head -1"), unsure, "has a headers helper that Spiffa cannot read"},
		{with("env SPIFFA_PORT=9 spiffa token --headers-json"), unsure, "has a headers helper that gives spiffa words it does not know here"},
		{`{"type":"http","url":"http://127.0.0.1:9/mcp","headers":{"Authorization":"Bearer ${TOKEN}"}}`, unsure, "has a variable for its token"},

		// by the program
		{`{"command":"<here>","args":["mcp","--agent","me"],"env":{"SPIFFA_PORT":"9"}}`, connected, ""},
		{`{"type":"stdio","command":"spiffa","args":["mcp"],"env":{"SPIFFA_PORT":"9","SPIFFA_AGENT":"me"}}`, connected, ""},
		{`{"command":"spiffa","args":["mcp","--agent","me"],"env":{"SPIFFA_PORT":"9","SPIFFA_HOME":"<home>"}}`, connected, ""},
		{`{"command":"/usr/bin/env","args":["SPIFFA_PORT=9","<here>","mcp","--agent","me"]}`, connected, ""},

		{`{"command":"<here>","args":["mcp"],"env":{"SPIFFA_PORT":"9"}}`, unsure, "names no agent (--agent claude-code), which works only when the client does"},
		{`{"command":"<here>","args":["mcp","--agent","Me!"],"env":{"SPIFFA_PORT":"9"}}`, not, "has an agent name that Spiffa does not take"},
		{`{"command":"<here>","args":["list","mcp","--agent","me"],"env":{"SPIFFA_PORT":"9"}}`, not, "starts spiffa without mcp as its first word"},
		{`{"command":"<here>","args":[],"env":{"SPIFFA_PORT":"9"}}`, not, "starts spiffa without mcp as its first word"},
		{`{"command":"<root>/text/spiffa","args":["mcp","--agent","me"],"env":{"SPIFFA_PORT":"9"}}`, not, "starts <root>/text/spiffa, which is no program"},
		{`{"command":"<root>/folder/spiffa","args":["mcp","--agent","me"],"env":{"SPIFFA_PORT":"9"}}`, not, "starts <root>/folder/spiffa, which is a folder"},
		{`{"command":"/gone/spiffa","args":["mcp","--agent","me"],"env":{"SPIFFA_PORT":"9"}}`, not, "starts /gone/spiffa, which is not there"},
		{`{"command":"<here>","args":["mcp","--agent","me"],"env":{"SPIFFA_PORT":"7600"}}`, not, "is for a Spiffa at port 7600"},
		{`{"command":"<here>","args":["mcp","--agent","me"],"env":{"SPIFFA_PORT":"9","SPIFFA_HOME":"/other"}}`, not, "is for the Spiffa of /other"},
		{`{"command":"<here>","args":["mcp","--agent","me"],"env":{"SPIFFA_PORT":"9"},"disabled":true}`, not, "is switched off"},

		{`{"command":"<root>/opt/spiffa","args":["mcp","--agent","me"],"env":{"SPIFFA_PORT":"9"}}`, unsure, "starts <root>/opt/spiffa, and Spiffa does not know what that does"},
		{`{"command":"npx","args":["bridge","http://127.0.0.1:9/mcp","<good>"]}`, unsure, "starts npx, which Spiffa does not find from here"},
		{`{"command":"C:\\Apps\\Spiffa.exe","args":["mcp","--agent","me"],"env":{"SPIFFA_PORT":"9"}}`, unsure, `starts C:\Apps\Spiffa.exe, which Spiffa does not find from here`},
		{`{"command":"${BIN}/spiffa","args":["mcp","--agent","me"],"env":{"SPIFFA_PORT":"9"}}`, unsure, "has a variable in its program's path"},
		{`{"command":"<here>","args":["mcp","--agent","me","--more"],"env":{"SPIFFA_PORT":"9"}}`, unsure, "gives spiffa words it does not know here"},
		{`{"command":"<here>","args":["mcp","--agent","me"],"env":{"SPIFFA_PORT":"$PORT"}}`, unsure, "has a variable for its SPIFFA_PORT"},
		{`{}`, not, "has neither an address nor a program"},
	} {
		entry, why := in.Replace(c.entry), in.Replace(c.why)
		file := `{"mcpServers":{"spiffa":` + entry + `}}`
		f.write(f.home(".claude.json"), file, 0o600)
		f.out.Reset()
		reports := f.connect(ConnectOptions{Skill: true}, "claude-code")
		f.wantFile(f.home(".claude.json"), file)
		line := reports[0].Line()
		want := "Claude Code: " + c.line
		if c.line != connected {
			want += "~/.claude.json " + why + "."
		}
		if !strings.HasPrefix(line, want) && !strings.HasPrefix(line, strings.TrimSuffix(want, ".")+" (") || reports[0].Connected() != (c.line == connected) {
			t.Errorf("%s\n%s\nwant it to begin\n%s", entry, line, want)
		}
		if c.line != connected && !strings.Contains(line, "emove it and run spiffa connect claude-code again for Spiffa's own.") {
			t.Errorf("%s\n%s\ndoes not say what to do", entry, line)
		}
		for _, token := range []string{good, revoked, "wrong"} {
			if strings.Contains(f.out.String(), token) {
				t.Errorf("%s\nthe output has its token:\n%s", entry, f.out)
			}
		}
	}
	f.wantCalls("connect over the user's entries")
	if _, err := os.Stat(ran); err == nil {
		t.Error("connect started a program of the user's")
	}
	for path, content := range f.snapshot() {
		if path != f.home(".claude.json") && (strings.Contains(content, good) || strings.Contains(content, revoked)) {
			t.Errorf("%s has a token", path)
		}
	}
}

// The port that the settings file in Spiffa's home has needs no word in an
// entry. One without the home or the port of this Spiffa may get them from
// the client's own environment: Spiffa cannot tell.
func TestAnEntryWithoutTheHomeOrThePort(t *testing.T) {
	f := newFixture(t)
	f.confined()
	mine := `{"mcpServers":{"spiffa":{"command":"` + f.env.Server.Layout.Exe + `","args":["mcp","--agent","me"],"env":{"SPIFFA_HOME":"` + f.env.Server.Home + `"}}}}`
	line := func() string {
		t.Helper()
		f.write(f.home(".claude.json"), mine, 0o600)
		// the fixture refuses such an entry: here nothing but connect reads it
		reports, err := Connect(t.Context(), f.env, []string{"claude-code"}, ConnectOptions{Skill: true})
		if err != nil {
			t.Fatal(err)
		}
		return reports[0].Line()
	}
	if got, want := line(), "Claude Code: Spiffa cannot tell whether it is connected: its MCP server spiffa in ~/.claude.json lacks SPIFFA_PORT=9. "; !strings.HasPrefix(got, want) {
		t.Errorf("without the port: %q, want it to begin %q", got, want)
	}
	f.write(filepath.Join(f.env.Server.Home, config.SettingsFile), "# mine\nSPIFFA_PORT = 9\n", 0o600)
	if got, want := line(), "Claude Code: connected by an entry of your own ("; !strings.HasPrefix(got, want) {
		t.Errorf("with the port in the settings file: %q, want it to begin %q", got, want)
	}
	mine = strings.Replace(mine, "SPIFFA_HOME", "MINE", 1)
	f.env.Server.Home = filepath.Join(f.root, "elsewhere")
	if got, want := line(), "lacks SPIFFA_HOME="+f.env.Server.Home+". "; !strings.Contains(got, want) {
		t.Errorf("without the home: %q, want %q in it", got, want)
	}
}

// A spiffa of another file is told by what its file says it was built from,
// without running it: another program of that name is not one.
func TestASpiffaIsToldByWhatItWasBuiltFrom(t *testing.T) {
	compiler, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go:", err)
	}
	build := func(module string) string {
		dir := t.TempDir()
		program := filepath.Join(dir, "spiffa")
		for name, text := range map[string]string{"go.mod": "module " + module + "\n", "main.go": "package main\n\nimport \"os\"\n\nfunc main() { _ = os.WriteFile(os.Args[0]+\".ran\", nil, 0o600) }\n"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command(compiler, "build", "-trimpath", "-ldflags", "-s -w", "-o", program, ".")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go build: %v\n%s", err, out)
		}
		return program
	}
	for module, want := range map[string]string{
		"github.com/spiffa/spiffa": "Claude Code: connected by an entry of your own (",
		"example.com/spiffa":       "Claude Code: Spiffa cannot tell whether it is connected: ",
	} {
		program := build(module)
		f := newFixture(t)
		f.write(f.home(".claude.json"), `{"mcpServers":{"spiffa":{"command":"`+program+`","args":["mcp","--agent","me"],"env":{"SPIFFA_PORT":"9"}}}}`, 0o600)
		if got := f.connect(ConnectOptions{Skill: true}, "claude-code")[0].Line(); !strings.HasPrefix(got, want) {
			t.Errorf("a spiffa built from %s: %q, want it to begin %q", module, got, want)
		}
		if _, err := os.Stat(program + ".ran"); err == nil {
			t.Errorf("connect ran the program built from %s", module)
		}
	}
}

// Codex and the clients that spiffa only prints for are told the same way,
// each by the fields it reads.
func TestAnEntryOfTheUsersOwnElsewhere(t *testing.T) {
	f := newFixture(t)
	good, _ := f.tokens()
	codex, cursor, opencode := f.home(".codex", "config.toml"), f.home(".cursor", "mcp.json"), f.home(".config", "opencode", "opencode.json")
	zed := f.home(".config", "zed", "settings.json")
	here := f.env.Server.Layout.Exe
	const again = " Remove it and run spiffa connect codex again for Spiffa's own."
	for _, c := range []struct{ id, file, text, line string }{
		{"codex", codex, "[mcp_servers.spiffa]\nurl = \"http://127.0.0.1:9/mcp\"\nhttp_headers = { Authorization = \"Bearer " + good + "\" }\n",
			"Codex: connected by an entry of your own ("},
		{"codex", codex, "[mcp_servers.spiffa]\nurl = \"http://127.0.0.1:9/mcp\"\n",
			"Codex: not connected: its [mcp_servers.spiffa] in ~/.codex/config.toml sends no token." + again},
		{"codex", codex, "[mcp_servers.spiffa]\nurl = \"http://127.0.0.1:9/mcp\"\nbearer_token_env_var = \"X\"\n",
			"Codex: Spiffa cannot tell whether it is connected: its [mcp_servers.spiffa] in ~/.codex/config.toml gets its token in a way that Spiffa does not know." +
				" If it does not work: remove it and run spiffa connect codex again for Spiffa's own."},
		{"cursor", cursor, `{"mcpServers":{"spiffa":{"url":"http://127.0.0.1:9/mcp","headers":{"Authorization":"Bearer ` + good + `"}}}}`, "Cursor: connected ("},
		{"cursor", cursor, `{"mcpServers":{"spiffa":{"url":"http://127.0.0.1:9/mcp","headers":{"Authorization":"Bearer old"}}}}`,
			"Cursor: not connected: its MCP server spiffa in ~/.cursor/mcp.json has a token that is not one of this Spiffa's. See spiffa connect cursor --print for Spiffa's own."},
		{"opencode", opencode, `{"mcp":{"spiffa":{"type":"local","command":["` + here + `","mcp","--agent","me"],"environment":{"SPIFFA_PORT":"9"}}}}`, "opencode: connected ("},
		{"opencode", opencode, `{"mcp":{"spiffa":{"type":"local","command":["` + here + `","mcp"],"environment":{"SPIFFA_PORT":"9"}}}}`,
			"opencode: Spiffa cannot tell whether it is connected: its MCP server spiffa in ~/.config/opencode/opencode.json names no agent (--agent opencode), which works only when the client does." +
				" If it does not work: see spiffa connect opencode --print for Spiffa's own."},
		// a client that no variable tells
		{"zed", zed, `{"context_servers":{"spiffa":{"command":"` + here + `","args":["mcp"],"env":{"SPIFFA_PORT":"9"}}}}`,
			"Zed: not connected: its MCP server spiffa in ~/.config/zed/settings.json names no agent (--agent zed). See spiffa connect zed --print for Spiffa's own."},
	} {
		f.write(c.file, c.text, 0o600)
		f.out.Reset()
		if got := f.connect(ConnectOptions{Skill: true}, c.id)[0].Line(); !strings.HasPrefix(got, c.line) {
			t.Errorf("%s\n%s\nwant it to begin\n%s", c.text, got, c.line)
		}
		f.wantFile(c.file, c.text)
		if strings.Contains(f.out.String(), good) {
			t.Errorf("the output has the token:\n%s", f.out)
		}
	}
}
