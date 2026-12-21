package server

// remoteConns is the most connections the remote listener takes at once:
// Windows sets a process no limit on its sockets.
func remoteConns() int { return maxConns }
