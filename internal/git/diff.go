package git

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Commit is one commit of a branch, as its id and subject: the
// abbreviated id from Log, the full one from PathLog.
type Commit struct {
	SHA     string `json:"sha"`
	Subject string `json:"subject"`
}

// Log lists the commits to has that from lacks, oldest first.
func Log(ctx context.Context, repo string, from string, to string) ([]Commit, error) {
	if err := checkRef(from); err != nil {
		return nil, err
	}
	if err := checkRef(to); err != nil {
		return nil, err
	}
	return commits(ctx, repo, from, to)
}

// commits is Log once both refs are checked.
func commits(ctx context.Context, repo string, from string, to string) ([]Commit, error) {
	log, err := Run(ctx, repo, "log", "--reverse", "--format=%h%x09%s", from+".."+to)
	if err != nil {
		return nil, err
	}
	return commitsOf(log), nil
}

// Subjects are the subjects of the commits to has that from lacks, newest
// first, at most limit of them.
func Subjects(ctx context.Context, repo string, from string, to string, limit int) ([]string, error) {
	if err := checkRef(from); err != nil {
		return nil, err
	}
	if err := checkRef(to); err != nil {
		return nil, err
	}
	log, err := trimmed(ctx, repo, "log", "--format=%s", "--max-count="+strconv.Itoa(limit), from+".."+to)
	if err != nil || log == "" {
		return nil, err
	}
	return strings.Split(log, "\n"), nil
}

func commitsOf(log string) []Commit {
	commits := []Commit{}
	for line := range strings.SplitSeq(strings.TrimSpace(log), "\n") {
		if line == "" {
			continue
		}
		sha, subject, _ := strings.Cut(line, "\t")
		commits = append(commits, Commit{SHA: sha, Subject: subject})
	}
	return commits
}

// diffArgs keep the output a unified diff of the files as they are, which the
// page can parse: a user's diff.external would replace it, a textconv
// driver would show its own text instead of the lines, and quoted paths
// would mangle non-ASCII names.
var diffArgs = []string{"-c", "core.quotePath=false", "diff", "-M", "--no-color", "--no-ext-diff", "--no-textconv"}

// ErrNoMergeBase is Diff's error for a base and a head that share no
// history, such as an orphan branch's: head never left base.
var ErrNoMergeBase = errors.New("the commits share no history")

// Diff is the change head makes since it left base; ErrNoMergeBase when
// they share no history.
func Diff(ctx context.Context, repo string, base string, head string) (string, error) {
	if err := checkRef(base); err != nil {
		return "", err
	}
	if err := checkRef(head); err != nil {
		return "", err
	}
	diff, err := Run(ctx, repo, slices.Concat(diffArgs, []string{base + "..." + head})...)
	// run has git speak English
	if err != nil && strings.HasSuffix(err.Error(), ": no merge base") {
		return "", fmt.Errorf("%w: %v", ErrNoMergeBase, err)
	}
	return diff, err
}

// SharesHistory tells whether the commits a and b have a common ancestor,
// as an orphan branch has with no other. When git cannot tell, as when it
// fails or runs out of time, it is an error.
func SharesHistory(ctx context.Context, repo string, a string, b string) (bool, error) {
	_, err := MergeBase(ctx, repo, a, b)
	if errors.Is(err, ErrNoMergeBase) {
		return false, nil
	}
	return err == nil, err
}

// MergeBase is the commit where head left base, the old side of Diff: their
// best common ancestor; ErrNoMergeBase when they share no history.
func MergeBase(ctx context.Context, repo string, base string, head string) (string, error) {
	if err := checkRef(base); err != nil {
		return "", err
	}
	if err := checkRef(head); err != nil {
		return "", err
	}
	sha, err := trimmed(ctx, repo, "merge-base", base, head)
	// no common ancestor is exit status 1 with nothing on stderr
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 && ctx.Err() == nil {
		return "", ErrNoMergeBase
	}
	return sha, err
}

// Comparison is what changed from one commit to another.
type Comparison struct {
	Diff string
	// Commits are the commits to has that from lacks.
	Commits []Commit
	// Ancestor tells whether from is still in to's history; it is not after a rebase.
	Ancestor bool
}

// Compare diffs from against to. Both must be commit ids or refs.
func Compare(ctx context.Context, repo string, from string, to string) (Comparison, error) {
	if err := checkRef(from); err != nil {
		return Comparison{}, err
	}
	if err := checkRef(to); err != nil {
		return Comparison{}, err
	}
	var c Comparison
	errs := make([]error, 2)
	var wg sync.WaitGroup
	wg.Go(func() { c.Diff, errs[0] = Run(ctx, repo, slices.Concat(diffArgs, []string{from, to})...) })
	wg.Go(func() { c.Commits, errs[1] = commits(ctx, repo, from, to) })
	wg.Go(func() {
		_, err := Run(ctx, repo, "merge-base", "--is-ancestor", from, to)
		c.Ancestor = err == nil
	})
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return Comparison{}, err
		}
	}
	return c, nil
}

// PathLog lists the commits of ref that change the file at path, a
// slash-separated path from the repository's root, oldest first: those
// after since when it is given, and at most limit of them, the newest ones
// when it cuts. Each has its full id. A commit that deletes or renames the
// file changes it too.
func PathLog(ctx context.Context, repo string, ref string, path string, since string, limit int) ([]Commit, error) {
	if err := checkRef(ref); err != nil {
		return nil, err
	}
	if err := checkRef(since); err != nil {
		return nil, err
	}
	commits := ref
	if since != "" {
		commits = since + ".." + ref
	}
	log, err := Run(ctx, repo, "log", "--no-show-signature", "--format=%H%x09%s", "--max-count="+strconv.Itoa(limit), commits, "--", ":(literal)"+path)
	if err != nil {
		return nil, err
	}
	out := commitsOf(log)
	slices.Reverse(out) // git lists the newest first
	return out, nil
}

// BlobID is the id of the file the commit rev has at path, a
// slash-separated path from the repository's root, "" when it has none
// there, or a folder; when git cannot tell, it is an error.
func BlobID(ctx context.Context, repo string, rev string, path string) (string, error) {
	if err := checkRef(rev); err != nil {
		return "", err
	}
	name := rev + ":" + path
	if strings.ContainsAny(name, "\r\n") {
		return "", fmt.Errorf("not a path: %q", path)
	}
	// git answers each name with "<name> missing", or the type and id of
	// the object it names
	out, err := run(ctx, repo, strings.NewReader(name+"\n"), "cat-file", "--batch-check=%(objecttype) %(objectname)")
	if err != nil {
		return "", err
	}
	answer := strings.TrimSuffix(out, "\n")
	if answer == name+" missing" {
		return "", nil
	}
	kind, id, ok := strings.Cut(answer, " ")
	switch {
	case ok && kind == "blob" && fullSHA.MatchString(id):
		return id, nil
	case ok && (kind == "tree" || kind == "commit"):
		return "", nil
	}
	return "", fmt.Errorf("git cat-file of %s: %q", name, answer)
}

// IsAncestor tells whether the commit from is in to's history, as it is no
// longer once to's branch was rebased past it; when git cannot tell, it is
// an error.
func IsAncestor(ctx context.Context, repo string, from string, to string) (bool, error) {
	if err := checkRef(from); err != nil {
		return false, err
	}
	if err := checkRef(to); err != nil {
		return false, err
	}
	_, err := Run(ctx, repo, "merge-base", "--is-ancestor", from, to)
	// not an ancestor is exit status 1 with nothing on stderr
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 && ctx.Err() == nil {
		return false, nil
	}
	return err == nil, err
}

// Differs tells whether the file at path, a slash-separated path from the
// root of the checkout dir, differs from the one the commit rev has there,
// as a change not committed yet does.
func Differs(ctx context.Context, dir string, rev string, path string) (bool, error) {
	if err := checkRef(rev); err != nil {
		return false, err
	}
	// --quiet: a difference is exit status 1 with nothing on stderr
	_, err := Run(ctx, dir, "diff", "--quiet", "--no-ext-diff", "--no-textconv", rev, "--", ":(top,literal)"+path)
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 && ctx.Err() == nil {
		return true, nil
	}
	return false, err
}
