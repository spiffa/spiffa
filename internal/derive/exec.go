package derive

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spiffa/spiffa/internal/proc"
)

// ExecOptions are how Exec runs a tool.
type ExecOptions struct {
	// Dir is the tool's working folder; "" is the server's. A job's is its
	// own folder (Job.ExecOptions).
	Dir string
	// TmpDir and Path, when given, replace TMPDIR (on Windows TMP and TEMP
	// too, which its programs read) and PATH.
	TmpDir, Path string
	// Env is added to the server's environment after TMPDIR and PATH.
	Env []string
	// NoSpiffaEnv leaves the server's own variables, SPIFFA_*, out of the
	// tool's environment: a profile's build gets none, so that no renderer
	// comes to depend on Spiffa.
	NoSpiffaEnv bool
	// Stdout and Stderr, when given, get what the tool writes; nil keeps it:
	// Exec returns stdout, and its error the end of stderr.
	Stdout, Stderr io.Writer
}

const (
	// stderrTail is how much of a tool's stderr its error carries, from the
	// end, where a tool says what went wrong.
	stderrTail = 4096
	// waitDelay is how long Exec waits, once a tool is killed, for it to
	// end, and once it ended and its group was killed, for what holds its
	// output to let go of it, such as a process that left the group.
	waitDelay = 5 * time.Second
)

// Exec runs the tool name with args below normal priority as a process
// tree (proc: nice 10 and a process group of its own on Unix, a job on
// Windows), with the server's environment (npm and git need HOME), without
// SPIFFA_* when o.NoSpiffaEnv says so, and TMPDIR, PATH and Env as o gives
// them. name is found on o.Path, else on the server's PATH (proc.LookPathIn,
// PATHEXT on Windows); a name with a folder in it is o.Dir's when it is
// not absolute. A tool not found fails at once, not Transient; that failure, and
// the one of a program that the system does not start, are a missingTool. Exec
// returns what the tool wrote to stdout, unless o.Stdout takes it. A failure's
// error names the tool, says why, and ends with the last 4096 bytes of
// stderr, also when o.Stderr takes it. A write into o.Stdout or o.Stderr
// that fails, such as on a full disk, fails the tool with the write's
// error; what the tool writes after it is read and dropped.
//
// When the tool ends, or ctx ends before it, the whole tree is killed, as a
// browser starts processes of its own and a tool may leave one running. A
// killed server's tool is killed with it on Linux (Pdeathsig) and on
// Windows (the job); on macOS it runs on until it ends. A tool that ran out
// of time or was killed by a signal is a Transient failure.
func Exec(ctx context.Context, o ExecOptions, name string, args ...string) ([]byte, error) {
	lookFor := name
	if o.Dir != "" && filepath.Base(name) != name && !filepath.IsAbs(name) {
		lookFor = filepath.Join(o.Dir, name)
	}
	path, err := proc.LookPathIn(lookFor, cmp.Or(o.Path, os.Getenv("PATH")))
	if err != nil {
		return nil, missingTool{fmt.Errorf("%s: %w", filepath.Base(name), err)}
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = o.Dir
	// for a key given twice, exec uses the last
	cmd.Env = os.Environ()
	if o.NoSpiffaEnv {
		cmd.Env = slices.DeleteFunc(cmd.Env, func(kv string) bool { return strings.HasPrefix(kv, "SPIFFA_") })
	}
	if o.TmpDir != "" {
		cmd.Env = append(cmd.Env, "TMPDIR="+o.TmpDir)
		if runtime.GOOS == "windows" {
			cmd.Env = append(cmd.Env, "TMP="+o.TmpDir, "TEMP="+o.TmpDir)
		}
	}
	if o.Path != "" {
		cmd.Env = append(cmd.Env, "PATH="+o.Path)
	}
	cmd.Env = append(cmd.Env, o.Env...)
	tree, err := proc.Prepare(cmd, proc.Options{Low: true, Group: true, DieWithParent: true})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(name), err)
	}
	defer tree.Close()
	cmd.Cancel = tree.Kill
	cmd.WaitDelay = waitDelay

	// one Write at a time into the caller's writers, which may be one log
	var mu sync.Mutex
	var stdout bytes.Buffer
	var toStdout io.Writer = &stdout
	if o.Stdout != nil {
		toStdout = &lockedWriter{mu: &mu, w: o.Stdout}
	}
	tail := &tailWriter{max: stderrTail}
	var toStderr io.Writer = tail
	if o.Stderr != nil {
		toStderr = &lockedWriter{mu: &mu, w: io.MultiWriter(o.Stderr, tail)}
	}
	output, err := newPipes(toStdout, toStderr)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(name), err)
	}
	cmd.Stdout, cmd.Stderr = output.writeEnds[0], output.writeEnds[1]

	// Linux sends Pdeathsig when the thread that started the tool ends,
	// which a Go thread may do before the server does
	// (https://go.dev/issue/27505); this one lives until the tool has ended.
	runtime.LockOSThread()
	err = tree.Start()
	output.started()
	ran := err == nil
	if ran {
		err = cmd.Wait()
	}
	runtime.UnlockOSThread()
	// what the tool left running ends with it, and lets go of its output
	_ = tree.Kill()
	output.wait(waitDelay)

	var out []byte
	if o.Stdout == nil {
		out = stdout.Bytes()
	}
	written := output.writeErr()
	if err == nil && written != nil {
		// such as a full disk's ENOSPC, which noRoom finds
		return out, fmt.Errorf("%s: writing its output: %w", filepath.Base(name), written)
	}
	if err == nil {
		return out, nil
	}
	why := err
	if ctx.Err() != nil {
		why = ctx.Err()
	}
	err = fmt.Errorf("%s: %w", filepath.Base(name), why)
	if said := strings.TrimSpace(string(tail.buf)); said != "" {
		err = fmt.Errorf("%w: %s", err, said)
	}
	if written != nil {
		err = fmt.Errorf("%w; writing its output: %w", err, written)
	}
	if ctx.Err() != nil || signaled(why) {
		return out, Transient(err)
	}
	if !ran {
		return out, missingTool{err}
	}
	return out, err
}

// pipes carry a tool's stdout and stderr into writers of Exec's. They are
// Exec's own, not exec's: exec's Wait waits for whatever holds its pipes
// open, a process the tool left running included, while Exec kills the
// tool's tree as soon as the tool has ended.
type pipes struct {
	readEnds, writeEnds []*os.File
	copied              sync.WaitGroup
	// failed is each pipe's writer's first failed write
	failed []error
}

// newPipes are a pipe into each of dst, copied from as long as their
// write ends are open. Once a writer fails, such as a file on a full disk,
// its pipe is still read, into nothing, so that the tool is never left
// blocked on a pipe nobody reads; writeErr says how it failed.
func newPipes(dst ...io.Writer) (*pipes, error) {
	p := &pipes{failed: make([]error, len(dst))}
	for i, w := range dst {
		r, wEnd, err := os.Pipe()
		if err != nil {
			p.started()
			p.wait(0)
			return nil, err
		}
		p.readEnds, p.writeEnds = append(p.readEnds, r), append(p.writeEnds, wEnd)
		p.copied.Go(func() {
			to := &failedWriter{w: w}
			_, _ = io.Copy(to, r)
			if to.err != nil {
				p.failed[i] = to.err
				_, _ = io.Copy(io.Discard, r)
			}
		})
	}
	return p, nil
}

// writeErr is the first failed write into a pipe's writer, once wait has
// returned; nil when none failed.
func (p *pipes) writeErr() error {
	for _, err := range p.failed {
		if err != nil {
			return err
		}
	}
	return nil
}

// failedWriter writes to w and keeps its first failure, a short write
// included.
type failedWriter struct {
	w   io.Writer
	err error
}

func (f *failedWriter) Write(b []byte) (int, error) {
	n, err := f.w.Write(b)
	if err == nil && n < len(b) {
		err = io.ErrShortWrite
	}
	if err != nil {
		f.err = err
	}
	return n, err
}

// started closes Spiffa's write ends once the tool has its own, or did not
// start: a pipe ends when the tool and all it started have let go of it.
func (p *pipes) started() {
	for _, w := range p.writeEnds {
		_ = w.Close()
	}
}

// wait waits up to d for the pipes to end, then stops reading them.
func (p *pipes) wait(d time.Duration) {
	copied := make(chan struct{})
	go func() {
		p.copied.Wait()
		close(copied)
	}()
	select {
	case <-copied:
	case <-time.After(d):
		for _, r := range p.readEnds {
			_ = r.SetReadDeadline(time.Now())
		}
		<-copied
	}
	for _, r := range p.readEnds {
		_ = r.Close()
	}
}

// signaled tells whether err is a process's end by a signal, such as the
// kernel's SIGKILL when memory runs out.
func signaled(err error) bool {
	exit, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		return false
	}
	status, ok := exit.Sys().(syscall.WaitStatus)
	return ok && status.Signaled()
}

// Transient marks err as worth one more try: a tool that ran out of time or
// was killed by a signal may not be again. Every other failure is
// deterministic, and fails its derived file until it is retried.
// Transient(nil) is nil.
func Transient(err error) error {
	if err == nil {
		return nil
	}
	return transientError{err}
}

type transientError struct{ err error }

func (e transientError) Error() string { return e.err.Error() }
func (e transientError) Unwrap() error { return e.err }

// isTransient tells whether err is marked Transient.
func isTransient(err error) bool {
	_, ok := errors.AsType[transientError](err)
	return ok
}

// tailWriter keeps the last max bytes written to it.
type tailWriter struct {
	max int
	buf []byte
}

func (t *tailWriter) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) > t.max {
		p = p[len(p)-t.max:]
	}
	if over := len(t.buf) + len(p) - t.max; over > 0 {
		t.buf = t.buf[:copy(t.buf, t.buf[over:])]
	}
	t.buf = append(t.buf, p...)
	return n, nil
}

// lockedWriter writes to w under mu.
type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}
