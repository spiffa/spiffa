package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/testenv"
)

func TestReadVersion(t *testing.T) {
	v, err := readVersion("# x\nVERSION  ?= 0.2.4\nPAGE_DIR := page\n")
	if err != nil || v != "0.2.4" {
		t.Errorf(`readVersion(the VERSION ?= line) = %q, %v; want "0.2.4", nil`, v, err)
	}
	v, err = readVersion("# x\r\nVERSION ?= 0.2.4\r\n")
	if err != nil || v != "0.2.4" {
		t.Errorf(`readVersion(CRLF lines) = %q, %v; want "0.2.4", nil`, v, err)
	}
	for _, c := range []struct{ makefile, want string }{
		{"VERSION := 0.2.4\n", "no VERSION ?= line"},
		{"PAGE_DIR := page\n", "no VERSION ?= line"},
		{"VERSION ?= 0.2.4\nVERSION ?= 0.2.5\n", "two VERSION lines"},
		// a second assignment overrides the ?= line, so the version would have two sources
		{"VERSION ?= 0.2.4\nVERSION := 0.2.5\n", "two VERSION lines"},
	} {
		v, err := readVersion(c.makefile)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("readVersion(%q) = %q, %v; want an error containing %q", c.makefile, v, err, c.want)
		}
	}
}

func TestCheckVersion(t *testing.T) {
	for _, c := range []struct {
		v          string
		prerelease bool
	}{
		{"0.3.0", false},
		{"0.3.0-rc.1", true},
		{"1.0.0-alpha", true},
		{"10.20.30-0.x-y.1", true},
	} {
		pre, err := checkVersion(c.v)
		if err != nil || pre != c.prerelease {
			t.Errorf("checkVersion(%q) = %v, %v; want %v, nil", c.v, pre, err, c.prerelease)
		}
	}
	for _, c := range []struct{ v, want string }{
		{"v0.3.0", "without the v"},
		{"0.3", "not a SemVer version"},
		{"01.2.3", "not a SemVer version"},
		{"0.3.0-01", "not a SemVer version"},
		{"0.3.0-", "not a SemVer version"},
		{"", "not a SemVer version"},
		{"0.3.0+build.1", "build metadata"},
	} {
		pre, err := checkVersion(c.v)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("checkVersion(%q) = %v, %v; want an error containing %q", c.v, pre, err, c.want)
		}
	}
}

const changelog = "# Changes\n\nintro\n\n## 0.3.0\n\n- a\n- b\n\n## 0.2.4\n\n- c\n"

func TestChangelogSection(t *testing.T) {
	for _, c := range []struct{ changelog, version, want string }{
		{changelog, "0.3.0", "- a\n- b"},
		{changelog, "0.2.4", "- c"},
		{strings.ReplaceAll(changelog, "\n", "\r\n"), "0.3.0", "- a\n- b"},
	} {
		got, err := changelogSection(c.changelog, c.version)
		if err != nil || got != c.want {
			t.Errorf("changelogSection(%q, %q) = %q, %v; want %q, nil", c.changelog, c.version, got, err, c.want)
		}
	}
	for _, c := range []struct{ changelog, version, want string }{
		{changelog, "0.2.5", `CHANGELOG.md has no "## 0.2.5" section`},
		{"## 0.3.0\n\n## 0.2.4\n- c\n", "0.3.0", `the "## 0.3.0" section is empty`},
		{"## 0.3.0 (beta)\n\n- a\n", "0.3.0", `CHANGELOG.md has no "## 0.3.0" section`},
		{"### 0.3.0\n\n- a\n", "0.3.0", `CHANGELOG.md has no "## 0.3.0" section`},
	} {
		got, err := changelogSection(c.changelog, c.version)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("changelogSection(%q, %q) = %q, %v; want an error containing %q", c.changelog, c.version, got, err, c.want)
		}
	}
}

func TestNewestSection(t *testing.T) {
	for _, c := range []struct{ changelog, want string }{
		{changelog, "0.3.0"},
		{"# Changes\n\n## Unreleased\n\n- x\n\n" + changelog[len("# Changes\n\n"):], "0.3.0"},
		{"# Changes\n\n## Unreleased\n\n", ""},
		{"# Changes\n\nintro\n### 0.3.0\n", ""},
		{"", ""},
	} {
		if got := newestSection(c.changelog); got != c.want {
			t.Errorf("newestSection(%q) = %q, want %q", c.changelog, got, c.want)
		}
	}
}

func TestAbsoluteLinks(t *testing.T) {
	base := "https://github.com/o/r/blob/v0.3.0/"
	for _, c := range []struct{ md, want string }{
		{"[x](docs/a.md#b)", "[x](https://github.com/o/r/blob/v0.3.0/docs/a.md#b)"},
		{"[z](#anchor)", "[z](https://github.com/o/r/blob/v0.3.0/CHANGELOG.md#anchor)"},
		{"[y](https://e.com)", "[y](https://e.com)"},
		{"[m](mailto:a@b.c)", "[m](mailto:a@b.c)"},
		{"[r](/x)", "[r](/x)"},
		{"`[a](b)` and [c](d.md)", "`[a](b)` and [c](https://github.com/o/r/blob/v0.3.0/d.md)"},
		{"[`spiffa url`](docs/commands.md#url)", "[`spiffa url`](https://github.com/o/r/blob/v0.3.0/docs/commands.md#url)"},
		{"``[a](b) ` c`` and [c](d.md)", "``[a](b) ` c`` and [c](https://github.com/o/r/blob/v0.3.0/d.md)"},
		{"```\n[a](b)\n```\n[c](d.md)", "```\n[a](b)\n```\n[c](https://github.com/o/r/blob/v0.3.0/d.md)"},
		{"[*U*](docs/operations.md#u) and ![s](docs/img/s.png)", "[*U*](https://github.com/o/r/blob/v0.3.0/docs/operations.md#u) and ![s](https://github.com/o/r/blob/v0.3.0/docs/img/s.png)"},
		{`[t](./a.md "the title")`, `[t](https://github.com/o/r/blob/v0.3.0/a.md "the title")`},
		{"an unmatched ` before [c](d.md)", "an unmatched ` before [c](https://github.com/o/r/blob/v0.3.0/d.md)"},
		{"[d]\n\n[d]: docs/a.md\n[e]: https://e.com", "[d]\n\n[d]: https://github.com/o/r/blob/v0.3.0/docs/a.md\n[e]: https://e.com"},
	} {
		if got := absoluteLinks(c.md, base); got != c.want {
			t.Errorf("absoluteLinks(%q) =\n%q, want\n%q", c.md, got, c.want)
		}
	}
}

func TestRepoFromRemote(t *testing.T) {
	for _, url := range []string{
		"git@github.com:o/r.git",
		"git@github.com:o/r",
		"https://github.com/o/r",
		"https://github.com/o/r.git",
		"https://github.com/o/r/",
		"ssh://git@github.com/o/r.git",
	} {
		if got, ok := repoFromRemote(url); got != "o/r" || !ok {
			t.Errorf("repoFromRemote(%q) = %q, %v; want \"o/r\", true", url, got, ok)
		}
	}
	for _, url := range []string{
		"https://gitlab.com/o/r",
		"https://github.com.example/o/r",
		"https://github.com/o",
		"https://github.com/o/r/x",
		"/srv/git/r.git",
		"",
	} {
		if got, ok := repoFromRemote(url); got != "" || ok {
			t.Errorf("repoFromRemote(%q) = %q, %v; want \"\", false", url, got, ok)
		}
	}
}

func TestRealChangelogNewestSectionHasNotes(t *testing.T) {
	b, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	newest := newestSection(string(b))
	if newest == "" {
		t.Fatal(`CHANGELOG.md has no "## <version>" section`)
	}
	if _, err := changelogSection(string(b), newest); err != nil {
		t.Errorf("the newest section, %s: %v", newest, err)
	}
}

// notesIn writes the CHANGELOG above, with a link in 0.2.4's section, into
// dir and runs the notes command there.
func notesIn(t *testing.T, dir string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "CHANGELOG.md"), []byte(changelog+"\nsee [the docs](docs/a.md)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	var out, errOut bytes.Buffer
	code = run(append([]string{"notes"}, args...), &out, &errOut)
	return code, out.String(), errOut.String()
}

// noRepository returns a scratch folder with no GITHUB_REPOSITORY and no git
// repository in or above it.
func noRepository(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("GITHUB_REPOSITORY", "")
	// git looks for a repository in dir only, never in the folders above it
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	return dir
}

func TestNotesCommand(t *testing.T) {
	code, out, errOut := notesIn(t, noRepository(t), "0.3.0", "--repo", "o/r")
	if code != 0 || out != "- a\n- b\n" || errOut != "" {
		t.Errorf("notes 0.3.0 --repo o/r = %d, %q, %q; want 0, the section, no error", code, out, errOut)
	}
	code, out, _ = notesIn(t, noRepository(t), "--repo", "o/r", "0.2.4")
	if code != 0 || out != "- c\n\nsee [the docs](https://github.com/o/r/blob/v0.2.4/docs/a.md)\n" {
		t.Errorf("notes --repo o/r 0.2.4 = %d, %q; want 0 and the section with its link absolute", code, out)
	}
}

func TestNotesRepositoryComesFromFlagThenEnvironmentThenOrigin(t *testing.T) {
	git := testenv.Tool(t, "git")
	dir := noRepository(t)
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "git@github.com:from/origin.git"}} {
		cmd := exec.Command(git, args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	link := func(repo string) string { return "https://github.com/" + repo + "/blob/v0.2.4/docs/a.md" }
	if _, out, errOut := notesIn(t, dir, "0.2.4"); !strings.Contains(out, link("from/origin")) {
		t.Errorf("notes with only origin: %q %q; want links into from/origin", out, errOut)
	}
	t.Setenv("GITHUB_REPOSITORY", "from/env")
	if _, out, errOut := notesIn(t, dir, "0.2.4"); !strings.Contains(out, link("from/env")) {
		t.Errorf("notes with GITHUB_REPOSITORY: %q %q; want links into from/env", out, errOut)
	}
	if _, out, errOut := notesIn(t, dir, "0.2.4", "--repo", "from/flag"); !strings.Contains(out, link("from/flag")) {
		t.Errorf("notes --repo: %q %q; want links into from/flag", out, errOut)
	}
}

func TestNotesCommandFails(t *testing.T) {
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"0.3.0"}, 1, "no GITHUB_REPOSITORY and no git remote origin: name the repository with --repo OWNER/NAME"},
		{[]string{"0.2.5", "--repo", "o/r"}, 1, `release: CHANGELOG.md has no "## 0.2.5" section`},
		{[]string{"v0.3.0", "--repo", "o/r"}, 1, "without the v"},
		{[]string{"0.3.0", "--repo", "o"}, 1, `release: the repository "o" is not OWNER/NAME`},
		{nil, 2, "usage"},
		{[]string{"0.3.0", "0.2.4", "--repo", "o/r"}, 2, "usage"},
		{[]string{"0.3.0", "--nope"}, 2, "not defined: -nope"},
	} {
		code, out, errOut := notesIn(t, noRepository(t), c.args...)
		if code != c.code || out != "" || !strings.Contains(errOut, c.want) || code == 1 && !strings.HasPrefix(errOut, "release: ") {
			t.Errorf("notes %q = %d, %q, %q; want %d, no notes, an error containing %q", c.args, code, out, errOut, c.code, c.want)
		}
	}
}

func TestUnknownCommandIsAUsageError(t *testing.T) {
	var out, errOut bytes.Buffer
	for _, args := range [][]string{nil, {"nope"}} {
		out.Reset()
		errOut.Reset()
		if code := run(args, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "usage") {
			t.Errorf("release %q = %d, %q; want 2 and the usage", args, code, errOut.String())
		}
	}
}
