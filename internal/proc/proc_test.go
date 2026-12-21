package proc_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/testenv"
)

func TestMain(m *testing.M) {
	testenv.Dispatch(map[string]func(args []string) int{
		"sleeper":   sleeper,
		"waiter":    func([]string) int { time.Sleep(time.Minute); return 0 },
		"parent":    parent,
		"nicevalue": nicevalue,
		"trap":      trap,
		"holder":    holder,
	})
	os.Exit(m.Run())
}

// sleeper PIDFILE writes its PID to PIDFILE and sleeps 60 s.
func sleeper(args []string) int {
	if err := writePID(args[0], os.Getpid()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	time.Sleep(time.Minute)
	return 0
}

// parent PIDFILE starts the sleeper from its own folder as a child, writes
// the child's PID to PIDFILE and sleeps 60 s.
func parent(args []string) int {
	child := exec.Command(beside("sleeper"), args[0]+".sleeper")
	if err := child.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := writePID(args[0], child.Process.Pid); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	time.Sleep(time.Minute)
	return 0
}

// nicevalue prints its own niceness on Unix, its priority class on Windows.
func nicevalue([]string) int {
	p, err := ownPriority()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(p)
	return 0
}

// trap TERMFILE READYFILE writes its PID to READYFILE once it listens for
// SIGTERM, and on SIGTERM writes TERMFILE and exits 0. Windows has no
// SIGTERM to send it: there it only sleeps 60 s.
func trap(args []string) int {
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM)
	if err := writePID(args[1], os.Getpid()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	select {
	case <-term:
		if err := os.WriteFile(args[0], []byte("terminated"), 0o644); err != nil {
			return 1
		}
		return 0
	case <-time.After(time.Minute):
		return 1
	}
}

// holder PIDFILE starts the sleeper from its own folder as a tree that dies
// with it, writes the sleeper's PID to PIDFILE and sleeps 60 s, on the
// thread that started the sleeper.
func holder(args []string) int {
	runtime.LockOSThread()
	cmd := exec.Command(beside("sleeper"), args[0]+".sleeper")
	tree, err := proc.Prepare(cmd, proc.Options{DieWithParent: true})
	if err == nil {
		err = tree.Start()
	}
	if err == nil {
		err = writePID(args[0], cmd.Process.Pid)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	time.Sleep(time.Minute)
	return 0
}

// beside is the path of the fake program name in this program's folder.
func beside(name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(filepath.Dir(os.Args[0]), name)
}

// writePID writes pid to path whole: a reader never sees part of it.
func writePID(path string, pid int) error {
	if err := os.WriteFile(path+".tmp", []byte(strconv.Itoa(pid)), 0o644); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// pidIn waits for a fake to write a PID to path, and returns it.
func pidIn(t *testing.T, path string) int {
	t.Helper()
	var pid int
	within(t, 10*time.Second, "a PID in "+path, func() bool {
		data, _ := os.ReadFile(path)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		return pid > 0
	})
	return pid
}

// within fails the test unless ok becomes true within d.
func within(t *testing.T, d time.Duration, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(d); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("no %s within %s", what, d)
		}
	}
}

// started prepares and starts cmd as a tree with o, and ends the tree when
// the test does. Its Wait runs at once; done says when it returned.
func started(t *testing.T, cmd *exec.Cmd, o proc.Options) (tree *proc.Tree, done chan error) {
	t.Helper()
	tree, err := proc.Prepare(cmd, o)
	if err != nil {
		t.Fatal(err)
	}
	if err := tree.Start(); err != nil {
		_ = tree.Close()
		t.Fatal(err)
	}
	done = make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = tree.Kill()
		<-done
		_ = tree.Close()
	})
	return tree, done
}

// waited is what Wait returned, within 5 s.
func waited(t *testing.T, done chan error) error {
	t.Helper()
	select {
	case err := <-done:
		done <- err // for the cleanup
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("the program did not end within 5 s")
		return nil
	}
}

func TestKillEndsTheWholeTree(t *testing.T) {
	dir := t.TempDir()
	testenv.FakeProgram(t, dir, "sleeper")
	cmd := exec.Command(testenv.FakeProgram(t, dir, "parent"), filepath.Join(dir, "child.pid"))
	tree, done := started(t, cmd, proc.Options{Group: true})
	parentPID, childPID := cmd.Process.Pid, pidIn(t, filepath.Join(dir, "child.pid"))
	if !proc.Alive(parentPID) || !proc.Alive(childPID) {
		t.Fatalf("parent alive %v, child alive %v; want both", proc.Alive(parentPID), proc.Alive(childPID))
	}

	if err := tree.Kill(); err != nil {
		t.Fatal(err)
	}
	waited(t, done)
	within(t, 5*time.Second, "end of the parent and its child", func() bool {
		return !proc.Alive(parentPID) && !proc.Alive(childPID)
	})
	if err := tree.Kill(); err != nil {
		t.Errorf("Kill of an ended tree: %v, want nil", err)
	}
}

func TestLowRunsBelowNormal(t *testing.T) {
	want := lowPriority(t)
	cmd := exec.Command(testenv.FakeProgram(t, t.TempDir(), "nicevalue"))
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	_, done := started(t, cmd, proc.Options{Low: true})
	if err := waited(t, done); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	if got := strings.TrimSpace(out.String()); got != want {
		t.Errorf("priority %s, want %s", got, want)
	}
}

func TestTerminateAsks(t *testing.T) {
	for _, o := range []proc.Options{{}, {Group: true}} {
		t.Run(fmt.Sprintf("group=%v", o.Group), func(t *testing.T) {
			dir := t.TempDir()
			term, ready := filepath.Join(dir, "terminated"), filepath.Join(dir, "ready")
			cmd := exec.Command(testenv.FakeProgram(t, dir, "trap"), term, ready)
			tree, done := started(t, cmd, o)
			pid := pidIn(t, ready)

			if err := tree.Terminate(); err != nil {
				t.Fatal(err)
			}
			err := waited(t, done)
			if runtime.GOOS == "windows" {
				within(t, 5*time.Second, "end of the program", func() bool { return !proc.Alive(pid) })
				return
			}
			if err != nil {
				t.Fatalf("the program ended with %v, want exit 0 from its SIGTERM handler", err)
			}
			if _, err := os.Stat(term); err != nil {
				t.Errorf("the program was not asked to end: %v", err)
			}
		})
	}
}

func TestTreeDiesWithParent(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		t.Skip("no parent-death signal here (macOS has none); leftovers are stopped by stopLeftovers")
	}
	dir := t.TempDir()
	testenv.FakeProgram(t, dir, "sleeper")
	holder := exec.Command(testenv.FakeProgram(t, dir, "holder"), filepath.Join(dir, "grandchild.pid"))
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = holder.Process.Kill()
		_ = holder.Wait()
	})
	grandchild := pidIn(t, filepath.Join(dir, "grandchild.pid"))
	if !proc.Alive(grandchild) {
		t.Fatal("the grandchild is not running")
	}

	if err := holder.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = holder.Wait()
	within(t, 5*time.Second, "end of the grandchild", func() bool { return !proc.Alive(grandchild) })
}

func TestLookPathInUsesOnlyTheGivenPath(t *testing.T) {
	a := t.TempDir()
	want := testenv.FakeProgram(t, a, "tool")
	t.Setenv("PATH", t.TempDir())
	if got, err := proc.LookPathIn("tool", a); err != nil || got != want {
		t.Errorf("LookPathIn(tool, A) = %q, %v; want %q", got, err, want)
	}
	if _, err := proc.LookPathIn("tool", ""); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("LookPathIn(tool, \"\") = %v, want exec.ErrNotFound", err)
	}
	t.Setenv("PATH", a)
	if _, err := proc.LookPathIn("tool", t.TempDir()); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("LookPathIn found tool on the server's PATH (%v); want exec.ErrNotFound", err)
	}

	// a folder of the tool's name is passed over, so is a file that may not
	// run
	folder := t.TempDir()
	if err := os.Mkdir(filepath.Join(folder, filepath.Base(want)), 0o755); err != nil {
		t.Fatal(err)
	}
	list := []string{folder}
	if runtime.GOOS != "windows" {
		notRunnable := t.TempDir()
		if err := os.WriteFile(filepath.Join(notRunnable, "tool"), []byte("#!/bin/sh\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		list = append(list, notRunnable)
	}
	list = append(list, a)
	if got, err := proc.LookPathIn("tool", strings.Join(list, string(os.PathListSeparator))); err != nil || got != want {
		t.Errorf("LookPathIn(tool, %q) = %q, %v; want %q", list, got, err, want)
	}

	// a folder that is not absolute is not looked in
	t.Chdir(a)
	if got, err := proc.LookPathIn("tool", "."); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("LookPathIn(tool, .) = %q, %v; want exec.ErrNotFound", got, err)
	}

	// a name with a separator is checked as it is
	if got, err := proc.LookPathIn(want, ""); err != nil || got != want {
		t.Errorf("LookPathIn(%q, \"\") = %q, %v; want it as it is", want, got, err)
	}
	if _, err := proc.LookPathIn(filepath.Join(a, "nothing"), a); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("LookPathIn of a missing path = %v, want exec.ErrNotFound", err)
	}
}

func TestLookPathInFolderWithSpace(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "with space Ö")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	want := testenv.FakeProgram(t, dir, "nicevalue")
	got, err := proc.LookPathIn("nicevalue", dir)
	if err != nil || got != want {
		t.Fatalf("LookPathIn = %q, %v; want %q", got, err, want)
	}

	// and it runs from there, through nice on Unix
	cmd := exec.Command(got)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	_, done := started(t, cmd, proc.Options{Low: true})
	if err := waited(t, done); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
}

func TestLookPathInPathext(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("PATHEXT is Windows'")
	}
	dir := t.TempDir()
	want := filepath.Join(dir, "npm.cmd")
	if err := os.WriteFile(want, []byte("@echo built\r\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATHEXT", "")
	for _, name := range []string{"npm", "npm.cmd"} {
		if got, err := proc.LookPathIn(name, dir); err != nil || !strings.EqualFold(got, want) {
			t.Errorf("LookPathIn(%s) = %q, %v; want %q", name, got, err, want)
		}
	}
	t.Setenv("PATHEXT", ".EXE")
	if got, err := proc.LookPathIn("npm", dir); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("with PATHEXT .EXE, LookPathIn(npm) = %q, %v; want exec.ErrNotFound", got, err)
	}
}

func TestAlive(t *testing.T) {
	if !proc.Alive(os.Getpid()) {
		t.Error("this test is not alive")
	}
	for _, pid := range []int{0, -1} {
		if proc.Alive(pid) {
			t.Errorf("Alive(%d), want false", pid)
		}
	}
	dir := t.TempDir()
	cmd := exec.Command(testenv.FakeProgram(t, dir, "nicevalue"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if proc.Alive(cmd.Process.Pid) {
		t.Errorf("a child that was waited for is alive")
	}

	if runtime.GOOS == "windows" {
		// a process that ended can still be opened while a handle holds
		// it, as cmd's does until Wait
		pids := filepath.Join(dir, "sleeper.pid")
		cmd := exec.Command(testenv.FakeProgram(t, dir, "sleeper"), pids)
		tree, err := proc.Prepare(cmd, proc.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if err := tree.Start(); err != nil {
			_ = tree.Close()
			t.Fatal(err)
		}
		defer func() {
			_ = tree.Kill()
			_ = cmd.Wait()
			_ = tree.Close()
		}()
		pidIn(t, pids)
		if err := tree.Kill(); err != nil {
			t.Fatal(err)
		}
		within(t, 5*time.Second, "end of an ended child not waited for", func() bool { return !proc.Alive(cmd.Process.Pid) })
	}
}
