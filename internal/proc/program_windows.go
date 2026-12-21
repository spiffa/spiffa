package proc

import (
	"os"

	"golang.org/x/sys/windows"
)

// runs goes by the path, as Windows keeps the file of a program that runs: one
// that another takes the place of has been renamed, and Windows names it so.
func runs(pid int, info os.FileInfo) (same, known bool) {
	path, err := program(pid)
	if err != nil {
		return false, false
	}
	running, err := os.Stat(path)
	return err == nil && os.SameFile(running, info), err == nil
}

func program(pid int) (string, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	name := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(name))
	if err := windows.QueryFullProcessImageName(h, 0, &name[0], &size); err != nil {
		return "", err
	}
	return windows.UTF16ToString(name[:size]), nil
}
