package git

import (
	"context"
	"path/filepath"
	"strings"
)

// Worktree is a checkout of a repository: its folder, the branch it is on
// ("" when detached) and its head commit.
type Worktree struct {
	Path, Branch, Head string
	Detached           bool
}

// Worktrees lists the checkouts of the repository dir is in, the main
// worktree first (git worktree list --porcelain). A bare repository and a
// worktree whose folder is gone (prunable) are left out.
func Worktrees(ctx context.Context, dir string) ([]Worktree, error) {
	out, err := Run(ctx, dir, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var list []Worktree
	for record := range strings.SplitSeq(out, "\n\n") {
		var w Worktree
		skip := false
		for line := range strings.SplitSeq(record, "\n") {
			key, value, _ := strings.Cut(line, " ")
			switch key {
			case "worktree":
				w.Path = filepath.FromSlash(value) // as folder has it
			case "HEAD":
				w.Head = value
			case "branch":
				w.Branch = strings.TrimPrefix(value, "refs/heads/")
			case "detached":
				w.Detached = true
			case "bare", "prunable":
				skip = true
			}
		}
		if w.Path != "" && !skip {
			list = append(list, w)
		}
	}
	return list, nil
}
