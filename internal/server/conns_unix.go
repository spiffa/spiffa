//go:build unix

package server

import "syscall"

// remoteConns is the most connections the remote listener takes at once:
// half the files this process may open.
func remoteConns() int {
	var files syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &files); err != nil {
		return maxConns
	}
	return int(min(max(uint64(files.Cur)/2, 1), maxConns))
}
