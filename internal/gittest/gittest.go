// Package gittest makes throwaway git repositories for tests.
package gittest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/testenv"
)

// Isolate keeps the user's git configuration out of the tests of a package;
// call it from TestMain.
func Isolate() {
	os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	os.Setenv("GIT_AUTHOR_NAME", "Test")
	os.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	os.Setenv("GIT_COMMITTER_NAME", "Test")
	os.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
}

// Repo is a repository in a temporary directory.
type Repo struct {
	t   testing.TB
	Dir string
}

// New makes a repository whose main branch has one commit with a.txt. A
// test without git is skipped (testenv.Tool).
func New(t testing.TB) *Repo {
	t.Helper()
	testenv.Tool(t, "git")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &Repo{t: t, Dir: filepath.Join(dir, "repo")}
	if err := os.Mkdir(r.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	r.Git("init", "-q", "-b", "main")
	r.Commit("a.txt", "one\n", "init")
	return r
}

// Git runs git in the repository and returns its trimmed output.
func (r *Repo) Git(args ...string) string {
	r.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", r.Dir}, args...)...).CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// Commit writes file and commits it, and returns the commit's full id.
func (r *Repo) Commit(file string, content string, message string) string {
	r.t.Helper()
	path := filepath.Join(r.Dir, file)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.Git("add", "--", file)
	r.Git("commit", "-q", "-m", message)
	return r.Git("rev-parse", "HEAD")
}

// German is a folder holding a git translated to German, for a test's PATH:
// it runs git, and puts its "not a git repository" in German, as a git with
// German messages does, when the locale is German. It picks the language as
// gettext does: the locale is LC_ALL, else LC_MESSAGES, else LANG; under C
// or POSIX messages stay English and LANGUAGE is ignored; otherwise
// LANGUAGE, else the locale, names the language. It is a shell script, so
// the test is skipped on Windows, which would run the real git instead.
func German(t testing.TB) string {
	t.Helper()
	testenv.SkipOnWindows(t, "fakes git with a POSIX shell script")
	gitPath := testenv.Tool(t, "git")
	dir := t.TempDir()
	script := `#!/bin/sh
locale=${LC_ALL:-${LC_MESSAGES:-$LANG}}
case $locale in ''|C|C.*|POSIX) exec '` + gitPath + `' "$@" ;; esac
case ${LANGUAGE:-$locale} in de*) ;; *) exec '` + gitPath + `' "$@" ;; esac
exec 3>&1
err=$('` + gitPath + `' "$@" 2>&1 >&3 3>&-)
status=$?
exec 3>&-
[ -z "$err" ] || printf '%s\n' "$err" | sed 's/not a git repository/kein Git-Repository/' >&2
exit $status
`
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// Checkout is another checkout of the repository, such as a worktree in
// dir, as a Repo whose commands run there.
func (r *Repo) Checkout(dir string) *Repo {
	return &Repo{t: r.t, Dir: dir}
}
