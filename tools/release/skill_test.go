package main

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/rhysd/actionlint"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const skillFile = "../../.agents/skills/spiffa-release/SKILL.md"

func TestReleaseSkillMatchesWorkflow(t *testing.T) {
	skill, source := readFile(t, skillFile), readFile(t, workflowFile)
	set := func(re, text string) []string {
		var names []string
		for _, m := range regexp.MustCompile(re).FindAllStringSubmatch(text, -1) {
			if !slices.Contains(names, m[1]) {
				names = append(names, m[1])
			}
		}
		slices.Sort(names)
		return names
	}
	if inWorkflow, inSkill := set(`secrets\.([A-Z_]+)`, source), set("(?m)^\\| `([A-Z_]+)` \\|", skill); !slices.Equal(inWorkflow, inSkill) {
		t.Errorf("the workflow reads the secrets %v, the skill's table names %v", inWorkflow, inSkill)
	}
	w, _ := workflow(t)
	dispatch, _ := w.On[0].(*actionlint.WorkflowDispatchEvent)
	for input := range dispatch.Inputs {
		if !strings.Contains(skill, "`"+input+"`") {
			t.Errorf("the skill does not name the input %s", input)
		}
	}
	makefile := readMakefile(t)
	for _, m := range regexp.MustCompile("`make ([a-z-]+)").FindAllStringSubmatch(skill, -1) {
		if !regexp.MustCompile(`(?m)^` + m[1] + `:`).MatchString(makefile) {
			t.Errorf("the skill names make %s, which the Makefile does not have", m[1])
		}
	}
	if !strings.HasPrefix(skill, "---\nname: spiffa-release\ndescription: Use when") {
		t.Error("the skill must start with frontmatter: name spiffa-release, a description starting \"Use when\"")
	}
}

func TestDownloadPageNamesEveryDownload(t *testing.T) {
	page, skill := readFile(t, "../../docs/download.md"), readFile(t, skillFile)
	for _, want := range []string{"_universal.dmg", "_x64-setup.exe", "SHA256SUMS", "releases/latest", "git clone", "make page binary"} {
		if !strings.Contains(page, want) {
			t.Errorf("docs/download.md does not name %s", want)
		}
	}
	var headings []string
	for _, m := range regexp.MustCompile(`(?m)^## (.*)$`).FindAllStringSubmatch(page, -1) {
		headings = append(headings, m[1])
	}
	if want := []string{"macOS", "Windows", "Linux: build from source", "Windows with WSL", "After installing", "Checking a download"}; !slices.Equal(headings, want) {
		t.Errorf("docs/download.md's headings are %q, want %q", headings, want)
	}
	for name, text := range map[string]string{"docs/download.md": page, "the skill": skill} {
		for _, never := range []string{"brew install --cask", "scoop", ".deb", ".rpm", ".tar.gz", "/home/", "/mnt/c", `C:\Users\`} {
			if strings.Contains(strings.ToLower(text), strings.ToLower(never)) {
				t.Errorf("%s names %q", name, never)
			}
		}
	}
}
