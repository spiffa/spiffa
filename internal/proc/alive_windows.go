package proc

import (
	"errors"

	"golang.org/x/sys/windows"
)

// alive opens pid and asks whether it has ended: a process that ended but
// that a handle still holds can be opened. One that may not be opened, such
// as another user's, is there.
func alive(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	defer windows.CloseHandle(h)
	event, err := windows.WaitForSingleObject(h, 0)
	return err == nil && event == uint32(windows.WAIT_TIMEOUT)
}
