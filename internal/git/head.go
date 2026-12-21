package git

import (
	"context"
	"strings"
)

// Head is the commit checked out in the checkout dir is in, in full, and
// its branch, HEAD when it is detached. Outside a repository its error is
// one IsNotRepository tells.
func Head(ctx context.Context, dir string) (commit, branch string, err error) {
	if branch, err = CurrentBranch(ctx, dir); err != nil {
		return "", "", err
	}
	if commit, err = trimmed(ctx, dir, "rev-parse", "--verify", "HEAD^{commit}"); err != nil {
		return "", "", err
	}
	return commit, branch, nil
}

// Dirty tells whether the folder dir, in a checkout, has changes to tracked
// files, staged or not, or files git does not track and does not ignore,
// which a build of the folder takes in too; changes elsewhere in the
// checkout do not count.
func Dirty(ctx context.Context, dir string) (bool, error) {
	out, err := Run(ctx, dir, "status", "--porcelain", "--untracked-files=normal", "--", ".")
	return strings.TrimSpace(out) != "", err
}
