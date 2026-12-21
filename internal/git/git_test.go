package git_test

import (
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/git"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/testenv"
)

func TestMain(m *testing.M) {
	gittest.Isolate()
	os.Exit(m.Run())
}

func TestVerifyRefusesOptionsAndUnknownRefs(t *testing.T) {
	r := gittest.New(t)
	ctx := context.Background()
	for _, ref := range []string{"-x", "--output=/tmp/x", "nope"} {
		if _, err := git.Verify(ctx, r.Dir, ref); err == nil {
			t.Errorf("Verify(%q) = nil error", ref)
		}
	}
	sha, err := git.Verify(ctx, r.Dir, "main")
	if err != nil || len(sha) != 40 {
		t.Fatalf("Verify(main) = %q, %v; want a full id", sha, err)
	}
}

// HasCommit is false only when git says it has no such commit; when git
// cannot tell, it is an error.
func TestHasCommit(t *testing.T) {
	r := gittest.New(t)
	ctx := t.Context()
	sha := r.Git("rev-parse", "main")
	if has, err := git.HasCommit(ctx, r.Dir, sha); !has || err != nil {
		t.Errorf("HasCommit(main's head) = %t, %v", has, err)
	}
	if has, err := git.HasCommit(ctx, r.Dir, strings.Repeat("0", 40)); has || err != nil {
		t.Errorf("HasCommit(a commit git does not have) = %t, %v; want false, nil", has, err)
	}
	for name, c := range map[string]struct{ dir, sha string }{
		"outside a repository": {t.TempDir(), sha},
		"not a full id":        {r.Dir, sha[:7]},
		"an option":            {r.Dir, "--all"},
	} {
		if has, err := git.HasCommit(ctx, c.dir, c.sha); has || err == nil {
			t.Errorf("HasCommit %s = %t, %v; want an error", name, has, err)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if has, err := git.HasCommit(cancelled, r.Dir, sha); has || err == nil {
		t.Errorf("HasCommit when its context ended = %t, %v; want an error", has, err)
	}
}

// FindCommit resolves a commit, short or whole, to its full id. It is ""
// only when git says it has no such commit; when git cannot tell, as in a
// folder that is no repository or once its context ended, it is an error.
func TestFindCommit(t *testing.T) {
	r := gittest.New(t)
	ctx := t.Context()
	sha := r.Git("rev-parse", "main")
	for _, ref := range []string{sha, sha[:8], "main"} {
		if got, err := git.FindCommit(ctx, r.Dir, ref); got != sha || err != nil {
			t.Errorf("FindCommit(%s) = %q, %v; want %s", ref, got, err, sha)
		}
	}
	for _, ref := range []string{"0badc0de", strings.Repeat("0", 40), "nope"} {
		if got, err := git.FindCommit(ctx, r.Dir, ref); got != "" || err != nil {
			t.Errorf("FindCommit(%s, which git does not have) = %q, %v; want \"\", nil", ref, got, err)
		}
	}
	// a worktree whose git directory is gone
	gone := gittest.New(t)
	if err := os.RemoveAll(filepath.Join(gone.Dir, ".git")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gone.Dir, ".git"), []byte("gitdir: "+filepath.Join(t.TempDir(), "gone")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ dir, ref string }{
		"outside a repository":         {t.TempDir(), sha},
		"in a worktree whose git left": {gone.Dir, sha[:8]},
		"an option":                    {r.Dir, "--all"},
	} {
		if got, err := git.FindCommit(ctx, c.dir, c.ref); got != "" || err == nil {
			t.Errorf("FindCommit %s = %q, %v; want an error", name, got, err)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := git.FindCommit(cancelled, r.Dir, "0badc0de"); got != "" || err == nil {
		t.Errorf("FindCommit when its context ended = %q, %v; want an error", got, err)
	}
}

// CommitTime is when a commit was committed, its committer's time and not
// its author's, in UTC.
func TestCommitTime(t *testing.T) {
	r := gittest.New(t)
	t.Setenv("GIT_AUTHOR_DATE", "2026-11-01T08:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", "2026-11-11T22:00:00+02:00")
	sha := r.Commit("b.txt", "b\n", "dated")
	got, err := git.CommitTime(t.Context(), r.Dir, sha)
	if want := time.Date(2026, 11, 11, 20, 0, 0, 0, time.UTC); err != nil || !got.Equal(want) || got.Location() != time.UTC {
		t.Errorf("CommitTime = %v, %v; want %v", got, err, want)
	}
	for name, c := range map[string]struct{ dir, sha string }{
		"of a commit git does not have": {r.Dir, strings.Repeat("0", 40)},
		"outside a repository":          {t.TempDir(), sha},
		"not a full id":                 {r.Dir, sha[:8]},
		"an option":                     {r.Dir, "--all"},
	} {
		if got, err := git.CommitTime(t.Context(), c.dir, c.sha); err == nil {
			t.Errorf("CommitTime %s = %v, nil; want an error", name, got)
		}
	}
}

// HasFile tells whether a commit has a file at a path. It is false only
// when git says there is none there (no such path, a folder, a commit git
// does not have); when git cannot tell, it is an error.
func TestHasFile(t *testing.T) {
	r := gittest.New(t)
	ctx := t.Context()
	first := r.Git("rev-parse", "main")
	second := r.Commit("assets/environment/rocks kit.glb", "rocks", "rocks")
	for _, c := range []struct {
		rev, path string
		want      bool
	}{
		{second, "assets/environment/rocks kit.glb", true},
		{second[:8], "a.txt", true},
		{first, "assets/environment/rocks kit.glb", false},
		{second, "assets/environment", false},
		{second, "nope.glb", false},
		{strings.Repeat("0", 40), "a.txt", false},
	} {
		if got, err := git.HasFile(ctx, r.Dir, c.rev, c.path); got != c.want || err != nil {
			t.Errorf("HasFile(%s, %s) = %t, %v; want %t", c.rev, c.path, got, err, c.want)
		}
	}
	for name, c := range map[string]struct{ dir, rev, path string }{
		"outside a repository": {t.TempDir(), second, "a.txt"},
		"an option":            {r.Dir, "--all", "a.txt"},
		"a path of two lines":  {r.Dir, second, "a.txt\n" + second + ":a.txt"},
	} {
		if got, err := git.HasFile(ctx, c.dir, c.rev, c.path); got || err == nil {
			t.Errorf("HasFile %s = %t, %v; want an error", name, got, err)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := git.HasFile(cancelled, r.Dir, second, "a.txt"); got || err == nil {
		t.Errorf("HasFile when its context ended = %t, %v; want an error", got, err)
	}
}

// CatFile streams a file as a commit has it, more of it than a pipe holds
// at once; for a path the commit lacks, wait tells git's own message.
func TestCatFile(t *testing.T) {
	r := gittest.New(t)
	ctx := t.Context()
	kit := strings.Repeat("kit bytes\n", 100_000)
	sha := r.Commit("assets/environment/kit.glb", kit, "kit")
	r.Commit("assets/environment/kit.glb", "the kit changed", "change")
	out, wait, err := git.CatFile(ctx, r.Dir, sha, "assets/environment/kit.glb")
	if err != nil {
		t.Fatal(err)
	}
	got, readErr := io.ReadAll(out)
	out.Close()
	if err := wait(); err != nil || readErr != nil || string(got) != kit {
		t.Errorf("CatFile read %d bytes (%v), wait %v; want the %d bytes of the commit's kit", len(got), readErr, err, len(kit))
	}

	out, wait, err = git.CatFile(ctx, r.Dir, sha, "nope.glb")
	if err != nil {
		t.Fatal(err)
	}
	got, _ = io.ReadAll(out)
	out.Close()
	if err := wait(); len(got) != 0 || err == nil || !strings.Contains(err.Error(), "nope.glb") {
		t.Errorf("CatFile of a path the commit lacks read %q, wait %v; want nothing and git's message", got, err)
	}
	if _, _, err := git.CatFile(ctx, r.Dir, "--all", "a.txt"); err == nil || !strings.Contains(err.Error(), "not a ref") {
		t.Errorf("CatFile(--all) error = %v", err)
	}
}

func TestRefsStartingWithADashNeverReachGit(t *testing.T) {
	r := gittest.New(t)
	ctx := context.Background()
	if _, err := git.ShortSHA(ctx, r.Dir, "--all"); err == nil || !strings.Contains(err.Error(), "not a ref") {
		t.Errorf("ShortSHA(--all) error = %v", err)
	}
	if _, err := git.Diff(ctx, r.Dir, "main", "--output=x"); err == nil || !strings.Contains(err.Error(), "not a ref") {
		t.Errorf("Diff error = %v", err)
	}
	if _, err := git.Compare(ctx, r.Dir, "-p", "main"); err == nil || !strings.Contains(err.Error(), "not a ref") {
		t.Errorf("Compare error = %v", err)
	}
}

func TestDiffNamesNonASCIIFilesUnquoted(t *testing.T) {
	r := gittest.New(t)
	r.Git("checkout", "-q", "-b", "feat")
	r.Commit("tiedostö-ää.txt", "ä\n", "add")
	diff, err := git.Diff(context.Background(), r.Dir, "main", "feat")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diff, "diff --git a/tiedostö-ää.txt b/tiedostö-ää.txt") {
		t.Errorf("diff names the file quoted:\n%s", diff)
	}
}

func TestDiffIgnoresAnExternalDiffTool(t *testing.T) {
	testenv.SkipOnWindows(t, "fakes a diff tool with a POSIX shell script")
	r := gittest.New(t)
	r.Git("checkout", "-q", "-b", "feat")
	r.Commit("a.txt", "two\n", "change")
	tool := filepath.Join(t.TempDir(), "tool.sh")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\necho EXTERNAL DIFF TOOL OUTPUT\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.Git("config", "diff.external", tool)
	ctx := context.Background()
	diff, err := git.Diff(ctx, r.Dir, "main", "feat")
	if err != nil {
		t.Fatal(err)
	}
	c, err := git.Compare(ctx, r.Dir, "main", "feat")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{diff, c.Diff} {
		if strings.Contains(d, "EXTERNAL") || !strings.Contains(d, "+two") {
			t.Errorf("diff is not git's own:\n%s", d)
		}
	}
}

func TestDefaultBase(t *testing.T) {
	ctx := context.Background()
	r := gittest.New(t)
	if base, err := git.DefaultBase(ctx, r.Dir); err != nil || base != "main" {
		t.Errorf("with main: %q, %v", base, err)
	}
	r.Git("branch", "-m", "main", "master")
	if base, err := git.DefaultBase(ctx, r.Dir); err != nil || base != "master" {
		t.Errorf("with master: %q, %v", base, err)
	}
	r.Git("branch", "-m", "master", "trunk")
	if _, err := git.DefaultBase(ctx, r.Dir); err == nil || err.Error() != "no default branch found; pass --base" {
		t.Errorf("with neither: %v", err)
	}
	r.Git("update-ref", "refs/remotes/origin/trunk", "trunk")
	r.Git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	if base, err := git.DefaultBase(ctx, r.Dir); err != nil || base != "trunk" {
		t.Errorf("with origin/HEAD at trunk: %q, %v", base, err)
	}
	r.Git("checkout", "-q", "--detach")
	r.Git("branch", "-D", "trunk")
	if base, err := git.DefaultBase(ctx, r.Dir); err != nil || base != "origin/trunk" {
		t.Errorf("with origin/HEAD and no local trunk: %q, %v", base, err)
	}
}

// The default base is the default branch's local ref or its
// remote-tracking ref, whichever contains the other, and the local one when
// they diverged: a branch made from a main with unpushed commits is not
// shown with those commits as its own.
func TestDefaultBaseTakesTheRefThatContainsTheOther(t *testing.T) {
	ctx := context.Background()
	r := gittest.New(t)
	r.Git("update-ref", "refs/remotes/origin/main", "main")
	r.Git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	pushed := r.Git("rev-parse", "main")

	r.Commit("b.txt", "unpushed\n", "unpushed")
	if base, err := git.DefaultBase(ctx, r.Dir); err != nil || base != "main" {
		t.Errorf("local main ahead of origin/main: %q, %v, want main", base, err)
	}

	r.Git("update-ref", "refs/remotes/origin/main", "main")
	r.Git("reset", "-q", "--hard", pushed)
	if base, err := git.DefaultBase(ctx, r.Dir); err != nil || base != "origin/main" {
		t.Errorf("local main behind origin/main: %q, %v, want origin/main", base, err)
	}

	r.Commit("c.txt", "diverged\n", "diverged")
	if base, err := git.DefaultBase(ctx, r.Dir); err != nil || base != "main" {
		t.Errorf("local main and origin/main diverged: %q, %v, want main", base, err)
	}

	// without origin/HEAD, as after git remote add and a push, origin/main
	// still counts
	r.Git("symbolic-ref", "--delete", "refs/remotes/origin/HEAD")
	r.Git("reset", "-q", "--hard", pushed)
	if base, err := git.DefaultBase(ctx, r.Dir); err != nil || base != "origin/main" {
		t.Errorf("without origin/HEAD, main behind origin/main: %q, %v, want origin/main", base, err)
	}
}

func TestCompareTellsWhetherTheOldHeadIsStillAnAncestor(t *testing.T) {
	ctx := context.Background()
	r := gittest.New(t)
	r.Git("checkout", "-q", "-b", "feat")
	first := r.Commit("b.txt", "1\n", "first")
	second := r.Commit("b.txt", "2\n", "second")
	c, err := git.Compare(ctx, r.Dir, first, second)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Ancestor || len(c.Commits) != 1 || c.Commits[0].Subject != "second" || !strings.Contains(c.Diff, "+2") {
		t.Errorf("Compare(first, second) = %+v", c)
	}
	r.Git("commit", "-q", "--amend", "-m", "second, amended")
	amended := r.Git("rev-parse", "HEAD")
	if c, err = git.Compare(ctx, r.Dir, second, amended); err != nil {
		t.Fatal(err)
	}
	if c.Ancestor {
		t.Errorf("an amended commit's predecessor counts as its ancestor")
	}
}

func TestCommonDirOutlivesTheWorktree(t *testing.T) {
	ctx := context.Background()
	r := gittest.New(t)
	wt := filepath.Join(t.TempDir(), "wt")
	r.Git("worktree", "add", "-q", wt, "-b", "wt-branch")
	common, err := git.CommonDir(ctx, wt)
	if err != nil {
		t.Fatal(err)
	}
	r.Git("worktree", "remove", wt)
	if _, err := git.Verify(ctx, common, "wt-branch"); err != nil {
		t.Errorf("the shared git directory cannot read the branch: %v", err)
	}
}

func TestKeepRefRefsAndDeleteRefs(t *testing.T) {
	ctx := context.Background()
	r := gittest.New(t)
	first := r.Git("rev-parse", "HEAD")
	second := r.Commit("b.txt", "b\n", "second")
	for ref, sha := range map[string]string{"refs/spiffa/a/v1": first, "refs/spiffa/a/v2-1": second, "refs/spiffa/ab/v1": first} {
		if err := git.KeepRef(ctx, r.Dir, ref, sha); err != nil {
			t.Fatalf("KeepRef(%s): %v", ref, err)
		}
	}
	refs := func(prefix string) map[string]string {
		t.Helper()
		got, err := git.Refs(ctx, r.Dir, prefix)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got, want := refs("refs/spiffa/a/"), map[string]string{"refs/spiffa/a/v1": first, "refs/spiffa/a/v2-1": second}; !maps.Equal(got, want) {
		t.Errorf("Refs(refs/spiffa/a/) = %v, want %v", got, want)
	}
	if got := refs("refs/spiffa/none/"); len(got) != 0 {
		t.Errorf("Refs of a folder with none = %v", got)
	}
	// a ref moves when it is kept again
	if err := git.KeepRef(ctx, r.Dir, "refs/spiffa/a/v1", second); err != nil {
		t.Fatal(err)
	}
	if got := refs("refs/spiffa/a/")["refs/spiffa/a/v1"]; got != second {
		t.Errorf("after keeping it again, refs/spiffa/a/v1 = %s, want %s", got, second)
	}

	// Spiffa writes only under refs/spiffa/, only commit ids, and deletes only a
	// whole asset's folder of refs
	for _, c := range []struct{ ref, sha string }{
		{"refs/heads/main", first}, {"refs/spiffa", first}, {"refs/spiffa/a/v3", "main"}, {"refs/spiffa/a/v3", "-x"}, {"-x", first},
	} {
		if err := git.KeepRef(ctx, r.Dir, c.ref, c.sha); err == nil {
			t.Errorf("KeepRef(%s, %s) was allowed", c.ref, c.sha)
		}
	}
	for _, prefix := range []string{"refs/", "refs/heads/", "refs/spiffa/", "refs/spiffa/a", "-x/", "--all"} {
		if err := git.DeleteRefs(ctx, r.Dir, prefix); err == nil {
			t.Errorf("DeleteRefs(%s) was allowed", prefix)
		}
		if _, err := git.Refs(ctx, r.Dir, prefix); err == nil {
			t.Errorf("Refs(%s) was allowed", prefix)
		}
	}

	// packed refs go too, and refs of another asset whose name starts the same stay
	r.Git("pack-refs", "--all")
	if err := git.DeleteRefs(ctx, r.Dir, "refs/spiffa/a/"); err != nil {
		t.Fatal(err)
	}
	if got := r.Git("for-each-ref", "--format=%(refname)"); got != "refs/heads/main\nrefs/spiffa/ab/v1" {
		t.Errorf("refs after deleting refs/spiffa/a/:\n%s", got)
	}
	if err := git.DeleteRefs(ctx, r.Dir, "refs/spiffa/none/"); err != nil {
		t.Errorf("deleting no refs: %v", err)
	}
}

func TestSubjectsNewestFirstAtMostLimit(t *testing.T) {
	ctx := context.Background()
	r := gittest.New(t)
	base := r.Git("rev-parse", "HEAD")
	for _, subject := range []string{"one", "two", "three"} {
		r.Git("commit", "-q", "--allow-empty", "-m", subject)
	}
	head := r.Git("rev-parse", "HEAD")
	if got, err := git.Subjects(ctx, r.Dir, base, head, 2); err != nil || strings.Join(got, ",") != "three,two" {
		t.Errorf("Subjects(limit 2) = %q, %v", got, err)
	}
	if got, err := git.Subjects(ctx, r.Dir, head, head, 20); err != nil || len(got) != 0 {
		t.Errorf("Subjects of nothing new = %q, %v", got, err)
	}
	if _, err := git.Subjects(ctx, r.Dir, "--all", head, 20); err == nil {
		t.Error("Subjects(--all) was allowed")
	}
}

func TestASilentFailureNamesTheGitCommand(t *testing.T) {
	r := gittest.New(t)
	first := r.Git("rev-parse", "HEAD")
	second := r.Commit("b.txt", "b\n", "second")
	_, err := git.Run(context.Background(), r.Dir, "-c", "core.quotePath=false", "merge-base", "--is-ancestor", second, first)
	if err == nil || err.Error() != "git merge-base: exit status 1" {
		t.Errorf("error = %v", err)
	}
}

// git runs in the C locale, so that its messages are English whatever the
// user's language: a folder in no repository is that under German too.
func TestNotARepositoryInAnyLanguage(t *testing.T) {
	german := gittest.German(t)
	t.Setenv("PATH", german+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "de_DE.UTF-8")
	t.Setenv("LANGUAGE", "de:fi")
	outside := t.TempDir()
	// the fake speaks German in this environment
	out, _ := exec.Command("git", "-C", outside, "rev-parse", "--show-toplevel").CombinedOutput()
	if !strings.Contains(strings.ToLower(string(out)), "kein git-repository") {
		t.Fatalf("the German git says %q", out)
	}
	_, err := git.Toplevel(t.Context(), outside)
	if !git.IsNotRepository(err) {
		t.Errorf("Toplevel outside a repository, in German: %v; want git's not a git repository", err)
	}
	if _, err := git.CommonDir(t.Context(), gittest.New(t).Dir); err != nil {
		t.Errorf("CommonDir in a repository, in German: %v", err)
	}
}

// Head and Dirty note a profile folder's commit, branch and dirty flag.
// They take no lock and write no index in a checkout an agent works in
// (GIT_OPTIONAL_LOCKS=0), as git status's refresh of a touched file would.
// Dirty looks at the folder alone: a build is made of its files only.
func TestSourceNoteHeadAndDirty(t *testing.T) {
	r := gittest.New(t)
	ctx := t.Context()
	sha := r.Commit("render/build.mjs", "build\n", "render")
	folder := filepath.Join(r.Dir, "render")
	if commit, branch, err := git.Head(ctx, folder); commit != sha || branch != "main" || err != nil {
		t.Errorf("Head = %q, %q, %v, want %s on main", commit, branch, err, sha)
	}

	// a file touched with its bytes as they were: status would refresh the
	// index, and write it
	now, old := time.Now(), time.Now().Add(-time.Hour)
	index := filepath.Join(r.Dir, ".git", "index")
	build := filepath.Join(folder, "build.mjs")
	if err := errors.Join(os.Chtimes(build, now, now), os.Chtimes(index, old, old)); err != nil {
		t.Fatal(err)
	}
	if dirty, err := git.Dirty(ctx, folder); dirty || err != nil {
		t.Errorf("Dirty of a clean checkout = %t, %v", dirty, err)
	}
	if err := os.WriteFile(filepath.Join(r.Dir, "a.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if dirty, err := git.Dirty(ctx, folder); dirty || err != nil {
		t.Errorf("Dirty with a file changed outside the folder = %t, %v, want false", dirty, err)
	}
	if err := os.WriteFile(build, []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if dirty, err := git.Dirty(ctx, folder); !dirty || err != nil {
		t.Errorf("Dirty with a file changed in the folder = %t, %v", dirty, err)
	}
	if info, err := os.Stat(index); err != nil || !info.ModTime().Equal(old) {
		t.Errorf("the index after Head and Dirty: %v, %v, want it untouched since %v", info.ModTime(), err, old)
	}

	r.Git("checkout", "-q", "--detach")
	if commit, branch, err := git.Head(ctx, folder); commit != sha || branch != "HEAD" || err != nil {
		t.Errorf("Head detached = %q, %q, %v, want %s on HEAD", commit, branch, err, sha)
	}
	if _, _, err := git.Head(ctx, t.TempDir()); !git.IsNotRepository(err) {
		t.Errorf("Head outside a repository: %v", err)
	}
}

// TestDirtyCountsUntracked: a new file in the folder that git does not
// ignore is built, so the folder is dirty; the same file ignored is not.
func TestDirtyCountsUntracked(t *testing.T) {
	r := gittest.New(t)
	ctx := t.Context()
	r.Commit("render/build.mjs", "build\n", "render")
	folder := filepath.Join(r.Dir, "render")
	if err := os.WriteFile(filepath.Join(folder, "extra.mjs"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if dirty, err := git.Dirty(ctx, folder); !dirty || err != nil {
		t.Errorf("Dirty with an untracked file in the folder = %t, %v, want true", dirty, err)
	}
	r.Commit(".gitignore", "extra.mjs\n", "ignore")
	if dirty, err := git.Dirty(ctx, folder); dirty || err != nil {
		t.Errorf("Dirty with the file ignored = %t, %v, want false", dirty, err)
	}
}

// Worktrees lists the main worktree first, then the others with their short
// branches; a detached one has no branch, and one whose folder is gone is
// left out, before git prunes it and after.
func TestWorktreesMainFirstWithBranches(t *testing.T) {
	ctx := context.Background()
	r := gittest.New(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// git lists the other worktrees by their names, the folders' own
	wt, detached, gone := filepath.Join(dir, "wt"), filepath.Join(dir, "x-detached"), filepath.Join(dir, "gone")
	r.Git("worktree", "add", "-q", "-b", "feat/x", wt)
	r.Git("worktree", "add", "-q", "--detach", detached)
	r.Git("worktree", "add", "-q", "-b", "feat/gone", gone)
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	head := r.Git("rev-parse", "HEAD")
	want := []git.Worktree{{Path: r.Dir, Branch: "main", Head: head}, {Path: wt, Branch: "feat/x", Head: head},
		{Path: detached, Head: head, Detached: true}}
	for _, step := range []string{"before the prune", "after the prune"} {
		// from a worktree as from the main folder
		for _, from := range []string{r.Dir, wt} {
			got, err := git.Worktrees(ctx, from)
			if err != nil || !slices.Equal(got, want) {
				t.Errorf("Worktrees(%s) %s = %+v, %v; want %+v", from, step, got, err, want)
			}
		}
		r.Git("worktree", "prune")
	}
}

// PathLog lists the commits of a ref that change a path, oldest first,
// after since when given, and the newest ones when it cuts at limit.
func TestPathLogOldestFirstAndCut(t *testing.T) {
	ctx := t.Context()
	r := gittest.New(t)
	one := r.Commit("docs/plan.md", "one\n", "plan one")
	r.Commit("b.txt", "b\n", "not the plan")
	two := r.Commit("docs/plan.md", "two\n", "plan two")
	three := r.Commit("docs/plan.md", "three\n", "plan three")
	subjects := func(commits []git.Commit) []string {
		var out []string
		for _, c := range commits {
			out = append(out, c.SHA+" "+c.Subject)
		}
		return out
	}
	for name, c := range map[string]struct {
		since string
		limit int
		want  []string
	}{
		"all":         {"", 10, []string{one + " plan one", two + " plan two", three + " plan three"}},
		"cut":         {"", 2, []string{two + " plan two", three + " plan three"}},
		"after since": {one, 10, []string{two + " plan two", three + " plan three"}},
		"none after":  {three, 10, nil},
	} {
		got, err := git.PathLog(ctx, r.Dir, "main", "docs/plan.md", c.since, c.limit)
		if err != nil || !slices.Equal(subjects(got), c.want) {
			t.Errorf("PathLog %s = %q, %v; want %q", name, subjects(got), err, c.want)
		}
	}
	for _, ref := range [][2]string{{"-x", ""}, {"main", "--all"}} {
		if _, err := git.PathLog(ctx, r.Dir, ref[0], "docs/plan.md", ref[1], 10); err == nil {
			t.Errorf("PathLog(%q, since %q) = nil error", ref[0], ref[1])
		}
	}
}

// BlobID is the id of the file a commit has at a path, "" where it has none
// or a folder.
func TestBlobIDAbsent(t *testing.T) {
	ctx := t.Context()
	r := gittest.New(t)
	r.Commit("docs/plan.md", "one\n", "plan")
	want := r.Git("rev-parse", "HEAD:docs/plan.md")
	if got, err := git.BlobID(ctx, r.Dir, "HEAD", "docs/plan.md"); got != want || err != nil {
		t.Errorf("BlobID(docs/plan.md) = %q, %v; want %q", got, err, want)
	}
	for _, path := range []string{"docs/nope.md", "docs"} {
		if got, err := git.BlobID(ctx, r.Dir, "HEAD", path); got != "" || err != nil {
			t.Errorf("BlobID(%s) = %q, %v; want none", path, got, err)
		}
	}
	if _, err := git.BlobID(ctx, r.Dir, "--all", "docs/plan.md"); err == nil {
		t.Error("BlobID(--all) = nil error")
	}
}

// IsAncestor tells whether a commit is in another's history; Differs
// whether a checkout's file is not the commit's.
func TestIsAncestorAndDiffers(t *testing.T) {
	ctx := t.Context()
	r := gittest.New(t)
	first := r.Git("rev-parse", "HEAD")
	second := r.Commit("a.txt", "two\n", "two")
	if in, err := git.IsAncestor(ctx, r.Dir, first, second); !in || err != nil {
		t.Errorf("IsAncestor(first, second) = %t, %v", in, err)
	}
	if in, err := git.IsAncestor(ctx, r.Dir, second, first); in || err != nil {
		t.Errorf("IsAncestor(second, first) = %t, %v; want false", in, err)
	}
	if differs, err := git.Differs(ctx, r.Dir, "main", "a.txt"); differs || err != nil {
		t.Errorf("Differs of a committed file = %t, %v", differs, err)
	}
	if err := os.WriteFile(filepath.Join(r.Dir, "a.txt"), []byte("three\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if differs, err := git.Differs(ctx, r.Dir, "main", "a.txt"); !differs || err != nil {
		t.Errorf("Differs of a changed file = %t, %v", differs, err)
	}
}
