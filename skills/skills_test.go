package skills

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// frontmatter gives a SKILL.md's frontmatter's top-level fields, each value
// as written with its quotes taken off. A field whose value is a nested
// block, such as metadata, has the value "". A value without quotes must be
// one a strict YAML parser takes as plain text, as some clients' parsers
// refuse the frontmatter otherwise: no ": " or " #" in it, and no YAML
// indicator first.
func frontmatter(t *testing.T, text string) map[string]string {
	t.Helper()
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		t.Fatal("SKILL.md does not start with a frontmatter (---)")
	}
	head, _, ok := strings.Cut(rest, "\n---\n")
	if !ok {
		t.Fatal("SKILL.md's frontmatter has no closing ---")
	}
	fields := map[string]string{}
	for line := range strings.SplitSeq(head, "\n") {
		if line == "" || line[0] == ' ' || line[0] == '\t' || line[0] == '#' {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			t.Fatalf("SKILL.md's frontmatter line %q is not key: value", line)
		}
		if _, dup := fields[key]; dup {
			t.Errorf("SKILL.md's frontmatter gives %s twice", key)
		}
		value = strings.TrimSpace(value)
		switch {
		case len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0]:
			value = value[1 : len(value)-1]
		case value != "" && (strings.Contains(value, ": ") || strings.Contains(value, " #") || strings.HasSuffix(value, ":") ||
			strings.ContainsRune("-?:,[]{}#&*!|>'\"%@`", rune(value[0]))):
			t.Errorf("SKILL.md's %s is not plain YAML text without quotes: %q", key, value)
		}
		fields[key] = value
	}
	return fields
}

// The skill follows the Agent Skills format, so that every client that reads
// skills takes it: only the fields the format knows, a name that is the
// folder's, and a description and compatibility within its limits.
func TestSkillFollowsTheSpec(t *testing.T) {
	folders, err := fs.ReadDir(FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(folders) != 1 || !folders[0].IsDir() {
		t.Fatalf("the embedded skills: %v, want the one folder spiffa", folders)
	}
	data, err := FS.ReadFile(folders[0].Name() + "/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	fields := frontmatter(t, string(data))
	known := []string{"name", "description", "license", "compatibility", "metadata", "allowed-tools"}
	for key := range fields {
		if !slices.Contains(known, key) {
			t.Errorf("SKILL.md's frontmatter has %q, which the format does not know (%v)", key, known)
		}
	}
	if name := fields["name"]; name != "spiffa" || name != folders[0].Name() {
		t.Errorf("name: %q in the folder %q, want spiffa in spiffa", name, folders[0].Name())
	}
	if !regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`).MatchString(fields["name"]) {
		t.Errorf("name %q is not lowercase letters, digits and single hyphens", fields["name"])
	}
	if n := utf8.RuneCountInString(fields["description"]); n < 1 || n > 1024 {
		t.Errorf("description: %d characters, want 1-1024", n)
	}
	if n := utf8.RuneCountInString(fields["compatibility"]); n > 500 {
		t.Errorf("compatibility: %d characters, want at most 500", n)
	}
	if fields["license"] != "Apache-2.0" {
		t.Errorf("license: %q, want Apache-2.0, the repository's", fields["license"])
	}
	if fields["compatibility"] == "" {
		t.Error("compatibility is missing: it says the skill needs Spiffa running locally")
	}
}

// SKILL.md stays under 16,000 bytes, about 4.6k tokens, which an agent
// loads whole whenever the skill applies; the rest is in references/.
func TestSkillSize(t *testing.T) {
	data, err := FS.ReadFile("spiffa/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(data) > 16000 {
		t.Errorf("SKILL.md is %d bytes, want at most 16000", len(data))
	}
}

var (
	fence     = regexp.MustCompile("(?ms)^```.*?^```[^\n]*$")
	codeSpan  = regexp.MustCompile("`[^`\n]*`")
	linkInMD  = regexp.MustCompile(`\]\(([^)\s]*)`)
	schemeURL = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
)

// links gives the targets of the markdown links and pictures in text,
// leaving out code blocks and code spans, which hold no links.
func links(text string) []string {
	text = fence.ReplaceAllString(text, "")
	// a link's text may be a code span, [`x`](y), which keeps its brackets
	text = codeSpan.ReplaceAllString(text, "code")
	var out []string
	for _, m := range linkInMD.FindAllStringSubmatch(text, -1) {
		out = append(out, m[1])
	}
	return out
}

// markdown gives each .md file of the embedded skill folder with its text.
func markdown(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := fs.WalkDir(FS, "spiffa", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path.Ext(p) != ".md" {
			return err
		}
		data, err := FS.ReadFile(p)
		files[p] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("the skill has no markdown")
	}
	return files
}

// A link in the skill names a file of the skill: a client copies or links
// the folder alone, so a link out of it would lead nowhere. The repository's
// docs are named in words.
func TestSkillLinksStayInside(t *testing.T) {
	for file, text := range markdown(t) {
		for _, target := range links(text) {
			if strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "http://") {
				continue
			}
			if strings.Contains(target, "..") {
				t.Errorf("%s links %q, which leaves the folder", file, target)
				continue
			}
			if schemeURL.MatchString(target) || strings.HasPrefix(target, "/") {
				t.Errorf("%s links %q, not a file of the skill", file, target)
				continue
			}
			name, _, _ := strings.Cut(target, "#")
			if name == "" {
				continue // a heading of the same file
			}
			to := path.Join(path.Dir(file), name)
			if info, err := fs.Stat(FS, to); err != nil || info.IsDir() || !strings.HasPrefix(to, "spiffa/") {
				t.Errorf("%s links %q, which is no file of the skill (%s)", file, target, to)
			}
		}
	}
}

// SKILL.md links each reference, so an agent finds it when it needs it.
func TestSkillNamesEveryReference(t *testing.T) {
	refs, err := fs.Glob(FS, "spiffa/references/*.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) == 0 {
		t.Fatal("the skill has no references/*.md")
	}
	skill, err := FS.ReadFile("spiffa/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	linked := map[string]bool{}
	for _, target := range links(string(skill)) {
		name, _, _ := strings.Cut(target, "#")
		linked[path.Join("spiffa", name)] = true
	}
	for _, ref := range refs {
		if !linked[ref] {
			t.Errorf("SKILL.md does not link %s", strings.TrimPrefix(ref, "spiffa/"))
		}
	}
}

// The skill speaks to any agent on any machine: no one machine, project,
// project tool or device.
func TestSkillWording(t *testing.T) {
	for file, text := range markdown(t) {
		for _, word := range []string{"lite.py", "this machine", "the machine's", "the game", "this PC", "· phone:", "PC:"} {
			if strings.Contains(text, word) {
				t.Errorf("%s says %q", file, word)
			}
		}
	}
}

// symlink makes a link for a test, or skips the test where links need a
// privilege the test does not have (Windows without developer mode).
func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("no symbolic links here: %v", err)
		}
		t.Fatal(err)
	}
}

// put writes a test file, making its folder.
func put(t *testing.T, name, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// wantTree fails unless dir holds exactly the embedded skill: its folders
// and its files byte for byte, as real folders and files, and nothing else.
func wantTree(t *testing.T, dir string) {
	t.Helper()
	want := map[string]bool{}
	err := fs.WalkDir(FS, "spiffa", func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == "spiffa" {
			return err
		}
		rel := strings.TrimPrefix(p, "spiffa/")
		want[rel] = true
		info, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel)))
		switch {
		case err != nil:
			t.Errorf("%s: %v", rel, err)
		case d.IsDir() != info.IsDir() || (!d.IsDir() && !info.Mode().IsRegular()):
			t.Errorf("%s is a %v, want a %v", rel, info.Mode().Type(), d.Type())
		case !d.IsDir():
			got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
			data, _ := FS.ReadFile(p)
			if err != nil || !bytes.Equal(got, data) {
				t.Errorf("%s differs from the embedded file (%v)", rel, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if !want[filepath.ToSlash(rel)] {
			t.Errorf("%s is not in the embedded skill", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Write makes the folder hold exactly the embedded skill and says whether
// it changed anything: a second Write changes nothing, a file the skill no
// longer has goes, and a link in the folder is replaced, never followed, so
// what it points at stays as it was.
func TestWriteMakesTheTreeAndRemovesExtras(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skills", "spiffa")
	write := func(want bool, what string) {
		t.Helper()
		changed, err := Write(dir)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if changed != want {
			t.Errorf("%s: changed %v, want %v", what, changed, want)
		}
		wantTree(t, dir)
	}
	write(true, "the first Write")
	write(false, "a second Write")

	put(t, filepath.Join(dir, "old.md"), "a page the skill no longer has")
	put(t, filepath.Join(dir, "gone", "deep.md"), "a folder the skill no longer has")
	write(true, "a Write over extra files")

	put(t, filepath.Join(dir, "SKILL.md"), "an older skill")
	write(true, "a Write over a changed file")

	// links in the folder: in place of a file, of a folder, and an extra one
	elsewhere := t.TempDir()
	put(t, filepath.Join(elsewhere, "mine.md"), "not Spiffa's")
	put(t, filepath.Join(elsewhere, "folder", "commands.md"), "not Spiffa's either")
	if err := os.Remove(filepath.Join(dir, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	symlink(t, filepath.Join(elsewhere, "mine.md"), filepath.Join(dir, "SKILL.md"))
	if err := os.RemoveAll(filepath.Join(dir, "references")); err != nil {
		t.Fatal(err)
	}
	symlink(t, filepath.Join(elsewhere, "folder"), filepath.Join(dir, "references"))
	symlink(t, elsewhere, filepath.Join(dir, "extra"))
	write(true, "a Write over links")
	for name, text := range map[string]string{"mine.md": "not Spiffa's", "folder/commands.md": "not Spiffa's either"} {
		if got, err := os.ReadFile(filepath.Join(elsewhere, filepath.FromSlash(name))); err != nil || string(got) != text {
			t.Errorf("the link's target %s: %q (%v), want it untouched", name, got, err)
		}
	}

	// the folder itself a link: replaced by a folder, its target untouched
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	symlink(t, elsewhere, dir)
	write(true, "a Write over a linked folder")
	if entries, err := os.ReadDir(elsewhere); err != nil || len(entries) != 2 {
		t.Errorf("the linked folder's target after Write: %v (%v), want its two entries", entries, err)
	}
}

// Refresh brings an unpacked skill up to date, as spiffa serve does when it
// starts, and makes none where there was none: connecting an agent does.
func TestRefreshOnlyWhenThere(t *testing.T) {
	home := t.TempDir()
	if got, want := Dir(home), filepath.Join(home, "skills", "spiffa"); got != want {
		t.Errorf("Dir: %s, want %s", got, want)
	}
	if err := Refresh(home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(home, "skills")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("skills/ after Refresh of a home without it: %v, want none made", err)
	}
	put(t, filepath.Join(Dir(home), "SKILL.md"), "an older skill")
	put(t, filepath.Join(Dir(home), "old.md"), "a page the skill no longer has")
	if err := Refresh(home); err != nil {
		t.Fatal(err)
	}
	wantTree(t, Dir(home))
}
