//go:build unix && !linux

package proc

import "syscall"

// dieWithParent does nothing: Unix systems other than Linux, macOS among
// them, get no parent-death signal from proc. What a killed server's builds
// left running, derive's stopLeftovers stops when the next server starts.
func dieWithParent(*syscall.SysProcAttr) {}
