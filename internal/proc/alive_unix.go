//go:build unix

package proc

import (
	"errors"
	"syscall"
)

// alive asks the kernel to signal pid with no signal: EPERM is a process
// of another user's, which is there.
func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
