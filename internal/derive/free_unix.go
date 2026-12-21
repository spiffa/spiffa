//go:build unix

package derive

import (
	"io/fs"
	"syscall"
)

// freeSpace is the room left on the disk of path for Spiffa's writes: the
// blocks a user who is not root may still take.
func freeSpace(path string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, &fs.PathError{Op: "statfs", Path: path, Err: err}
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}
