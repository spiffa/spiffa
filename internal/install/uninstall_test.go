package install

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/testenv"
	"github.com/spiffa/spiffa/skills"
)

// An entry that was there before spiffa's first install is someone else's,
// even when it is just what spiffa would write: install leaves it unrecorded,
// and uninstall leaves it.
func TestIdenticalEntriesThatWereThereStay(t *testing.T) {
	f := newFixture(t)
	repo := f.repo
	claudeJSON := `{"mcpServers":{"spiffa":` + wantClaudeMCP + `,"blender":{"type":"stdio","command":"uvx"}}}`
	f.write(f.home(".claude.json"), claudeJSON, 0o600)
	settings := f.home(".claude", "settings.json")
	f.write(settings, settingsAfter, 0o644)
	codex := f.home(".codex", "config.toml")
	f.write(codex, codexBefore+"\n"+wantCodexTable, 0o600)
	serverUnitFile := f.home(".config", "systemd", "user", "spiffa.service")
	f.write(serverUnitFile, f.serverUnit(), 0o644)
	links := map[string]string{
		f.home(".local", "bin", "spiffa"):     filepath.Join(repo, "dist", "spiffa-linux-amd64"),
		f.home(".agents", "skills", "spiffa"): skills.Dir(f.env.Server.Home),
	}
	for path, target := range links {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		testenv.Symlink(t, target, path)
	}
	before := f.snapshot()

	f.install(Options{})
	want := []string{
		"systemd-unit " + f.home(".config", "systemd", "user", "spiffa-tunnel.service"),
		"skill-copy " + skills.Dir(f.env.Server.Home),
		"link " + f.home(".claude", "skills", "spiffa"),
		"windows-task Spiffa WSL",
	}
	if got := f.recorded(); !slices.Equal(got, want) {
		t.Errorf("install.json records\n%s\nwant only what install wrote\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, path := range []string{f.home(".claude.json"), settings, codex, serverUnitFile, f.home(".local", "bin", "spiffa"), f.home(".agents", "skills", "spiffa")} {
		if !strings.Contains(f.out.String(), path) && path != f.home(".claude.json") {
			t.Errorf("install does not say it left %s:\n%s", path, f.out)
		}
	}
	if !strings.Contains(f.out.String(), "Claude Code's MCP server spiffa") {
		t.Errorf("install does not say it left Claude Code's MCP server:\n%s", f.out)
	}
	f.newCalls()

	f.uninstall()
	f.wantCalls("uninstall",
		[]string{"schtasks.exe", "/Query", "/FO", "CSV", "/NH"},
		[]string{"schtasks.exe", "/Delete", "/TN", "Spiffa WSL", "/F"},
		[]string{"systemctl", "--user", "disable", "--now", "spiffa-tunnel.service"},
		[]string{"systemctl", "--user", "daemon-reload"},
	)
	after := f.snapshot()
	for path, content := range before {
		if after[path] != content {
			t.Errorf("uninstall changed %s, which was there before spiffa:\n%s\nwas\n%s", path, after[path], content)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok && !strings.HasSuffix(path, ".spiffa-backup") {
			t.Errorf("uninstall left %s, which install wrote", path)
		}
	}
	f.wantGone(filepath.Join(f.env.Server.Home, "install.json"))
}

// Uninstall gives back each file it changed as it was before spiffa, byte for
// byte around spiffa's part: one that did not end with a newline ends without
// one again.
func TestUninstallRestoresFilesWithoutAFinalNewline(t *testing.T) {
	f := newFixture(t)
	settings, codex := f.home(".claude", "settings.json"), f.home(".codex", "config.toml")
	before := map[string]string{
		settings:        strings.TrimSuffix(settingsBefore, "\n"),
		codex:           strings.TrimSuffix(codexBefore, "\n"),
		f.env.WSLConfig: "[wsl2]\nmemory=8GB",
	}
	for path, content := range before {
		f.write(path, content, 0o600)
	}
	f.install(Options{NoWindows: true, WSLConfig: true})
	f.wantFile(codex, before[codex]+"\n\n"+wantCodexTable)
	f.wantFile(f.env.WSLConfig, "[wsl2]\nmemory=8GB\nvmIdleTimeout=-1\n\n[general]\ninstanceIdleTimeout=-1\n")
	f.uninstall()
	for path, content := range before {
		f.wantFile(path, content)
		f.wantFile(path+".spiffa-backup", content)
	}
}

// A file that install made, and that holds nothing but spiffa's part, goes
// at uninstall; a file that was there empty stays, empty.
func TestUninstallRemovesTheFilesItMade(t *testing.T) {
	f := newFixture(t)
	settings, codex := f.home(".claude", "settings.json"), f.home(".codex", "config.toml")
	for _, path := range []string{settings, codex, f.env.WSLConfig} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	f.install(Options{NoWindows: true, WSLConfig: true})
	f.wantFile(codex, wantCodexTable)
	f.wantFile(f.env.WSLConfig, "[general]\ninstanceIdleTimeout=-1\n\n[wsl2]\nvmIdleTimeout=-1\n")
	f.wantFile(settings, "{\n  \"hooks\": {\n    \"SessionStart\": [\n      {\n        \"matcher\": \"startup|resume|compact\",\n        \"hooks\": [\n          {\n            \"type\": \"command\",\n            \"command\": \"env SPIFFA_PORT=9 spiffa inbox --brief --hook --as claude-code\"\n          }\n        ]\n      }\n    ]\n  }\n}\n")
	f.uninstall()
	for _, path := range []string{settings, codex, f.env.WSLConfig} {
		f.wantGone(path)
		f.wantGone(path + ".spiffa-backup")
	}

	// files that were there, empty, stay so
	f = newFixture(t)
	codex = f.home(".codex", "config.toml")
	for _, path := range []string{codex, f.env.WSLConfig} {
		f.write(path, "", 0o600)
	}
	f.install(Options{NoWindows: true, WSLConfig: true})
	f.wantFile(codex, wantCodexTable)
	f.uninstall()
	for _, path := range []string{codex, f.env.WSLConfig} {
		f.wantFile(path, "")
	}
}

// A .wslconfig with CRLF line ends gets spiffa's lines with CRLF, in its
// sections or as new ones, and comes back byte for byte at uninstall, its
// missing final newline too.
func TestWslconfigWithCRLF(t *testing.T) {
	for _, c := range []struct{ name, before, installed string }{
		{"in its sections",
			"[general]\r\nfoo=1\r\n[wsl2]\r\nmemory=8GB",
			"[general]\r\nfoo=1\r\ninstanceIdleTimeout=-1\r\n[wsl2]\r\nmemory=8GB\r\nvmIdleTimeout=-1\r\n"},
		{"in new sections",
			"# WSL\r\n[experimental]\r\nsparseVhd=true",
			"# WSL\r\n[experimental]\r\nsparseVhd=true\r\n\r\n[general]\r\ninstanceIdleTimeout=-1\r\n\r\n[wsl2]\r\nvmIdleTimeout=-1\r\n"},
		{"with a final newline",
			"[wsl2]\r\nmemory=8GB\r\n",
			"[wsl2]\r\nmemory=8GB\r\nvmIdleTimeout=-1\r\n\r\n[general]\r\ninstanceIdleTimeout=-1\r\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			f.write(f.env.WSLConfig, c.before, 0o777)
			f.install(Options{NoWindows: true, Agents: "none", WSLConfig: true})
			f.wantFile(f.env.WSLConfig, c.installed)
			f.uninstall()
			f.wantFile(f.env.WSLConfig, c.before)
		})
	}
}

// A Windows task that Windows says is not there any more is gone: uninstall
// forgets it and goes on.
func TestUninstallFindsTheTaskGone(t *testing.T) {
	f := newFixture(t)
	f.install(Options{Agents: "none"})
	if err := os.Remove(filepath.Join(f.root, "tasks.json")); err != nil {
		t.Fatal(err)
	}
	f.newCalls()
	f.uninstall()
	f.wantCalls("uninstall",
		[]string{"schtasks.exe", "/Query", "/FO", "CSV", "/NH"},
		[]string{"systemctl", "--user", "disable", "--now", "spiffa.service", "spiffa-tunnel.service"},
		[]string{"systemctl", "--user", "daemon-reload"},
	)
	if !strings.Contains(f.out.String(), `The Windows task "Spiffa WSL" is gone already.`) {
		t.Errorf("uninstall does not say the task is gone:\n%s", f.out)
	}
	f.wantGone(filepath.Join(f.env.Server.Home, "install.json"))
}

// Any other failure to ask Windows for the task, such as "Access is
// denied", does not tell that it is gone: uninstall stops with Windows'
// message, and install.json keeps the task and what was not removed yet.
func TestUninstallKeepsATaskWindowsDoesNotTellOf(t *testing.T) {
	f := newFixture(t)
	f.install(Options{Agents: "none"})
	recorded := f.recorded()
	f.newCalls()
	t.Setenv("SPIFFA_FAKE_QUERY_DENIED", "1")
	f.confined()
	err := Uninstall(context.Background(), f.env)
	if err == nil || !strings.Contains(err.Error(), "Access is denied") || !strings.Contains(err.Error(), `"Spiffa WSL"`) {
		t.Fatalf("uninstall when Windows refuses the query: %v\n%s", err, f.out)
	}
	f.wantCalls("uninstall", []string{"schtasks.exe", "/Query", "/FO", "CSV", "/NH"})
	if got := f.recorded(); !slices.Equal(got, recorded) {
		t.Errorf("install.json records\n%s\nwant still\n%s", strings.Join(got, "\n"), strings.Join(recorded, "\n"))
	}
	if tasks := f.tasks(); len(tasks) != 1 {
		t.Errorf("the scheduled tasks: %v", tasks)
	}

	// once Windows answers, uninstall deletes it
	t.Setenv("SPIFFA_FAKE_QUERY_DENIED", "")
	f.uninstall()
	if tasks := f.tasks(); len(tasks) != 0 {
		t.Errorf("the scheduled tasks: %v", tasks)
	}
}

// What the user changed since install stays at uninstall, which says so: a
// SessionStart entry of spiffa's they edited, Claude Code's MCP server spiffa
// they changed, and a unit file they edited, which is stopped and disabled
// with the other unit but not removed.
func TestUninstallKeepsWhatTheUserChanged(t *testing.T) {
	f := newFixture(t)
	f.install(Options{NoWindows: true})
	settings := f.home(".claude", "settings.json")
	edited := strings.Replace(settingsAfter, `"matcher": "startup|resume|compact"`, `"matcher": "startup|resume"`, 1)
	f.write(settings, edited, 0o644)
	changed := `{"mcpServers":{"spiffa":{"type":"http","url":"http://127.0.0.1:9/mcp","headersHelper":"env SPIFFA_PORT=9 spiffa token --headers-json --agent claude-code","timeout":60000}}}`
	f.write(f.home(".claude.json"), changed, 0o600)
	unit := f.home(".config", "systemd", "user", "spiffa.service")
	mine := f.serverUnit() + "# mine\n"
	f.write(unit, mine, 0o644)
	f.newCalls()

	f.uninstall()
	f.wantFile(settings, edited)
	f.wantFile(f.home(".claude.json"), changed)
	f.wantFile(unit, mine)
	f.wantGone(f.home(".config", "systemd", "user", "spiffa-tunnel.service"))
	f.wantCalls("uninstall",
		[]string{"systemctl", "--user", "disable", "--now", "spiffa.service", "spiffa-tunnel.service"},
		[]string{"systemctl", "--user", "daemon-reload"},
	)
	for _, note := range []string{
		"Kept " + settings + " as it is: it has no SessionStart hook as spiffa added it.",
		"Kept Claude Code's MCP server spiffa in " + f.home(".claude.json") + ": it was changed since spiffa added it.",
		"Kept " + unit + ": it was changed since spiffa wrote it.",
	} {
		if !strings.Contains(f.out.String(), note) {
			t.Errorf("uninstall does not say %q:\n%s", note, f.out)
		}
	}
	f.wantGone(filepath.Join(f.env.Server.Home, "install.json"))
}
