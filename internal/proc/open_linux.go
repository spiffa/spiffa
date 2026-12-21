package proc

import (
	"os"
	"path/filepath"
	"strconv"
)

// hasOpen looks at the process's open files in /proc, each by the file itself.
func hasOpen(pid int, info os.FileInfo, _ string) bool {
	folder := "/proc/" + strconv.Itoa(pid) + "/fd"
	entries, err := os.ReadDir(folder)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if open, err := os.Stat(filepath.Join(folder, e.Name())); err == nil && os.SameFile(open, info) {
			return true
		}
	}
	return false
}
