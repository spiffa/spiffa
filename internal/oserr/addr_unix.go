//go:build unix

package oserr

import "syscall"

// addrInUse: the address is held by another socket.
var addrInUse = []syscall.Errno{syscall.EADDRINUSE}
