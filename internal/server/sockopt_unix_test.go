//go:build unix

package server

import "syscall"

// shrinkRecvBuf makes the receive buffer of the socket fd as small as the
// system lets it be.
func shrinkRecvBuf(fd uintptr) error {
	return syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, 4096)
}
