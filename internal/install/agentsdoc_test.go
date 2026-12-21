package install

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/agents"
	"github.com/spiffa/spiffa/internal/config"
)

var update = flag.Bool("update", false, "write the generated parts of docs/agents.md from the client table")

// repo is a path of the repository, from this package's folder.
func repo(path ...string) string {
	return filepath.Join(append([]string{"..", ".."}, path...)...)
}

// docBlock is a generated part of docs/agents.md: what is between its two
// comments.
var docBlock = regexp.MustCompile(`(?s)(<!-- generated: ([a-z-]+) -->\n)(.*?)(<!-- end: ([a-z-]+) -->)`)

// docs/agents.md gives each client what the table knows of it, so a fact
// changes in one place: every generated part is what docBlocks makes, each
// is there once, and the clients come in the table's order. With -update
// the parts are written.
func TestAgentsDocIsTheTable(t *testing.T) {
	path := repo("docs", "agents.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc, blocks := string(data), docBlocks(t)
	var there []string
	updated := docBlock.ReplaceAllStringFunc(doc, func(block string) string {
		m := docBlock.FindStringSubmatch(block)
		name, text := m[2], m[3]
		there = append(there, name)
		want, ok := blocks[name]
		switch {
		case m[5] != name:
			t.Errorf("the part %s ends as %s", name, m[5])
		case !ok:
			t.Errorf("the page has a part %s that nothing generates", name)
		case text != want && !*update:
			t.Errorf("the part %s is not what the table says: go test ./internal/install -run TestAgentsDocIsTheTable -update writes it\n%s\nwant\n%s", name, text, want)
		default:
			return m[1] + want + m[4]
		}
		return block
	})
	for name := range blocks {
		if n := len(slices.DeleteFunc(slices.Clone(there), func(s string) bool { return s != name })); n != 1 {
			t.Errorf("the page has the part %s %d times, want once", name, n)
		}
	}
	var ids []string
	for _, c := range agents.Clients {
		ids = append(ids, c.ID)
		if heading := "\n### " + c.Name + "\n\n<!-- generated: " + c.ID + " -->\n"; !strings.Contains(doc, heading) {
			t.Errorf("the page has no section %q for its part", "### "+c.Name)
		}
	}
	if got := slices.DeleteFunc(there, func(s string) bool { _, ok := agents.Lookup(s); return !ok }); !slices.Equal(got, ids) {
		t.Errorf("the clients come as %q, want the table's %q", got, ids)
	}
	if strings.Contains(doc, "/home/") {
		t.Error("the page names a home folder of someone's")
	}
	if *update && updated != doc {
		if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// docTarget is the Spiffa the page's entries lead to: the program by a path
// to fill in, at the default address.
func docTarget() Target {
	return Target{GOOS: "linux", Spiffa: "/path/to/spiffa", MCPURL: config.Config{Host: "127.0.0.1", Port: config.DefaultPort}.URL() + "/mcp"}
}

// docBlocks are the generated parts of docs/agents.md by name.
func docBlocks(t *testing.T) map[string]string {
	t.Helper()
	blocks := map[string]string{}
	clients := []string{"| Client | How it is connected | Tried with Spiffa |", "|---|---|---|"}
	facts := []string{"| Client | Skill folder | Session-start hook | Longest wait |", "|---|---|---|---|"}
	for _, c := range agents.Clients {
		how, tried := "you add its entry, below", "no: it follows the vendor's docs"
		if c.Method != agents.Print {
			how = "`spiffa connect " + c.ID + "`"
		}
		if c.Tried {
			tried = "yes"
		}
		clients = append(clients, fmt.Sprintf("| [%s](#%s) | %s | %s |", c.Name, anchor(c.Name), how, tried))

		skill, hook := c.SkillDir, "none"
		if skill == (agents.Paths{}) {
			skill = agents.AgentsSkills
		}
		switch {
		case c.Hook != agents.NoHook && c.HookOn:
			hook = code(c.HookFile) + ", unless `--no-hook`"
		case c.Hook != agents.NoHook:
			hook = code(c.HookFile) + ", with `--hook`"
		}
		facts = append(facts, fmt.Sprintf("| %s | %s | %s | %s |", c.Name, code(skill), hook, lasts(c.WaitLimit)))
		blocks[c.ID] = clientBlock(t, c)
	}
	blocks["clients"] = strings.Join(clients, "\n") + "\n"
	blocks["facts"] = strings.Join(facts, "\n") + "\n"

	target := docTarget()
	lines := strings.Split(GenericSnippet("my-agent", target).Text, "\n")
	last := len(lines) - 1
	blocks["generic"] = fence("", strings.Join(lines[:last], "\n")) + "\nMost clients take it as JSON:\n" + fence("json", pretty(t, lines[last])) +
		"\nA client that can run a command for its header may call the server itself, over streamable HTTP: `" + target.MCPURL +
		"`, with the header that `" + target.command("token --headers-json --agent my-agent") + "` prints.\n"

	markers := []string{"| Agent | Its variables |", "|---|---|"}
	row := func(name, id string, ms []agents.Marker) {
		var vars []string
		for _, m := range ms {
			v := m.Env
			if m.Value != "" {
				v += "=" + m.Value
			}
			vars = append(vars, "`"+v+"`")
		}
		if len(vars) > 0 {
			markers = append(markers, fmt.Sprintf("| %s, as `%s` | %s |", name, id, strings.Join(vars, ", ")))
		}
	}
	for _, c := range agents.Clients {
		row(c.Name, c.ID, c.Markers)
	}
	for _, h := range agents.Harnesses {
		row(h.Name, h.ID, h.Markers)
	}
	blocks["markers"] = strings.Join(markers, "\n") + "\n"
	return blocks
}

// clientBlock is the one thing to do for a client: the command that connects
// it, or the entry to add, and how to see that it has it.
func clientBlock(t *testing.T, c agents.Client) string {
	t.Helper()
	s := SnippetFor(c, docTarget())
	var b strings.Builder
	if c.Method == agents.Print {
		b.WriteString("Add this to " + code(c.Config) + ", beside what is there:\n")
	} else {
		b.WriteString("Run `spiffa connect " + c.ID + "`, or `spiffa install`, which does it too. By hand, it is this in " + code(c.Config) + ":\n")
	}
	switch {
	case c.Entry != "":
		b.WriteString(fence("json", pretty(t, s.Text)))
	case c.Method == agents.TOMLTable:
		b.WriteString(fence("toml", strings.TrimSuffix(s.Text, "\n")))
	default:
		b.WriteString(fence("yaml", strings.TrimSuffix(s.Text, "\n")))
	}
	if line := s.commandLine(); line != "" && c.Method == agents.Print {
		b.WriteString("or run:\n" + fence("", line))
	}
	b.WriteString("\n")
	if c.Verify != "" {
		b.WriteString("See that it is there: `" + c.Verify + "`. ")
	}
	if c.Hint != "" {
		b.WriteString(c.Hint + " ")
	}
	b.WriteString("More: [" + c.Name + "'s own docs](" + c.Sources[0] + ").\n")
	return b.String()
}

// code is a path per system as code: one where they agree, with ~, else each
// system's.
func code(p agents.Paths) string {
	shown := func(goos string) string {
		return "`" + Target{GOOS: goos}.shown(p) + "`"
	}
	text := shown("linux")
	var others []string
	if mac := shown("darwin"); mac != text {
		others = append(others, "macOS: "+mac)
	}
	// the same folder in Windows' words needs no second name
	if windows := shown("windows"); strings.ReplaceAll(strings.ReplaceAll(windows, `%USERPROFILE%`, "~"), `\`, "/") != text {
		others = append(others, "Windows: "+windows)
	}
	if len(others) == 0 {
		return text
	}
	return text + " (" + strings.Join(others, "; ") + ")"
}

// lasts is a time as the page says it.
func lasts(d time.Duration) string {
	switch {
	case d%time.Hour == 0:
		return fmt.Sprintf("%d h", d/time.Hour)
	case d%time.Minute == 0:
		return fmt.Sprintf("%d min", d/time.Minute)
	}
	return fmt.Sprintf("%d s", d/time.Second)
}

func fence(lang, text string) string { return "```" + lang + "\n" + text + "\n```\n" }

// shortList is a list of plain values that json.Indent gave a line each.
var shortList = regexp.MustCompile(`\[\s+([^\[\]{}]*?)\s+\]`)

// pretty is a JSON text over several lines, with each list on one.
func pretty(t *testing.T, text string) string {
	t.Helper()
	var b bytes.Buffer
	if err := json.Indent(&b, []byte(text), "", "  "); err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return shortList.ReplaceAllStringFunc(b.String(), func(list string) string {
		return regexp.MustCompile(`(,?)\s*\n\s*`).ReplaceAllStringFunc(list, func(gap string) string {
			if gap[0] == ',' {
				return ", "
			}
			return ""
		})
	})
}

// anchor is the id GitHub and the site give the heading title: lower case,
// spaces as -, and no other character but letters, digits and -.
func anchor(title string) string {
	return regexp.MustCompile(`[^a-z0-9-]`).ReplaceAllString(strings.ReplaceAll(strings.ToLower(title), " ", "-"), "")
}

// The docs lead to the skill where it is, and to files that are there.
func TestDocsLinkTheSkill(t *testing.T) {
	link := regexp.MustCompile(`\]\(([^)#:]+)(?:#[^)]*)?\)`)
	for _, doc := range []string{"README.md", "AGENTS.md", "CLAUDE.md", "docs/agents.md", "docs/development.md"} {
		data, err := os.ReadFile(repo(filepath.FromSlash(doc)))
		if err != nil {
			t.Fatal(err)
		}
		skill := false
		for _, m := range link.FindAllStringSubmatch(string(data), -1) {
			target := filepath.Join(filepath.Dir(repo(filepath.FromSlash(doc))), filepath.FromSlash(m[1]))
			if _, err := os.Stat(target); err != nil {
				t.Errorf("%s links %s, which is not there", doc, m[1])
			}
			skill = skill || target == repo("skills", "spiffa", "SKILL.md")
		}
		if !skill && doc != "CLAUDE.md" && doc != "AGENTS.md" {
			t.Errorf("%s does not link the agents' skill", doc)
		}
	}
}
