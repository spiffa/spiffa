package install

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/agents"
	"github.com/spiffa/spiffa/internal/proc"
)

// TestRealClients connects the agent clients themselves, in a home of the
// test's: SPIFFA_REAL_CLIENTS names the folders of their programs, and of
// node when theirs need it, as a PATH does. Without it the test is skipped,
// as the clients are not Spiffa's to install. Each client that is there is
// connected twice, read by its own list command, and taken back; the other
// tests' stand-ins are only as good as what this one finds.
func TestRealClients(t *testing.T) {
	programs := os.Getenv("SPIFFA_REAL_CLIENTS")
	if programs == "" {
		t.Skip("SPIFFA_REAL_CLIENTS names no folders with agent clients")
	}
	real := func(t *testing.T, name string) *fixture {
		if _, err := proc.LookPathIn(name, programs); err != nil {
			t.Skipf("no %s in SPIFFA_REAL_CLIENTS", name)
		}
		f := newFixture(t)
		f.env.Path = programs
		t.Setenv("PATH", programs)
		for _, v := range append(agents.MarkerEnv(), agents.PathEnv()...) {
			if v != "XDG_CONFIG_HOME" {
				t.Setenv(v, "")
				os.Unsetenv(v)
			}
		}
		return f
	}
	ask := func(f *fixture, name string, args ...string) (string, error) {
		f.confined()
		program, err := proc.LookPathIn(name, programs)
		if err != nil {
			return "", err
		}
		cmd := exec.Command(program, args...)
		cmd.Dir = f.env.Home
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	connect := func(f *fixture, id string) Report {
		f.t.Helper()
		f.confined()
		reports, err := Connect(f.t.Context(), f.env, []string{id}, ConnectOptions{Skill: true, Hook: &withHook})
		if err != nil || len(reports) != 1 {
			f.t.Fatalf("connect %s: %v\n%s", id, err, f.out)
		}
		return reports[0]
	}

	for _, c := range []struct {
		id, program string
		list        []string
		config      []string
		before      string
	}{
		{"claude-code", "claude", []string{"mcp", "list"}, []string{".claude.json"}, claudeJSONBefore},
		{"codex", "codex", []string{"mcp", "list"}, []string{".codex", "config.toml"}, codexBefore},
		{"gemini-cli", "gemini", nil, []string{".gemini", "settings.json"}, `{"ui":{"theme":"Default"}}`},
		{"copilot", "copilot", []string{"mcp", "list"}, []string{".copilot", "mcp-config.json"}, `{"mcpServers":{"mine":{"type":"local","command":"mine","args":[],"tools":["*"]}}}`},
	} {
		t.Run(c.id, func(t *testing.T) {
			f := real(t, c.program)
			config := f.home(c.config...)
			f.write(config, c.before, 0o600)
			if r := connect(f, c.id); !r.Connected() || len(r.Failed) > 0 {
				t.Fatalf("%s\n%s", r.Line(), f.out)
			}
			if c.list != nil {
				if out, err := ask(f, c.program, c.list...); err != nil || !strings.Contains(out, "spiffa") {
					t.Errorf("%s %s: %v\n%s", c.program, strings.Join(c.list, " "), err, out)
				}
			}
			files := f.snapshot()
			connect(f, c.id)
			for path, content := range f.snapshot() {
				if files[path] != content && (path == config || strings.Contains(path, "settings.json") || strings.Contains(path, "hooks.json")) {
					t.Errorf("the second connect changed %s:\n%s\nwas\n%s", path, content, files[path])
				}
			}
			if err := Uninstall(t.Context(), f.env); err != nil {
				t.Fatalf("uninstall: %v\n%s", err, f.out)
			}
			after := f.read(config)
			if c.id == "codex" {
				if after != c.before {
					t.Errorf("config.toml after uninstall:\n%s", after)
				}
				return
			}
			var got, want map[string]any
			if err := json.Unmarshal([]byte(after), &got); err != nil {
				t.Fatal(err)
			}
			_ = json.Unmarshal([]byte(c.before), &want)
			if strings.Contains(after, "spiffa") {
				t.Errorf("%s after uninstall:\n%s", config, after)
			}
			for key, value := range want {
				if !reflect.DeepEqual(got[key], value) {
					t.Errorf("%s after uninstall has %s as %v, want %v", config, key, got[key], value)
				}
			}
		})
	}

	// what Codex starts with, which codexStarts has as it was
	t.Run("codex's configs", func(t *testing.T) {
		f := real(t, "codex")
		config := f.home(".codex", "config.toml")
		table := f.env.target().codexTable(true)
		for text, starts := range codexStarts {
			f.write(config, text+"\n"+table, 0o600)
			if out, err := ask(f, "codex", "mcp", "list"); (err == nil) != starts {
				t.Errorf("codex starts with the table after\n%s\n%v, want %v\n%s", text, err == nil, starts, out)
			}
			f.write(config, text, 0o600)
			connect(f, "codex")
			if out, err := ask(f, "codex", "mcp", "list"); err != nil {
				t.Errorf("after spiffa connect codex does not start with\n%s\n%v\n%s", f.read(config), err, out)
			}
			if err := Uninstall(t.Context(), f.env); err != nil {
				t.Fatal(err)
			}
		}
	})

	// the entry and the command that --print gives for opencode
	t.Run("opencode", func(t *testing.T) {
		f := real(t, "opencode")
		f.env.Server.Home = filepath.Join(f.root, "my home")
		target, err := LocalTarget(f.env)
		if err != nil {
			t.Fatal(err)
		}
		s := snippetOf(t, "opencode", target)
		if out, err := ask(f, "opencode", s.Command[1:]...); err != nil {
			t.Fatalf("%q: %v\n%s", s.Command, err, out)
		}
		if r := connect(f, "opencode"); !r.Connected() {
			t.Errorf("after its own command: %s\n%s", r.Line(), f.read(f.home(".config", "opencode", "opencode.jsonc")))
		}
		if err := os.Remove(f.home(".config", "opencode", "opencode.jsonc")); err != nil {
			t.Fatal(err)
		}
		f.write(f.home(".config", "opencode", "opencode.json"), s.Text, 0o600)
		if out, err := ask(f, "opencode", "mcp", "list"); err != nil || !strings.Contains(out, "spiffa") {
			t.Errorf("opencode mcp list with the printed entry: %v\n%s", err, out)
		}
	})

	// the entry that --print gives for Copilot
	t.Run("copilot's entry", func(t *testing.T) {
		f := real(t, "copilot")
		f.write(f.home(".copilot", "mcp-config.json"), snippetOf(t, "copilot", f.env.target()).Text, 0o600)
		if out, err := ask(f, "copilot", "mcp", "list"); err != nil || !slices.Contains(strings.Fields(out), "spiffa") {
			t.Errorf("copilot mcp list with the printed entry: %v\n%s", err, out)
		}
	})
}
