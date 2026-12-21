package proc

import (
	"os"
	"strconv"
	"strings"
)

// runs looks at the file itself, which /proc leads to also when it was removed
// or has another name.
func runs(pid int, info os.FileInfo) (same, known bool) {
	running, err := os.Stat("/proc/" + strconv.Itoa(pid) + "/exe")
	return err == nil && os.SameFile(running, info), err == nil
}

// program is what /proc names; the kernel marks a file that was replaced
// since as deleted.
func program(pid int) (string, error) {
	path, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
	return strings.TrimSuffix(path, " (deleted)"), err
}
