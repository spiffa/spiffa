//go:build unix

package install

import (
	"io/fs"
	"os"
	"syscall"
)

// groupOf is the group of the file that info is of, -1 for none known.
func groupOf(info fs.FileInfo) int {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return int(st.Gid)
	}
	return -1
}

// keepGroup gives the file at path the group of the file that info is of, as
// its mode may be for that group. A user may do so for a group of theirs; any
// other file keeps the user's own.
func keepGroup(path string, info fs.FileInfo) {
	if now, err := os.Stat(path); err == nil && groupOf(now) != groupOf(info) {
		_ = os.Chown(path, -1, groupOf(info))
	}
}
