// Package git runs the git commands Spiffa reads branches with. The only
// thing it writes is refs under refs/spiffa/, which keep the commits of old
// code versions; it never touches branches, the index or the working tree.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Run runs git in dir and returns its output. A failure reads as git's own
// message, which names what went wrong.
func Run(ctx context.Context, dir string, args ...string) (string, error) {
	return run(ctx, dir, nil, args...)
}

// run is Run with stdin as git's input.
func run(ctx context.Context, dir string, stdin io.Reader, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = environ()
	cmd.Stdin = stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", errors.New(msg)
		}
		return "", fmt.Errorf("git %s: %w", subcommand(args), err)
	}
	return stdout.String(), nil
}

// environ is the environment every git command runs in. git runs in the C
// locale, so that its messages are English whatever the user's language
// (gettext ignores LANGUAGE under C), and IsNotRepository can tell them; and
// without optional locks, so that a read such as status never takes
// index.lock or writes a refreshed index in a checkout an agent works in.
func environ() []string {
	return append(os.Environ(), "LC_ALL=C", "GIT_OPTIONAL_LOCKS=0")
}

// subcommand is the git command args run, after any -c settings.
func subcommand(args []string) string {
	for len(args) > 2 && args[0] == "-c" {
		args = args[2:]
	}
	return args[0]
}

func trimmed(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := Run(ctx, dir, args...)
	return strings.TrimSpace(out), err
}

// checkRef refuses a ref git would read as an option.
func checkRef(ref string) error {
	if strings.HasPrefix(ref, "-") {
		return fmt.Errorf("not a ref: %s", ref)
	}
	return nil
}

// folder is trimmed for a path that git answers, as the system writes it:
// Git for Windows writes its paths with slashes, and Spiffa knows a folder
// by its path. However dir is spelled, git answers a folder's real name, the
// case of its letters on Windows included.
func folder(ctx context.Context, dir string, args ...string) (string, error) {
	path, err := trimmed(ctx, dir, args...)
	return filepath.FromSlash(path), err
}

// Toplevel is the root of the checkout dir is in.
func Toplevel(ctx context.Context, dir string) (string, error) {
	return folder(ctx, dir, "rev-parse", "--show-toplevel")
}

// IsNotRepository tells whether err is git saying that the folder it ran in
// is in no repository, in English, as run has git speak.
func IsNotRepository(err error) bool {
	return err != nil && strings.Contains(err.Error(), "not a git repository")
}

// CommonDir is the git directory a checkout shares with its worktrees. It
// still works after the worktree a review was opened in is removed.
func CommonDir(ctx context.Context, repo string) (string, error) {
	return folder(ctx, repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
}

// Verify returns the full id of the commit ref names.
func Verify(ctx context.Context, repo string, ref string) (string, error) {
	if err := checkRef(ref); err != nil {
		return "", err
	}
	sha, err := trimmed(ctx, repo, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil || sha == "" {
		return "", fmt.Errorf("unknown ref in %s: %s", repo, ref)
	}
	return sha, nil
}

// HasCommit tells whether git has the commit sha, given in full. It is
// false only when git says it has no such commit; when git cannot tell, as
// when it fails or runs out of time, it is an error.
func HasCommit(ctx context.Context, repo string, sha string) (bool, error) {
	if !fullSHA.MatchString(sha) {
		return false, fmt.Errorf("not a full commit id: %s", sha)
	}
	found, err := FindCommit(ctx, repo, sha)
	return found != "", err
}

// FindCommit is the full id of the commit ref names, short or whole, ""
// when git says it has no such commit; when git cannot tell, as when it
// fails or runs out of time, it is an error.
func FindCommit(ctx context.Context, repo string, ref string) (string, error) {
	if err := checkRef(ref); err != nil {
		return "", err
	}
	sha, err := trimmed(ctx, repo, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	// --quiet: no such commit is exit status 1 with nothing on stderr, which
	// Run then wraps
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 && ctx.Err() == nil {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return sha, nil
}

// CommitTime is when the commit sha, given in full, was committed: its
// committer's time, in UTC.
func CommitTime(ctx context.Context, repo string, sha string) (time.Time, error) {
	if !fullSHA.MatchString(sha) {
		return time.Time{}, fmt.Errorf("not a full commit id: %s", sha)
	}
	out, err := trimmed(ctx, repo, "log", "-1", "--no-show-signature", "--format=%ct", sha+"^{commit}", "--")
	if err != nil {
		return time.Time{}, err
	}
	seconds, err := strconv.ParseInt(out, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("the time of commit %s: %q is no time", sha, out)
	}
	return time.Unix(seconds, 0).UTC(), nil
}

// HasFile tells whether the commit rev has a file at path, a slash-separated
// path from the repository's root. It is false only when git says there is
// none there: no such path, a folder there, or no such commit; when git
// cannot tell, it is an error.
func HasFile(ctx context.Context, repo string, rev string, path string) (bool, error) {
	if err := checkRef(rev); err != nil {
		return false, err
	}
	name := rev + ":" + path
	if strings.ContainsAny(name, "\r\n") {
		return false, fmt.Errorf("not a path: %q", path)
	}
	// git answers each name it is given with "<name> missing" or the type
	// of the object it names
	out, err := run(ctx, repo, strings.NewReader(name+"\n"), "cat-file", "--batch-check=%(objecttype)")
	if err != nil {
		return false, err
	}
	switch answer := strings.TrimSuffix(out, "\n"); answer {
	case "blob":
		return true, nil
	case "tree", "commit", "tag", name + " missing":
		return false, nil
	default:
		return false, fmt.Errorf("git cat-file of %s: %q", name, answer)
	}
}

// CatFile streams the file at path, a slash-separated path from the
// repository's root, as the commit rev has it: read the stream to its end,
// then call wait, which tells whether git gave the whole file. For a path
// the commit lacks the stream is empty and wait gives git's message.
func CatFile(ctx context.Context, repo string, rev string, path string) (io.ReadCloser, func() error, error) {
	if err := checkRef(rev); err != nil {
		return nil, nil, err
	}
	// run buffers git's output; a file streams through a command of its own
	cmd := exec.CommandContext(ctx, "git", "-C", repo, "cat-file", "blob", rev+":"+path)
	cmd.Env = environ()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("git cat-file: %w", err)
	}
	wait := func() error {
		if err := cmd.Wait(); err != nil {
			if msg := strings.TrimSpace(stderr.String()); msg != "" {
				return errors.New(msg)
			}
			return fmt.Errorf("git cat-file: %w", err)
		}
		return nil
	}
	return out, wait, nil
}

// ShortSHA is the abbreviated id of the commit ref names.
func ShortSHA(ctx context.Context, repo string, ref string) (string, error) {
	if err := checkRef(ref); err != nil {
		return "", err
	}
	return trimmed(ctx, repo, "rev-parse", "--short", ref)
}

// HeadBranch is the branch HEAD names in repo, its default branch for a
// bare repository, even before the branch has a commit.
func HeadBranch(ctx context.Context, repo string) (string, error) {
	return trimmed(ctx, repo, "symbolic-ref", "--short", "HEAD")
}

// CurrentBranch is the checked-out branch, or HEAD when it is detached.
func CurrentBranch(ctx context.Context, repo string) (string, error) {
	return trimmed(ctx, repo, "rev-parse", "--abbrev-ref", "HEAD")
}

// DefaultBase is the default branch, origin's (origin/HEAD), else main or
// master: its local branch or origin's, whichever contains the other, and
// the local one when they diverged. So a branch made from a main with
// commits not pushed yet is not shown with them as its own, and one made
// from an origin/main that local main lags behind is not shown with
// origin's commits.
func DefaultBase(ctx context.Context, repo string) (string, error) {
	names := []string{"main", "master"}
	if ref, err := trimmed(ctx, repo, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		names = []string{strings.TrimPrefix(ref, "origin/")}
	}
	for _, name := range names {
		local, localErr := Verify(ctx, repo, "refs/heads/"+name)
		remote, remoteErr := Verify(ctx, repo, "refs/remotes/origin/"+name)
		switch {
		case localErr != nil && remoteErr != nil:
			continue
		case remoteErr != nil:
			return name, nil
		case localErr != nil:
			return "origin/" + name, nil
		case local != remote && ancestor(ctx, repo, local, remote):
			return "origin/" + name, nil
		default: // origin's is in the local one, or they diverged
			return name, nil
		}
	}
	return "", errors.New("no default branch found; pass --base")
}

// ancestor is IsAncestor with a failure read as no.
func ancestor(ctx context.Context, repo string, from string, to string) bool {
	in, _ := IsAncestor(ctx, repo, from, to)
	return in
}

// RefPrefix is the namespace of Spiffa's refs, the only refs it writes, as
// GitHub keeps refs/pull/: refs/spiffa/<asset id>/v<n> keeps the head of a
// code asset's version n from git's garbage collection.
const RefPrefix = "refs/spiffa/"

// fullSHA is a commit id in full, SHA-1 or SHA-256.
var fullSHA = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// KeepRef points ref, which must be under RefPrefix, at the commit sha,
// given in full, so git keeps that commit after a rebase, amend or squash.
func KeepRef(ctx context.Context, dir string, ref string, sha string) error {
	if !strings.HasPrefix(ref, RefPrefix) || ref == RefPrefix {
		return fmt.Errorf("not a Spiffa ref: %s", ref)
	}
	if !fullSHA.MatchString(sha) {
		return fmt.Errorf("not a full commit id: %s", sha)
	}
	_, err := Run(ctx, dir, "update-ref", ref, sha)
	return err
}

// Refs maps the refs in prefix, a folder of refs under RefPrefix such as
// refs/spiffa/<asset id>/, to the full ids they point to.
func Refs(ctx context.Context, dir string, prefix string) (map[string]string, error) {
	if err := checkFolder(prefix); err != nil {
		return nil, err
	}
	return listRefs(ctx, dir, prefix)
}

// DeleteRefs deletes every ref under prefix, a folder of refs under
// RefPrefix such as refs/spiffa/<asset id>/, in one transaction.
func DeleteRefs(ctx context.Context, dir string, prefix string) error {
	if err := checkFolder(prefix); err != nil {
		return err
	}
	refs, err := listRefs(ctx, dir, prefix)
	if err != nil || len(refs) == 0 {
		return err
	}
	var input strings.Builder
	for ref := range refs {
		input.WriteString("delete " + ref + "\n")
	}
	_, err = run(ctx, dir, strings.NewReader(input.String()), "update-ref", "--stdin")
	return err
}

// checkFolder refuses a prefix that is not a folder of Spiffa refs, such as
// refs/spiffa/<asset id>/: Spiffa reads and deletes no other refs.
func checkFolder(prefix string) error {
	name := strings.TrimPrefix(prefix, RefPrefix)
	if len(name) == len(prefix) || !strings.HasSuffix(name, "/") || strings.HasPrefix(name, "/") {
		return fmt.Errorf("not a folder of Spiffa refs: %s", prefix)
	}
	return nil
}

// listRefs maps the refs that match pattern, a full ref name or a folder of
// refs ending in '/', to the ids they point to.
func listRefs(ctx context.Context, dir string, pattern string) (map[string]string, error) {
	out, err := Run(ctx, dir, "for-each-ref", "--format=%(objectname) %(refname)", pattern)
	if err != nil {
		return nil, err
	}
	refs := map[string]string{}
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		if sha, ref, ok := strings.Cut(line, " "); ok {
			refs[ref] = sha
		}
	}
	return refs, nil
}

// IsBare tells whether dir is a bare repository: a git directory with no
// working tree of its own.
func IsBare(ctx context.Context, dir string) bool {
	out, err := trimmed(ctx, dir, "rev-parse", "--is-bare-repository")
	return err == nil && out == "true"
}
