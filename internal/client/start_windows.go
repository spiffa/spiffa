package client

import (
	"errors"
	"os/exec"
	"strconv"
	"syscall"

	"golang.org/x/sys/windows"
)

// startDetached starts cmd detached from this console, and returns the one
// that started, which may be a copy of it: in a process group of its own, so
// this console's Ctrl+C does not reach it, with a console of its own that
// shows no window, which the tools it runs share, so none of them opens one
// either, and out of the job this process may run in (a terminal's, a
// task's), whose end would end it too. A job that does not let its processes
// break away refuses that with ERROR_ACCESS_DENIED; the server then starts in
// it.
func startDetached(cmd *exec.Cmd) (*exec.Cmd, error) {
	const flags = windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags | windows.CREATE_BREAKAWAY_FROM_JOB}
	err := cmd.Start()
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		// a Cmd starts once, even when its start failed
		cmd = &exec.Cmd{Path: cmd.Path, Args: cmd.Args, Env: cmd.Env, Dir: cmd.Dir,
			Stdin: cmd.Stdin, Stdout: cmd.Stdout, Stderr: cmd.Stderr, ExtraFiles: cmd.ExtraFiles,
			SysProcAttr: &syscall.SysProcAttr{CreationFlags: flags}}
		err = cmd.Start()
	}
	return cmd, err
}

// stopCommand is the command that stops the process pid.
func stopCommand(pid int) string {
	return "taskkill /PID " + strconv.Itoa(pid) + " /F"
}
