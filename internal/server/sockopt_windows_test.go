package server

import "syscall"

// shrinkRecvBuf makes the receive buffer of the socket fd, a handle here,
// as small as the system lets it be.
func shrinkRecvBuf(fd uintptr) error {
	return syscall.SetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, 4096)
}
