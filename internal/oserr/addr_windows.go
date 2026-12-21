package oserr

import (
	"syscall"

	"golang.org/x/sys/windows"
)

// addrInUse: Go's own EADDRINUSE, which Windows never returns; the address
// held by another socket, as Winsock says it.
var addrInUse = []syscall.Errno{syscall.EADDRINUSE, windows.WSAEADDRINUSE}
