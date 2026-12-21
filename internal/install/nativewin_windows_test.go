package install

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/links"
	"golang.org/x/sys/windows/registry"
)

// The programs these tests install are files in the temp folder, with a space
// and a letter outside ASCII in their paths; nothing runs them.
func init() {
	if os.Getenv("SPIFFA_FAKE_CALLS") != "" {
		return // this is one of the fakes
	}
	for name, program := range map[string]*string{`Program Files\Spiffa Ö`: &windowsProgram, `tools`: &movedProgram} {
		dir, err := os.MkdirTemp("", "spiffa-install-")
		if err == nil {
			*program = filepath.Join(dir, name, "spiffa.exe")
			err = errors.Join(os.MkdirAll(filepath.Dir(*program), 0o755), os.WriteFile(*program, nil, 0o755))
		}
		if err != nil {
			panic(err)
		}
		programs = append(programs, dir)
	}
}

// On Windows a skill's link is a junction, which needs no rights; unlinking
// removes it and leaves the folder it led to, and a link can be pointed at
// another folder.
func TestSkillLinkIsAJunction(t *testing.T) {
	root := t.TempDir()
	skill, other, link := filepath.Join(root, "skill"), filepath.Join(root, "other"), filepath.Join(root, "agents", "spiffa")
	for _, dir := range []string{skill, other} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(dir), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	in, err := open(t.Context(), Env{OS: "windows", Server: config.Config{Home: filepath.Join(root, "home")}, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{skill, other} {
		if _, err := in.link("", link, target); err != nil {
			t.Fatalf("link to %s: %v", target, err)
		}
		info, err := os.Lstat(link)
		if err != nil || !links.Is(info) || info.Mode()&os.ModeSymlink != 0 {
			t.Errorf("the link is %v, %v; want a junction", info, err)
		}
		if got, err := os.ReadFile(filepath.Join(link, "SKILL.md")); err != nil || string(got) != target {
			t.Errorf("through the link: %q, %v; want %s's", got, err, target)
		}
	}
	if err := in.unlink(Item{Kind: kindLink, Path: link, Content: other}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Errorf("the link after unlinking: %v, want it gone", err)
	}
	if _, err := os.Stat(filepath.Join(other, "SKILL.md")); err != nil {
		t.Errorf("unlinking took what the link led to: %v", err)
	}
}

// A client's skills folder that is a junction to another client's is one
// place: the link in it is one link, which goes once.
func TestLinksThroughAJunctionAreOnePlace(t *testing.T) {
	root := t.TempDir()
	shared, junction, apart := filepath.Join(root, ".agents", "skills"), filepath.Join(root, ".codex", "skills"), filepath.Join(root, ".claude", "skills")
	for _, dir := range []string{shared, filepath.Dir(junction), apart} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := links.Dir(shared, junction); err != nil {
		t.Fatal(err)
	}
	link := func(dir string) Item { return Item{Kind: kindLink, Path: filepath.Join(dir, "spiffa")} }
	in := &installer{rec: record{Items: []Item{link(shared), link(apart)}}}
	if at, ok := in.samePlace(link(junction)); !ok || at.Path != link(shared).Path {
		t.Errorf("the link through the junction is at the place of %q (%t), want %s's", at.Path, ok, link(shared).Path)
	}
	if in.sharesPlace(link(apart)) {
		t.Error("a folder of its own is taken for another's")
	}
}

// The user's variables in the registry keep their type: one that Windows
// puts variables in stays so, a new one is made so, as Windows makes its own
// Path, and one set as plain words stays plain. The test has a key of its
// own, not the user's Environment.
func TestRegistryKeepsTheVariablesType(t *testing.T) {
	key := fmt.Sprintf(`Software\Spiffa test %d`, os.Getpid())
	made, there, err := registry.CreateKey(registry.CURRENT_USER, key, registry.ALL_ACCESS)
	if err != nil || there {
		t.Fatalf("a key for the test: %v (there before: %t)", err, there)
	}
	defer made.Close()
	t.Cleanup(func() {
		if err := registry.DeleteKey(registry.CURRENT_USER, key); err != nil {
			t.Errorf("removing the test's key HKCU\\%s: %v", key, err)
		}
	})
	e := registryEnv{key: key}
	holds := func(when, value string, expand, there bool) {
		t.Helper()
		if v, x, ok, err := e.get("Path"); err != nil || v != value || x != expand || ok != there {
			t.Errorf("%s the variable is %q, expanded %t, there %t, %v; want %q, %t, %t", when, v, x, ok, err, value, expand, there)
		}
	}
	holds("before", "", true, false)
	for _, expand := range []bool{true, false} {
		if err := e.set("Path", `%USERPROFILE%\bin;C:\Ö`, expand); err != nil {
			t.Fatal(err)
		}
		holds("once set", `%USERPROFILE%\bin;C:\Ö`, expand, true)
	}
	if err := e.remove("Path"); err != nil {
		t.Fatal(err)
	}
	holds("once removed", "", true, false)
}
