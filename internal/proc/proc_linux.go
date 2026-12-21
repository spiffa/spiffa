package proc

import "syscall"

// dieWithParent has the kernel kill the process (SIGKILL) when the thread
// that started it ends, which a Go thread may do before the program does
// (https://go.dev/issue/27505): the caller holds its thread until Wait.
func dieWithParent(a *syscall.SysProcAttr) { a.Pdeathsig = syscall.SIGKILL }
