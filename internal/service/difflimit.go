package service

import (
	"strings"

	"github.com/spiffa/spiffa/internal/api"
)

const (
	// MaxPatch is the most a file's patch in a diff answer holds; a larger
	// one is left out, too big to show.
	MaxPatch = 1 << 20
	// MaxDiff is the most a diff answer holds; the files past it are left
	// out, too big to show.
	MaxDiff = 16 << 20
)

// capDiff is a git diff with the patches too big to show left out: a file's
// over maxPatch, and every file's past maxDiff in all. Each such file keeps
// its header, up to its first hunk, so the page lists it where it is, and is
// named in the list with the lines it adds and deletes. A diff within the
// limits is as it was.
func capDiff(diff string, maxPatch, maxDiff int) (string, []api.TooBigFile) {
	tooBig := []api.TooBigFile{}
	if len(diff) <= min(maxPatch, maxDiff) {
		return diff, tooBig
	}
	var out strings.Builder
	for i, file := range diffFiles(diff) {
		header, patch := splitHeader(file)
		if len(file) <= maxPatch && out.Len()+len(file) <= maxDiff {
			out.WriteString(file)
			continue
		}
		out.WriteString(header)
		added, deleted := countLines(patch)
		tooBig = append(tooBig, api.TooBigFile{Index: i, Added: added, Deleted: deleted})
	}
	return out.String(), tooBig
}

// diffFiles splits a git diff into its files, each from its "diff --git"
// line. A line of a patch never starts so, as its first character is ' ',
// '+', '-' or '\'.
func diffFiles(diff string) []string {
	var files []string
	start := 0
	for i := 0; i < len(diff); {
		end := strings.IndexByte(diff[i:], '\n')
		next := len(diff)
		if end >= 0 {
			next = i + end + 1
		}
		if i > start && strings.HasPrefix(diff[i:], "diff --git ") {
			files = append(files, diff[start:i])
			start = i
		}
		i = next
	}
	if start < len(diff) {
		files = append(files, diff[start:])
	}
	return files
}

// splitHeader splits a file of a diff into its header, the lines before its
// first hunk, and its patch, the hunks.
func splitHeader(file string) (header, patch string) {
	if strings.HasPrefix(file, "@@") {
		return "", file
	}
	if i := strings.Index(file, "\n@@"); i >= 0 {
		return file[:i+1], file[i+1:]
	}
	return file, ""
}

// countLines counts the lines a patch adds and deletes.
func countLines(patch string) (added, deleted int) {
	for line := range strings.Lines(patch) {
		switch line[0] {
		case '+':
			added++
		case '-':
			deleted++
		}
	}
	return added, deleted
}
