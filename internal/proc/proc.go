// Package proc runs a tool as a process tree that ends as a whole, on every
// OS: on Unix a process group, at nice 10 when asked, which on Linux the
// kernel can kill when the server dies; on Windows a job object, which ends
// with everything the tool started when its last handle closes, so with
// the server.
package proc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// Options are how a tree runs.
type Options struct {
	// Low runs the tool below normal priority: nice -n 10 on Unix, with
	// the nice found on the server's PATH (without one the tool runs at
	// normal priority); BELOW_NORMAL_PRIORITY_CLASS on Windows.
	Low bool
	// Group puts the tool in a process group of its own on Unix, so that
	// Terminate and Kill reach what it started.
	Group bool
	// DieWithParent has Linux kill the tool (SIGKILL) when the thread that
	// started it ends: the caller holds its OS thread
	// (runtime.LockOSThread) from Start until Wait returns. Other Unix
	// systems, macOS among them, get no such signal from proc.
	DieWithParent bool
}

// A Tree is a command and the processes it starts. On Windows every tree is
// a job that ends when its handle closes, and its command starts without a
// console window (CREATE_NO_WINDOW), whatever the Options say.
type Tree struct {
	cmd *exec.Cmd
	o   Options
	osTree
}

// Prepare makes cmd, not started yet, the root of a tree run as o says. It
// may rewrite cmd (Path and Args for nice) and sets its SysProcAttr; on
// Windows it makes the tree's job, which Close lets go of. Start the tree
// with its Start, not cmd's; Wait for it with cmd.Wait.
func Prepare(cmd *exec.Cmd, o Options) (*Tree, error) {
	if cmd.Process != nil {
		return nil, errors.New("proc: Prepare of a started command")
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	t := &Tree{cmd: cmd, o: o}
	if err := t.prepare(); err != nil {
		return nil, err
	}
	return t, nil
}

// Start starts the tree's command. On Windows the command starts
// suspended, joins the tree's job and only then runs, so that nothing it
// starts is ever outside the job; when it cannot join, it is killed and
// Start returns why.
func (t *Tree) Start() error { return t.start() }

// Terminate asks the tree to end: on Unix SIGTERM to the command, or to its
// group with Group; Windows has no such question, and ends the job. A tree
// that is gone is no error.
func (t *Tree) Terminate() error { return t.terminate() }

// Kill ends the tree now: on Unix SIGKILL to the command, or to its group
// with Group; on Windows it ends the job. A tree that is gone is no error.
func (t *Tree) Kill() error { return t.kill() }

// Close lets go of the tree: on Windows it closes the job's handle, which
// ends what is still in it; elsewhere it does nothing. Close a tree once
// cmd.Wait has returned, or once Start failed.
func (t *Tree) Close() error { return t.close() }

// Alive tells whether the process pid is running. On Unix a process that
// ended and that its parent has not waited for yet still counts.
func Alive(pid int) bool { return pid > 0 && alive(pid) }

// Program is the path of the program that the process pid runs. With it a
// process noted earlier is told from another that has its pid since.
func Program(pid int) (string, error) {
	if pid <= 0 || !alive(pid) {
		return "", os.ErrProcessDone
	}
	return program(pid)
}

// process is a process that runs, with its arguments as the system gives them
// (holds).
type process struct {
	pid  int
	line string
}

// HasArgs tells whether the process pid runs with args among its arguments,
// one after another. With arguments nobody else gives, they tell a program
// also behind a shim, under another program's path or in another process than
// the one started.
func HasArgs(pid int, args ...string) bool {
	if pid <= 0 || !alive(pid) {
		return false
	}
	line, err := arguments(pid)
	return err == nil && holds(line, args)
}

// WithArgs are the processes that run with args so (HasArgs).
func WithArgs(args ...string) ([]int, error) {
	all, err := processes()
	if err != nil {
		return nil, fmt.Errorf("listing the processes: %w", err)
	}
	var found []int
	for _, p := range all {
		if holds(p.line, args) {
			found = append(found, p.pid)
		}
	}
	return found, nil
}

// HasOpen tells whether the process pid, of this user, has the file at path
// open, by whatever name it opened it. Where that cannot be told it is false.
func HasOpen(pid int, path string) bool {
	info, err := os.Stat(path)
	return err == nil && hasOpen(pid, info, path)
}

// Runs tells whether the process pid, of this user, runs the program at path:
// that very file, and not one that was put in its place since. known is false
// where that cannot be told.
func Runs(pid int, path string) (same, known bool) {
	info, err := os.Stat(path)
	if err != nil || pid <= 0 || !alive(pid) {
		return false, false
	}
	return runs(pid, info)
}
