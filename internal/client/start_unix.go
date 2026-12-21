//go:build unix

package client

import (
	"os/exec"
	"strconv"
	"syscall"
)

// startDetached starts cmd in a session of its own, so closing the
// terminal does not stop it.
func startDetached(cmd *exec.Cmd) (*exec.Cmd, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd, cmd.Start()
}

// stopCommand is the command that stops the process pid.
func stopCommand(pid int) string {
	return "kill " + strconv.Itoa(pid)
}
