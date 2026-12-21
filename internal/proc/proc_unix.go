//go:build unix

package proc

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// osTree is nothing on Unix: the command's process and its group are the
// tree.
type osTree struct{}

func (t *Tree) prepare() error {
	a := t.cmd.SysProcAttr
	if t.o.Group {
		a.Setpgid = true
	}
	if t.o.DieWithParent {
		dieWithParent(a)
	}
	if t.o.Low {
		if nice, err := exec.LookPath("nice"); err == nil {
			// nice runs the tool by the path cmd would have, and gives it
			// its own arguments
			var args []string
			if len(t.cmd.Args) > 0 {
				args = t.cmd.Args[1:]
			}
			t.cmd.Args = append([]string{"nice", "-n", "10", t.cmd.Path}, args...)
			t.cmd.Path = nice
		}
	}
	return nil
}

func (t *Tree) start() error { return t.cmd.Start() }

func (t *Tree) terminate() error { return t.signal(syscall.SIGTERM) }

func (t *Tree) kill() error { return t.signal(syscall.SIGKILL) }

// signal sends sig to the tree's command, or to its group with Group; a
// tree that is gone, or never started, is no failure.
func (t *Tree) signal(sig syscall.Signal) error {
	p := t.cmd.Process
	if p == nil {
		return nil
	}
	if t.o.Group {
		if err := syscall.Kill(-p.Pid, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
		return nil
	}
	if err := p.Signal(sig); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return nil
}

func (t *Tree) close() error { return nil }
