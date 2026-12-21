// Package oserr tells the system's errors apart the same way on every OS.
package oserr

import (
	"errors"
	"syscall"
)

// NoSpace tells whether err, or what it wraps, is a write the system
// refused for want of room: no space left on the disk, or none left in the
// user's quota. A tool's words saying so are not. The portable ENOSPC and
// EDQUOT count on every OS, so that an error Spiffa itself makes with them
// says the same on Windows; there Windows' own codes count too.
func NoSpace(err error) bool {
	return isOneOf(err, noSpace)
}

// AddrInUse tells whether err, or what it wraps, is a listen the system
// refused because another socket holds the address: EADDRINUSE on Unix,
// WSAEADDRINUSE on Windows, which Go's syscall.EADDRINUSE does not match
// there. A tool's words saying so are not. As with NoSpace, the portable
// EADDRINUSE counts on every OS.
func AddrInUse(err error) bool {
	return isOneOf(err, addrInUse)
}

// isOneOf tells whether err, or what it wraps, is one of codes.
func isOneOf(err error, codes []syscall.Errno) bool {
	for _, code := range codes {
		if errors.Is(err, code) {
			return true
		}
	}
	return false
}
