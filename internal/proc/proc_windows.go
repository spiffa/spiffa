package proc

import (
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// osTree is the tree's job: a job object that kills what is in it when its
// last handle closes (JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE), so when Close
// is called or the server dies, and whose processes' children join it.
type osTree struct {
	mu  sync.Mutex
	job windows.Handle
	// ended is set by Terminate and Kill: a command that has not joined
	// the job yet is ended once it has, and never runs
	ended bool
}

// ntResumeProcess resumes every thread of a process started suspended.
var ntResumeProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")

func (t *Tree) prepare() error {
	a := t.cmd.SysProcAttr
	a.CreationFlags |= windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP
	if t.o.Low {
		a.CreationFlags |= windows.BELOW_NORMAL_PRIORITY_CLASS
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return fmt.Errorf("proc: making a job object: %w", err)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
		},
	}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(job)
		return fmt.Errorf("proc: setting up a job object: %w", err)
	}
	t.job = job
	return nil
}

func (t *Tree) start() error {
	if err := t.cmd.Start(); err != nil {
		return err
	}
	t.mu.Lock()
	err := t.join()
	t.mu.Unlock()
	if err != nil {
		// suspended, it has started nothing. Wait without the lock: cmd's
		// context watcher may be in its Cancel (Kill or Terminate), which
		// takes the lock, and Wait waits for that watcher.
		_ = t.cmd.Process.Kill()
		_ = t.cmd.Wait()
		return err
	}
	return nil
}

// join puts the started, suspended command in the tree's job, then resumes
// it; one ended before it joined is ended in the job instead.
func (t *Tree) join() error {
	pid := t.cmd.Process.Pid
	if t.job == 0 {
		return errors.New("proc: Start of a closed tree")
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.PROCESS_SUSPEND_RESUME, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("proc: opening process %d: %w", pid, err)
	}
	defer windows.CloseHandle(h)
	if err := windows.AssignProcessToJobObject(t.job, h); err != nil {
		return fmt.Errorf("proc: putting process %d in its job: %w", pid, err)
	}
	if t.ended {
		return t.endJob()
	}
	if status, _, _ := ntResumeProcess.Call(uintptr(h)); status != 0 {
		return fmt.Errorf("proc: resuming process %d: %w", pid, windows.NTStatus(status))
	}
	return nil
}

// terminate ends the job: Windows has no SIGTERM to ask with.
func (t *Tree) terminate() error { return t.kill() }

func (t *Tree) kill() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ended = true
	return t.endJob()
}

// endJob ends every process in the job, if it is still open; an empty job
// is no failure.
func (t *Tree) endJob() error {
	if t.job == 0 {
		return nil
	}
	if err := windows.TerminateJobObject(t.job, 1); err != nil {
		return fmt.Errorf("proc: ending a job: %w", err)
	}
	return nil
}

func (t *Tree) close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job == 0 {
		return nil
	}
	err := windows.CloseHandle(t.job)
	t.job = 0
	return err
}
