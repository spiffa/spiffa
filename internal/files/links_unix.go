//go:build unix

package files

import (
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

// Links is the number of names the file at path has, its hard links; a
// symlink at path is followed.
func Links(path string) (uint32, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return nlink(info)
}

// linkCount is the number of names the open file f has.
func linkCount(f *os.File) (uint32, error) {
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return nlink(info)
}

// nlink is the link count in info, of a file of this system.
func nlink(info fs.FileInfo) (uint32, error) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, fmt.Errorf("%s: no link count", info.Name())
	}
	return uint32(st.Nlink), nil
}
