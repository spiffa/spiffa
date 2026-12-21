//go:build unix

package oserr

import "syscall"

// noSpace: out of space, over a quota.
var noSpace = []syscall.Errno{syscall.ENOSPC, syscall.EDQUOT}
