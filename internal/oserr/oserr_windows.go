package oserr

import (
	"syscall"

	"golang.org/x/sys/windows"
)

// noSpace: Go's own ENOSPC and EDQUOT, which Windows never returns; out
// of space, as a file system or a handle's write says it; over a quota.
var noSpace = []syscall.Errno{syscall.ENOSPC, syscall.EDQUOT,
	windows.ERROR_DISK_FULL, windows.ERROR_HANDLE_DISK_FULL, windows.ERROR_DISK_QUOTA_EXCEEDED}
