package derive

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/logtest"
	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// testCache is the tool cache every test uses, never ~/.spiffa's.
var testCache = derivetest.Cache()

// fakeTools are the tools the tests run in place of real ones: this test
// binary under the tool's name (tool), which TestMain runs as that fake.
var fakeTools = map[string]func(args []string) int{
	"env":     fakeEnv,
	"fail":    fakeFail,
	"leaver":  fakeLeaver,
	"page":    fakePage,
	"pid":     fakePID,
	"sleeper": fakeSleeper,
	"stamp":   fakeStamp,
}

// fakeDir is the folder of the fake tools: made once per test binary, or,
// in a helper process a test starts, that test's (SPIFFA_TEST_FAKES).
var fakeDir string

func TestMain(m *testing.M) {
	testenv.Dispatch(fakeTools)
	os.Exit(runTests(m))
}

// runTests runs the tests with a folder for the fake tools, which it
// removes once they are done.
func runTests(m *testing.M) int {
	if fakeDir = os.Getenv("SPIFFA_TEST_FAKES"); fakeDir == "" {
		dir, err := os.MkdirTemp("", "spiffa-fakes-")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer os.RemoveAll(dir)
		fakeDir = dir
	}
	return derivetest.Run(m)
}

// fakeEnv is env [fail]: it prints where it runs and the environment it
// got; with fail it also writes over 4 KB to stderr, ending in "the end",
// and fails (exit 4).
func fakeEnv(args []string) int {
	cwd, err := os.Getwd()
	if err != nil {
		return fakeFailed(err)
	}
	fmt.Printf("cwd=%s\nadded=%s\nhome=%s\ntmpdir=%s\npath=%s\n",
		cwd, os.Getenv("SPIFFA_TEST_ADDED"), os.Getenv("HOME"), os.Getenv("TMPDIR"), os.Getenv("PATH"))
	if len(args) > 0 && args[0] == "fail" {
		fmt.Fprint(os.Stderr, strings.Repeat("x", 5000)+" the end\n")
		return 4
	}
	fmt.Fprintln(os.Stderr, "to stderr")
	return 0
}

// fakeFail fails as a tool does on a file it cannot read (exit 3).
func fakeFail([]string) int {
	fmt.Fprint(os.Stderr, "reading the model\nbad glb\n")
	return 3
}

// fakeLeaver is leaver PIDS: it starts a sleeper as a child that keeps the
// tool's stdout and stderr, adds the child's PID to PIDS and exits 0
// without waiting for it.
func fakeLeaver(args []string) int {
	child := exec.Command(besideFake("sleeper"))
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if err := child.Start(); err != nil {
		return fakeFailed(err)
	}
	return addPID(args[0], child.Process.Pid)
}

// fakePage is page START SCRIPT URL OUT TIMEOUT, which stands for node
// running a picture's script (start.mjs, shot.mjs): it writes the address of
// the page it was asked to draw, URL, as the picture OUT.
func fakePage(args []string) int {
	if err := os.WriteFile(args[3], []byte(args[2]), 0o644); err != nil {
		return fakeFailed(err)
	}
	return 0
}

// fakePID is pid PIDFILE: it writes its PID to PIDFILE and sleeps 30 s.
func fakePID(args []string) int {
	if err := os.WriteFile(args[0], []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644); err != nil {
		return fakeFailed(err)
	}
	time.Sleep(30 * time.Second)
	return 0
}

// fakeSleeper is sleeper [PIDS]. With PIDS it starts a sleeper as a child,
// which keeps its stdout and stderr, adds the child's PID to PIDS and waits
// for it; without, it sleeps 60 s.
func fakeSleeper(args []string) int {
	if len(args) == 0 {
		time.Sleep(time.Minute)
		return 0
	}
	child := exec.Command(besideFake("sleeper"))
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if err := child.Start(); err != nil {
		return fakeFailed(err)
	}
	if status := addPID(args[0], child.Process.Pid); status != 0 {
		return status
	}
	_ = child.Wait()
	return 0
}

// fakeStamp is stamp LOG OUT: it notes when it starts and ends in LOG, a
// moment apart, then writes OUT.
func fakeStamp(args []string) int {
	note := func(what string) error {
		f, err := os.OpenFile(args[0], os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(f, "%s %d\n", what, time.Now().UnixNano())
		return errors.Join(err, f.Close())
	}
	if err := note("start"); err != nil {
		return fakeFailed(err)
	}
	time.Sleep(300 * time.Millisecond)
	if err := note("end"); err != nil {
		return fakeFailed(err)
	}
	if err := os.WriteFile(args[1], []byte("made\n"), 0o644); err != nil {
		return fakeFailed(err)
	}
	return 0
}

// besideFake is the path of the fake tool name in the folder of the one
// running.
func besideFake(name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(filepath.Dir(os.Args[0]), name)
}

// addPID adds the line pid to the file pids, in one write.
func addPID(pids string, pid int) int {
	f, err := os.OpenFile(pids, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return fakeFailed(err)
	}
	_, err = f.WriteString(strconv.Itoa(pid) + "\n")
	if err := errors.Join(err, f.Close()); err != nil {
		return fakeFailed(err)
	}
	return 0
}

// fakeFailed is a fake tool's failure: it says err and fails (exit 1).
func fakeFailed(err error) int {
	fmt.Fprintln(os.Stderr, err)
	return 1
}

// home is a store and a file store in a SPIFFA_HOME of a test's.
type home struct {
	dir string
	st  *store.Store
	fs  *files.Files
}

// openHome opens the store and the file store in dir, closed when the test
// ends.
func openHome(t *testing.T, dir string) home {
	t.Helper()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	fs, err := files.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return home{dir: dir, st: st, fs: fs}
}

func newHome(t *testing.T) home {
	t.Helper()
	return openHome(t, t.TempDir())
}

// tools are the tools of a test queue: scratch in the home's tmp, and a PATH
// with the fake tools' commands.
func (h home) tools() Tools {
	return Tools{BuildPath: "/usr/bin:/bin", TmpDir: files.TmpDir(h.dir), Cache: testCache, Stamps: map[string]string{"": "test"}}
}

// source stores data as a blob that derived files are made from.
func (h home) source(t *testing.T, data string) string {
	t.Helper()
	b, err := h.fs.IngestReader(t.Context(), strings.NewReader(data), "model.glb", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.st.Write(t.Context(), func(tx *store.Tx) error { return tx.AddBlob(b) }); err != nil {
		t.Fatal(err)
	}
	return b.Hash
}

// derivative reads a derivative's row.
func (h home) derivative(t *testing.T, k store.DerivativeKey) store.Derivative {
	t.Helper()
	d, err := h.st.Derivative(t.Context(), k)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// stateOf is a derivative's state, "" when it cannot be read.
func (h home) stateOf(k store.DerivativeKey) string {
	d, err := h.st.Derivative(context.Background(), k)
	if err != nil {
		return ""
	}
	return d.State
}

// scratch is the job folders left in the home's tmp.
func (h home) scratch(t *testing.T) []string {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(files.TmpDir(h.dir), "derive-*"))
	if err != nil {
		t.Fatal(err)
	}
	return left
}

// running is the keys of the rows left running.
func (h home) running(t *testing.T) []string {
	t.Helper()
	var keys []string
	rows, err := h.st.Read().QueryContext(t.Context(), "SELECT recipe FROM derivatives WHERE state = 'running'")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var recipe string
		if err := rows.Scan(&recipe); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, recipe)
	}
	return keys
}

// request asks q for a derivative, or fails the test.
func request(t *testing.T, q *Queue, r Request) store.Derivative {
	t.Helper()
	d, err := q.Request(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// start runs q until the test ends or stop is called; stop waits for Run
// to return.
func start(t *testing.T, q *Queue) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		q.Run(ctx)
	}()
	var stopped bool
	stop = func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		<-done
	}
	t.Cleanup(stop)
	return stop
}

// breakWrites makes the store's writes of derivatives fail
// (derivetest.BreakWrites).
func (h home) breakWrites(t *testing.T, on, when string) (mend func()) {
	t.Helper()
	return derivetest.BreakWrites(t, h.dir, "derivatives", on, when)
}

// tool is the absolute path of the fake tool name of fakeTools: this test
// binary in fakeDir. A fake that starts a sleeper finds one beside it.
func tool(t *testing.T, name string) string {
	t.Helper()
	testenv.FakeProgram(t, fakeDir, "sleeper")
	return testenv.FakeProgram(t, fakeDir, name)
}

// output writes data as a job's output and returns it as the result.
func output(j Job, data string) (Result, error) {
	path := filepath.Join(j.Dir, "out")
	return Result{Path: path, Name: "out.json", ToolVersion: "test 1"}, os.WriteFile(path, []byte(data), 0o644)
}

// makes is a recipe on lane that writes data.
func makes(name, lane, data string) Recipe {
	return Recipe{Name: name, Rev: 1, Lane: lane, Timeout: time.Minute, Run: func(_ context.Context, j Job) (Result, error) {
		return output(j, data)
	}}
}

// runs is a recipe on lane that runs a fake tool with args, then writes its
// output.
func runs(t *testing.T, name, lane string, timeout time.Duration, toolName string, args ...string) Recipe {
	path := tool(t, toolName)
	return Recipe{Name: name, Rev: 1, Lane: lane, Timeout: timeout, Run: func(ctx context.Context, j Job) (Result, error) {
		if _, err := Exec(ctx, j.ExecOptions(), path, args...); err != nil {
			return Result{}, err
		}
		return output(j, name)
	}}
}

// pidIn waits for a fake tool to write a PID to path, and returns it.
func pidIn(t *testing.T, path string) int {
	t.Helper()
	var pid int
	derivetest.Eventually(t, "a PID in "+path, func() bool {
		data, _ := os.ReadFile(path)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		return pid > 0
	})
	return pid
}

// gone waits for the process pid to be gone.
func gone(t *testing.T, pid int) {
	t.Helper()
	derivetest.Eventually(t, "process "+strconv.Itoa(pid)+" to end", func() bool { return !proc.Alive(pid) })
}

func TestOneJobAtATimePerLane(t *testing.T) {
	h := newHome(t)
	logs := t.TempDir()
	stamped := func(lane string) Recipe {
		path := tool(t, "stamp")
		return Recipe{Name: lane + "-stamp", Rev: 1, Lane: lane, Timeout: time.Minute, Run: func(ctx context.Context, j Job) (Result, error) {
			out := filepath.Join(j.Dir, "out")
			if _, err := Exec(ctx, j.ExecOptions(), path, filepath.Join(logs, lane), out); err != nil {
				return Result{}, err
			}
			return Result{Path: out, Name: "out.txt"}, nil
		}}
	}
	q := New(h.st, h.fs, h.tools(), stamped("gltf"), stamped("image"))
	src := h.source(t, "glb")
	var keys []store.DerivativeKey
	for i := range 3 {
		for _, lane := range []string{"gltf", "image"} {
			keys = append(keys, request(t, q, Request{Source: src, Recipe: lane + "-stamp", Params: map[string]int{"n": i}}).DerivativeKey)
		}
	}
	start(t, q)
	derivetest.Eventually(t, "every job done", func() bool {
		return !slices.ContainsFunc(keys, func(k store.DerivativeKey) bool { return h.stateOf(k) != "done" })
	})

	spans := map[string][][2]int64{}
	for _, lane := range []string{"gltf", "image"} {
		f, err := os.Open(filepath.Join(logs, lane))
		if err != nil {
			t.Fatal(err)
		}
		lines := bufio.NewScanner(f)
		for lines.Scan() {
			what, at, _ := strings.Cut(lines.Text(), " ")
			ns, err := strconv.ParseInt(at, 10, 64)
			if err != nil {
				t.Fatalf("%s log: %q", lane, lines.Text())
			}
			n := len(spans[lane])
			switch {
			case what == "start" && (n == 0 || spans[lane][n-1][1] != 0):
				spans[lane] = append(spans[lane], [2]int64{ns, 0})
			case what == "end" && n > 0 && spans[lane][n-1][1] == 0:
				spans[lane][n-1][1] = ns
			default:
				t.Fatalf("the %s lane ran two jobs at once: %q follows %v", lane, lines.Text(), spans[lane])
			}
		}
		f.Close()
		if got := spans[lane]; len(got) != 3 || got[1][0] < got[0][1] || got[2][0] < got[1][1] {
			t.Errorf("the %s lane's jobs ran at %v, want 3, one after another", lane, got)
		}
	}
	overlap := false
	for _, a := range spans["gltf"] {
		for _, b := range spans["image"] {
			overlap = overlap || a[0] < b[1] && b[0] < a[1]
		}
	}
	if !overlap {
		t.Errorf("the lanes never ran at once: gltf %v, image %v", spans["gltf"], spans["image"])
	}
}

// untilStarted is the time, which is to be want, of a tool that notes in the
// file pids the PIDs of the processes it starts, each of them a try: a try's
// time is over once its are there, however long that took.
func untilStarted(t *testing.T, want time.Duration, pids string, each int) timeLimit {
	tries := 0
	return func(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
		if d != want {
			t.Errorf("it got %v, want %v", d, want)
		}
		tries++
		all := tries * each
		ctx, end := context.WithCancelCause(ctx)
		go func() {
			for ctx.Err() == nil {
				if data, _ := os.ReadFile(pids); len(strings.Fields(string(data))) >= all && strings.HasSuffix(string(data), "\n") {
					end(context.DeadlineExceeded)
				}
				time.Sleep(5 * time.Millisecond)
			}
		}()
		return ctx, func() { end(nil) }
	}
}

// A tool over its recipe's time is killed with everything it started, and
// tried once more before its row fails.
func TestTimeoutKillsProcessGroup(t *testing.T) {
	h := newHome(t)
	pids := filepath.Join(t.TempDir(), "pids")
	q := New(h.st, h.fs, h.tools(), runs(t, "hang", "gltf", time.Second, "sleeper", pids))
	q.retryAfter, q.wakeEvery = 10*time.Millisecond, 50*time.Millisecond
	q.within = untilStarted(t, time.Second, pids, 1)
	d := request(t, q, Request{Source: h.source(t, "glb"), Recipe: "hang"})
	start(t, q)
	derivetest.Eventually(t, "the hanging job to fail", func() bool { return h.stateOf(d.DerivativeKey) == "failed" })

	got := h.derivative(t, d.DerivativeKey)
	if got.Attempts != 2 || !strings.Contains(got.Error, "timed out after 1s") || got.ToolVersion != "test" {
		t.Errorf("the failed row = %+v, want 2 attempts, timed out, the tools' stamp", got)
	}
	data, err := os.ReadFile(pids)
	if err != nil {
		t.Fatal(err)
	}
	children := strings.Fields(string(data))
	if len(children) != 2 {
		t.Fatalf("the tool started children %v, want one per attempt", children)
	}
	for _, child := range children {
		pid, err := strconv.Atoi(child)
		if err != nil {
			t.Fatal(err)
		}
		gone(t, pid)
	}
}

func TestDeterministicFailureStaysFailed(t *testing.T) {
	h := newHome(t)
	q := New(h.st, h.fs, h.tools(), runs(t, "stats", "gltf", time.Minute, "fail"))
	q.retryAfter, q.wakeEvery = 10*time.Millisecond, 20*time.Millisecond
	d := request(t, q, Request{Source: h.source(t, "glb"), Recipe: "stats"})
	start(t, q)
	derivetest.Eventually(t, "the job to fail", func() bool { return h.stateOf(d.DerivativeKey) == "failed" })
	time.Sleep(100 * time.Millisecond) // a few wakes, none of which runs it again
	got := h.derivative(t, d.DerivativeKey)
	if got.State != "failed" || got.Attempts != 1 || !strings.Contains(got.Error, "bad glb") || !strings.Contains(got.Error, "exit status 3") {
		t.Errorf("the row = %+v, want failed once with the tool's stderr", got)
	}
	// asking again gives the failed row, and runs nothing
	if again := request(t, q, Request{Source: d.Source, Recipe: "stats"}); again.State != "failed" || again.Attempts != 1 {
		t.Errorf("asking again = %+v, want the failed row", again)
	}
}

func TestExecOptions(t *testing.T) {
	dir, tmp := testenv.TempDir(t), t.TempDir()
	path := "/usr/bin:/bin:" + t.TempDir()
	o := ExecOptions{Dir: dir, TmpDir: tmp, Path: path, Env: []string{"SPIFFA_TEST_ADDED=yes"}}
	out, err := Exec(t.Context(), o, tool(t, "env"))
	if err != nil {
		t.Fatal(err)
	}
	want := "cwd=" + dir + "\nadded=yes\nhome=" + os.Getenv("HOME") + "\ntmpdir=" + tmp + "\npath=" + path + "\n"
	if string(out) != want {
		t.Errorf("the tool got\n%s\nwant\n%s", out, want)
	}

	// given writers get the output; the error still has stderr's last 4 KB
	var stdout, stderr bytes.Buffer
	o.Stdout, o.Stderr = &stdout, &stderr
	out, err = Exec(t.Context(), o, tool(t, "env"), "fail")
	if out != nil || stdout.String() != want || !strings.HasSuffix(stderr.String(), " the end\n") || stderr.Len() != 5009 {
		t.Errorf("Exec into writers = %q; stdout %q, stderr %d bytes", out, stdout.String(), stderr.Len())
	}
	if err == nil || !strings.Contains(err.Error(), "exit status 4") || !strings.HasSuffix(err.Error(), " the end") ||
		strings.Count(err.Error(), "x") > 4096 || strings.Count(err.Error(), "x") < 4000 {
		t.Errorf("the error = %.200q…, want the exit status and stderr's last 4096 bytes", err)
	}
	if isTransient(err) {
		t.Errorf("a tool that exits 4 is transient: %v", err)
	}

	// a job runs in its own folder, with the build PATH
	j := Job{Dir: dir, Tools: Tools{BuildPath: path}}
	if got := j.ExecOptions(); got.Dir != dir || got.TmpDir != dir || got.Path != path {
		t.Errorf("a job's options = %+v", got)
	}
}

// Exec finds a tool on the PATH it is given, as a build's npm is found on
// the build PATH, and only there; without one, on the server's. A name
// with a folder in it is the working folder's. A tool it cannot find fails
// at once, deterministically, with an error that names it.
func TestExecFindsTheToolOnItsPath(t *testing.T) {
	system, dir := os.Getenv("PATH"), t.TempDir()
	testenv.FakeProgram(t, dir, "env")
	for _, c := range []struct {
		what string
		o    ExecOptions
		name string
	}{
		{"on its PATH", ExecOptions{Path: dir}, "env"},
		{"in its folder", ExecOptions{Dir: dir, Path: t.TempDir()}, "./env"},
		{"on the server's PATH", ExecOptions{}, "env"},
	} {
		if c.o.Path == "" {
			t.Setenv("PATH", dir)
		}
		out, err := Exec(t.Context(), c.o, c.name)
		// the fake, not the system's env, which prints the environment
		if err != nil || !strings.HasPrefix(string(out), "cwd=") || !strings.Contains(string(out), "\npath="+cmp.Or(c.o.Path, dir)+"\n") {
			t.Errorf("%s: Exec(%s) = %q, %v; want the fake env in %s run", c.what, c.name, out, err, dir)
		}
	}

	// the server's PATH has an env, and the system's tools; the tool's has
	// none
	t.Setenv("PATH", dir+string(os.PathListSeparator)+system)
	_, err := Exec(t.Context(), ExecOptions{Path: t.TempDir()}, "env")
	if !errors.Is(err, exec.ErrNotFound) || !strings.HasPrefix(err.Error(), "env: ") || isTransient(err) {
		t.Errorf("Exec of a tool not on its PATH = %v; want a failure, not transient, naming env, not found", err)
	}
}

// On Windows a tool may be a .cmd script, such as npm.cmd, which Exec finds
// through PATHEXT and runs.
func TestExecRunsACmdScript(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("a .cmd script is Windows'")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "npm.cmd"), []byte("@echo built\r\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := Exec(t.Context(), ExecOptions{Path: dir}, "npm")
	if err != nil || strings.TrimSpace(string(out)) != "built" {
		t.Errorf("Exec(npm) = %q, %v; want npm.cmd's built", out, err)
	}
}

// A tool that exits 0 and leaves a child running, which keeps its stdout
// and stderr, succeeds at once, and the child is killed with the tool's
// tree: Exec never waits for what holds the tool's output.
func TestExecKillsWhatTheToolLeft(t *testing.T) {
	for what, o := range map[string]ExecOptions{
		"its output kept": {}, "its output given to writers": {Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}},
	} {
		pids := filepath.Join(t.TempDir(), "pids")
		started := time.Now()
		_, err := Exec(t.Context(), o, tool(t, "leaver"), pids)
		took := time.Since(started)
		child := pidIn(t, pids)
		// once the test saw it end, its PID may be another process's
		ended := false
		t.Cleanup(func() {
			if !ended {
				killLeft(child)
			}
		})
		if err != nil || took >= waitDelay {
			t.Errorf("%s: a tool that exits 0 and leaves a child = %v after %s, want success at once", what, err, took.Round(time.Millisecond))
		}
		gone(t, child)
		ended = true
	}
}

// A writer of the caller's that fails, such as a file on a full disk,
// fails the tool at once with the write's error, which says the disk is
// full: the tool is not left blocked on a pipe nobody reads until its
// time runs out, nor does it succeed with its output lost.
func TestExecWriterFails(t *testing.T) {
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Skip(err)
	}
	defer full.Close()
	for _, n := range []string{"1000000", "100000000"} {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		started := time.Now()
		_, err := Exec(ctx, ExecOptions{Stdout: full}, "head", "-c", n, "/dev/zero")
		took := time.Since(started)
		cancel()
		if !errors.Is(err, syscall.ENOSPC) || !noRoom(err) || isTransient(err) || took > 10*time.Second {
			t.Errorf("%s bytes into a full disk = %v after %s, want ENOSPC at once", n, err, took.Round(time.Millisecond))
		}
	}
}

// killLeft kills the process pid, which a tool left running and which
// should have ended with it, unless it has. The caller has seen it run
// just now, as gone gave up on its end: a process that has ended may have
// handed its PID on.
func killLeft(pid int) {
	if !proc.Alive(pid) {
		return
	}
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}

// A queue stopped mid-job puts its row back in the queue, the attempt not
// counted; the next Run finishes it, and its scratch is gone.
func TestResumeAfterRestart(t *testing.T) {
	h := newHome(t)
	pidfile := filepath.Join(t.TempDir(), "pid")
	var quick atomic.Bool
	slow := tool(t, "pid")
	recipe := Recipe{Name: "slow", Rev: 1, Lane: "gltf", Timeout: time.Minute, Run: func(ctx context.Context, j Job) (Result, error) {
		if quick.Load() {
			return output(j, "made")
		}
		_, err := Exec(ctx, j.ExecOptions(), slow, pidfile)
		return Result{}, err
	}}
	q := New(h.st, h.fs, h.tools(), recipe)
	d := request(t, q, Request{Source: h.source(t, "glb"), Recipe: "slow"})
	stop := start(t, q)
	pid := pidIn(t, pidfile)
	stop()
	gone(t, pid)
	if got := h.derivative(t, d.DerivativeKey); got.State != "queued" || got.Attempts != 0 {
		t.Fatalf("the row after a stop mid-job = %+v, want queued with no attempts, for the next start", got)
	}

	quick.Store(true)
	start(t, New(h.st, h.fs, h.tools(), recipe))
	derivetest.Eventually(t, "the job to finish", func() bool { return h.stateOf(d.DerivativeKey) == "done" })
	if left := h.scratch(t); len(left) != 0 {
		t.Errorf("scratch left: %v", left)
	}
}

// readOnlyCache makes a folder in dir as npm and Go leave their caches:
// read-only folders that hold a read-only file.
func readOnlyCache(dir string) error {
	pkg := filepath.Join(dir, "cache", "pkg")
	if err := os.MkdirAll(pkg, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(pkg, "index.js"), []byte("x"), 0o444); err != nil {
		return err
	}
	return errors.Join(os.Chmod(pkg, 0o555), os.Chmod(filepath.Dir(pkg), 0o555))
}

// writable makes every folder under dir writable again, so that the test's
// temporary folders can go whatever a test left.
func writable(t *testing.T, dir string) {
	t.Cleanup(func() {
		_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = os.Chmod(p, 0o700)
			}
			return nil
		})
	})
}

// Scratch with folders a tool made read-only is removed all the same: a
// job's folder once the job is done, and a killed server's as the queue
// starts. Scratch that cannot be removed is said.
func TestReadOnlyScratchIsRemoved(t *testing.T) {
	h := newHome(t)
	tmp := files.TmpDir(h.dir)
	writable(t, tmp)
	if err := readOnlyCache(filepath.Join(tmp, "derive-left")); err != nil {
		t.Fatal(err)
	}
	npm := Recipe{Name: "npm", Rev: 1, Lane: "gltf", Timeout: time.Minute, Run: func(_ context.Context, j Job) (Result, error) {
		if err := readOnlyCache(j.Dir); err != nil {
			return Result{}, err
		}
		return output(j, "made")
	}}
	q := New(h.st, h.fs, h.tools(), npm)
	d := request(t, q, Request{Source: h.source(t, "glb"), Recipe: "npm"})
	start(t, q)
	derivetest.Eventually(t, "the job to finish", func() bool { return h.stateOf(d.DerivativeKey) == "done" })
	derivetest.Eventually(t, "the scratch to go", func() bool { return len(h.scratch(t)) == 0 })

	if runtime.GOOS == "windows" {
		return // a read-only folder there keeps nobody from removing what is in it
	}
	// a folder in a tmp that is itself read-only stays, and is said
	locked := t.TempDir()
	writable(t, locked)
	if err := errors.Join(readOnlyCache(filepath.Join(locked, "derive-x")), os.Chmod(locked, 0o555)); err != nil {
		t.Fatal(err)
	}
	if err := ClearScratch(locked, "derive-*"); err == nil || !strings.Contains(err.Error(), filepath.Join(locked, "derive-x")) {
		t.Errorf("clearing scratch that cannot go: %v, want an error naming it", err)
	}
}

// TestHelperQueueProcess is the queue of TestKilledQueueResumes, run in a
// process of its own that the test kills.
func TestHelperQueueProcess(t *testing.T) {
	dir := os.Getenv("SPIFFA_TEST_QUEUE_HOME")
	if dir == "" {
		t.Skip("the queue TestKilledQueueResumes runs and kills")
	}
	h := openHome(t, dir)
	q := New(h.st, h.fs, h.tools(), runs(t, "slow", "gltf", time.Minute, "pid", os.Getenv("SPIFFA_TEST_QUEUE_PIDFILE")))
	q.Run(context.Background())
}

// A server killed mid-job leaves no tool running: the next start clears
// its scratch, queues the job again and finishes it.
func TestKilledQueueResumes(t *testing.T) {
	h := newHome(t)
	pidfile := filepath.Join(t.TempDir(), "pid")
	recipe := makes("slow", "gltf", "made")
	d := request(t, New(h.st, h.fs, h.tools(), recipe), Request{Source: h.source(t, "glb"), Recipe: "slow"})

	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperQueueProcess$")
	cmd.Env = append(os.Environ(), "SPIFFA_TEST_QUEUE_HOME="+h.dir, "SPIFFA_TEST_QUEUE_PIDFILE="+pidfile, "SPIFFA_TEST_FAKES="+fakeDir)
	var log bytes.Buffer
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	})
	pid := pidIn(t, pidfile)
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	cmd.Wait()
	gone(t, pid)
	if left := h.scratch(t); len(left) != 1 {
		t.Fatalf("scratch after the kill: %v, want the job's folder; the queue's output:\n%s", left, log.String())
	}
	if got := h.derivative(t, d.DerivativeKey); got.State != "running" {
		t.Fatalf("the row after the kill = %+v, want running", got)
	}

	start(t, New(h.st, h.fs, h.tools(), recipe))
	derivetest.Eventually(t, "the job to finish", func() bool { return h.stateOf(d.DerivativeKey) == "done" })
	if left := h.scratch(t); len(left) != 0 {
		t.Errorf("scratch left: %v", left)
	}
	if left := h.running(t); len(left) != 0 {
		t.Errorf("rows left running: %v", left)
	}
}

// A recipe that runs in Spiffa and panics fails its row, and the queue goes
// on: the server never goes down, and so never comes up to the same panic.
func TestPanickingRecipeFails(t *testing.T) {
	logged := logtest.Capture(t)
	h := newHome(t)
	broken := Recipe{Name: "broken", Rev: 1, Lane: "gzip", Timeout: time.Minute, Run: func(context.Context, Job) (Result, error) {
		panic("index out of range")
	}}
	q := New(h.st, h.fs, h.tools(), broken, makes("after", "gzip", "made"))
	src := h.source(t, "glb")
	d := request(t, q, Request{Source: src, Recipe: "broken", Priority: 1})
	after := request(t, q, Request{Source: src, Recipe: "after"})
	start(t, q)
	derivetest.Eventually(t, "the job after the panic", func() bool { return h.stateOf(after.DerivativeKey) == "done" })
	if got := h.derivative(t, d.DerivativeKey); got.State != "failed" || got.Attempts != 1 || !strings.Contains(got.Error, "broken panicked: index out of range") {
		t.Errorf("the panicking job's row = %+v, want failed once, with the panic", got)
	}
	if !strings.Contains(logged.String(), "broken of "+src+" panicked: index out of range\ngoroutine ") {
		t.Errorf("the log says %q, want the panic with its stack", logged.String())
	}
}

// SPIFFA_DERIVE_LANES runs only the lanes it names; Run says which it works,
// and names a lane no recipe has, as a typo makes.
func TestLanesFromConfig(t *testing.T) {
	logged := logtest.Capture(t)
	dir := t.TempDir()
	t.Setenv("SPIFFA_HOME", dir)
	t.Setenv("SPIFFA_CACHE", testCache)
	t.Setenv("SPIFFA_DERIVE_LANES", "image,imgae")
	cfg, err := config.Load("test")
	if err != nil {
		t.Fatal(err)
	}
	h := openHome(t, dir)
	tools := ToolsFor(cfg)
	if !slices.Equal(tools.Lanes, []string{"image", "imgae"}) || tools.TmpDir != files.TmpDir(dir) || tools.Cache != testCache {
		t.Fatalf("ToolsFor = %+v", tools)
	}
	q := New(h.st, h.fs, tools, makes("stats", "gltf", "stats"), makes("thumb", "image", "thumb"))
	src := h.source(t, "glb")
	stats := request(t, q, Request{Source: src, Recipe: "stats"})
	thumb := request(t, q, Request{Source: src, Recipe: "thumb"})
	start(t, q)
	derivetest.Eventually(t, "the image lane's job", func() bool { return h.stateOf(thumb.DerivativeKey) == "done" })
	if got := h.stateOf(stats.DerivativeKey); got != "queued" {
		t.Errorf("the gltf lane's job is %s, want queued: its lane is off", got)
	}
	for _, line := range []string{"thumbnails and previews: working the lanes image\n", `SPIFFA_DERIVE_LANES names "imgae", a lane no recipe has`} {
		if !strings.Contains(logged.String(), line) {
			t.Errorf("the log says %q, want %q", logged.String(), line)
		}
	}
}

// A result whose write fails, as a full disk refuses it, is written again
// ever later until it is, also once the server stops: a job made is not
// lost to a moment's failure, nor left running.
func TestResultWriteRetried(t *testing.T) {
	logged := logtest.Capture(t)
	h := newHome(t)
	q := New(h.st, h.fs, h.tools(), makes("stats", "gltf", "made"))
	q.writeRetry = 10 * time.Millisecond
	mend := h.breakWrites(t, "UPDATE", "NEW.state = 'done'")
	d := request(t, q, Request{Source: h.source(t, "glb"), Recipe: "stats"})
	stop := start(t, q)
	derivetest.Eventually(t, "a failed write of the result", func() bool {
		return strings.Contains(logged.String(), "recording stats of "+d.Source+": ") && strings.Contains(logged.String(), "database or disk is full")
	})
	stopped := make(chan struct{})
	go func() {
		stop()
		close(stopped)
	}()
	time.Sleep(100 * time.Millisecond)
	select {
	case <-stopped:
		t.Fatalf("the queue stopped with its result unwritten: %+v", h.derivative(t, d.DerivativeKey))
	default:
	}
	mend()
	<-stopped
	if got := h.derivative(t, d.DerivativeKey); got.State != "done" || got.Attempts != 1 {
		t.Errorf("the row = %+v, want done on its first attempt", got)
	}
}

// A row a lane left running, as a result that could not be written for
// good leaves it, runs again at the lane's next claim, its attempt
// counted: a lane runs one job at a time.
func TestLaneRequeuesWhatItLeftRunning(t *testing.T) {
	logged := logtest.Capture(t)
	h := newHome(t)
	var calls atomic.Int32
	mended := make(chan struct{})
	recipe := Recipe{Name: "stats", Rev: 1, Lane: "gltf", Timeout: time.Minute, Run: func(_ context.Context, j Job) (Result, error) {
		if calls.Add(1) > 1 {
			<-mended
		}
		return output(j, "made "+j.Derivative.Source)
	}}
	q := New(h.st, h.fs, h.tools(), recipe)
	q.writeRetry, q.recordFor = 10*time.Millisecond, 50*time.Millisecond
	mend := h.breakWrites(t, "UPDATE", "NEW.state = 'done'")
	first := request(t, q, Request{Source: h.source(t, "first"), Recipe: "stats"})
	start(t, q)
	derivetest.Eventually(t, "the result's write to be given up", func() bool { return strings.Contains(logged.String(), "; it runs again") })
	derivetest.Eventually(t, "the job to run again", func() bool { return calls.Load() == 2 })
	mend()
	close(mended)
	second := request(t, q, Request{Source: h.source(t, "second"), Recipe: "stats"})
	derivetest.Eventually(t, "both jobs done", func() bool {
		return h.stateOf(first.DerivativeKey) == "done" && h.stateOf(second.DerivativeKey) == "done"
	})
	if got := h.derivative(t, first.DerivativeKey); got.Attempts != 2 {
		t.Errorf("the row left running = %+v, want done on its second attempt", got)
	}
}

// The queue's start-up write is tried again until it is written: a queue
// whose database refused it once still runs.
func TestStartUpWriteRetried(t *testing.T) {
	logged := logtest.Capture(t)
	h := newHome(t)
	q := New(h.st, h.fs, h.tools(), makes("stats", "gltf", "made"))
	q.writeRetry = 10 * time.Millisecond
	d := request(t, q, Request{Source: h.source(t, "glb"), Recipe: "stats"})
	// a killed server left it running
	if err := h.st.Write(t.Context(), func(tx *store.Tx) error {
		_, err := tx.ClaimDerivative("gltf", store.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	mend := h.breakWrites(t, "UPDATE", "OLD.state = 'running'")
	start(t, q)
	derivetest.Eventually(t, "a failed start", func() bool {
		return strings.Contains(logged.String(), "starting the queue of thumbnails and previews: ") && strings.Contains(logged.String(), "database or disk is full")
	})
	mend()
	derivetest.Eventually(t, "the job to finish", func() bool { return h.stateOf(d.DerivativeKey) == "done" })
}

// A job that finds no room on the disk, as Go or a tool says it, goes back
// to the queue, its attempt not counted, and its lane claims nothing for a
// while.
func TestNoRoomPausesTheLane(t *testing.T) {
	logtest.Capture(t)
	h := newHome(t)
	full := []error{
		&fs.PathError{Op: "write", Path: "view.glb", Err: syscall.ENOSPC},
		Transient(fmt.Errorf("viewcopy.mjs: exit status 1: Error: ENOSPC: no space left on device, write")),
		fmt.Errorf("storing what stats made: %w", &os.LinkError{Op: "rename", Old: "a", New: "b", Err: syscall.EDQUOT}),
	}
	var runs []time.Time
	var mu sync.Mutex
	recipe := Recipe{Name: "stats", Rev: 1, Lane: "gltf", Timeout: time.Minute, Run: func(_ context.Context, j Job) (Result, error) {
		mu.Lock()
		defer mu.Unlock()
		runs = append(runs, time.Now())
		if len(runs) <= len(full) {
			return Result{}, full[len(runs)-1]
		}
		return output(j, "made")
	}}
	q := New(h.st, h.fs, h.tools(), recipe)
	q.noRoom = 200 * time.Millisecond
	d := request(t, q, Request{Source: h.source(t, "glb"), Recipe: "stats"})
	start(t, q)
	derivetest.Eventually(t, "the job to finish", func() bool { return h.stateOf(d.DerivativeKey) == "done" })
	if got := h.derivative(t, d.DerivativeKey); got.Attempts != 1 || got.Error != "" {
		t.Errorf("the row = %+v, want done on its first counted attempt", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(runs) != 4 {
		t.Fatalf("the job ran %d times, want 4", len(runs))
	}
	for i := 1; i < len(runs); i++ {
		if gap := runs[i].Sub(runs[i-1]); gap < q.noRoom {
			t.Errorf("run %d came %s after a disk without room, want %s or more", i+1, gap, q.noRoom)
		}
	}
}

// The tools' stamp is a hash of the installed tools' lockfile and scripts, or
// "none" while they are not installed. It is another than that of the lockfile
// alone, under which earlier releases recorded what their tools failed at, also
// for want of Node.js: that is tried again.
func TestToolsStamp(t *testing.T) {
	derive := t.TempDir()
	t.Setenv("SPIFFA_HOME", t.TempDir())
	t.Setenv("SPIFFA_CACHE", testCache)
	t.Setenv("SPIFFA_DERIVE", derive)
	cfg, err := config.Load("test")
	if err != nil {
		t.Fatal(err)
	}
	if got := ToolsFor(cfg).StampOf(""); got != "none" {
		t.Errorf("the stamp without tools = %q, want none", got)
	}
	lock := filepath.Join(derive, "node_modules", ".package-lock.json")
	if err := os.MkdirAll(filepath.Dir(lock), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lock, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	const ofTheLockfile = "44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a" // SHA-256 of {}
	if got := ToolsFor(cfg).StampOf(""); len(got) != len(ofTheLockfile) || got == ofTheLockfile {
		t.Errorf("the stamp of the installed tools = %q", got)
	}
}

func TestRetryRequeues(t *testing.T) {
	h := newHome(t)
	var calls atomic.Int32
	q := New(h.st, h.fs, h.tools(), Recipe{Name: "stats", Rev: 1, Lane: "gltf", Timeout: time.Minute, Run: func(_ context.Context, j Job) (Result, error) {
		if calls.Add(1) == 1 {
			return Result{}, errors.New("bad glb")
		}
		return output(j, "stats")
	}})
	d := request(t, q, Request{Source: h.source(t, "glb"), Recipe: "stats"})
	start(t, q)
	derivetest.Eventually(t, "the first run to fail", func() bool { return h.stateOf(d.DerivativeKey) == "failed" })
	if err := q.Retry(t.Context(), d.DerivativeKey); err != nil {
		t.Fatal(err)
	}
	derivetest.Eventually(t, "the retry to finish", func() bool { return h.stateOf(d.DerivativeKey) == "done" })
	if got := h.derivative(t, d.DerivativeKey); got.Attempts != 1 || got.Error != "" || got.Output == "" || got.ToolVersion != "test 1" {
		t.Errorf("the retried row = %+v, want done on its first attempt since the retry", got)
	}
}

// A recipe Spiffa does not make is refused, and a row queued for a recipe or
// a rev that is gone fails at start rather than run with what is there
// now, and is not retried.
func TestUnknownRecipes(t *testing.T) {
	h := newHome(t)
	src := h.source(t, "glb")
	old := request(t, New(h.st, h.fs, h.tools(), makes("stats", "gltf", "v1")), Request{Source: src, Recipe: "stats"})
	removed := request(t, New(h.st, h.fs, h.tools(), makes("gone", "gltf", "x")), Request{Source: src, Recipe: "gone"})

	stats := makes("stats", "gltf", "v2")
	stats.Rev = 2
	q := New(h.st, h.fs, h.tools(), stats)
	if _, err := q.Request(t.Context(), Request{Source: src, Recipe: "thumbs"}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("a request of an unknown recipe: %v, want ErrInvalid", err)
	}
	current := request(t, q, Request{Source: src, Recipe: "stats"})
	if current.Rev != 2 {
		t.Errorf("a request = %+v, want the recipe's rev 2", current)
	}
	start(t, q)
	derivetest.Eventually(t, "every row to end", func() bool {
		return h.stateOf(old.DerivativeKey) == "failed" && h.stateOf(removed.DerivativeKey) == "failed" && h.stateOf(current.DerivativeKey) == "done"
	})
	if got := h.derivative(t, old.DerivativeKey); got.Error != "Spiffa no longer makes stats rev 1" {
		t.Errorf("the old rev's row = %+v", got)
	}
	if got := h.derivative(t, removed.DerivativeKey); got.Error != "Spiffa no longer makes gone rev 1" {
		t.Errorf("the gone recipe's row = %+v", got)
	}
	// a retry is of the current rev: the old one's would only fail again
	for _, k := range []store.DerivativeKey{old.DerivativeKey, removed.DerivativeKey} {
		if err := q.Retry(t.Context(), k); !errors.Is(err, store.ErrInvalid) || h.stateOf(k) != "failed" {
			t.Errorf("retrying %s rev %d: %v, %s; want it refused, and failed still", k.Recipe, k.Rev, err, h.stateOf(k))
		}
	}
}

// held is a recipe on lane that writes data once release closes, and fails
// once fail closes (a nil channel never does).
func held(name, lane, data string, release, fail <-chan struct{}) Recipe {
	return Recipe{Name: name, Rev: 1, Lane: lane, Timeout: time.Minute, Run: func(ctx context.Context, j Job) (Result, error) {
		select {
		case <-release:
			return output(j, data)
		case <-fail:
			return Result{}, errors.New("no picture")
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
	}}
}

// Await answers the row once its lane ends the job, done or failed, at
// once and not at the lane's next tick (30 s); a row made already is
// answered at once.
func TestAwaitReturnsWhenDone(t *testing.T) {
	h := newHome(t)
	release, fail := make(chan struct{}), make(chan struct{})
	q := New(h.st, h.fs, h.tools(), held("cut", "image", "cut", release, nil), held("bad", "image", "", nil, fail))
	start(t, q)
	r := Request{Source: h.source(t, "picture"), Recipe: "cut"}
	time.AfterFunc(200*time.Millisecond, func() { close(release) })
	began := time.Now()
	d, err := q.Await(t.Context(), r, time.Minute)
	if took := time.Since(began); err != nil || d.State != "done" || !files.ValidHash(d.Output) || took > 5*time.Second {
		t.Fatalf("Await = %+v, %v after %s; want done within moments of its job's end", d, err, took)
	}
	began = time.Now()
	if again, err := q.Await(t.Context(), r, time.Minute); err != nil || again.Output != d.Output || time.Since(began) > time.Second {
		t.Errorf("Await of a row made already = %+v, %v after %s; want it at once", again, err, time.Since(began))
	}

	r = Request{Source: h.source(t, "not a picture"), Recipe: "bad", Params: map[string]int{"n": 1}}
	var failed store.Derivative
	time.AfterFunc(200*time.Millisecond, func() { close(fail) })
	failed, err = q.Await(t.Context(), r, time.Minute)
	if err != nil || failed.State != "failed" || failed.Error != "no picture" {
		t.Errorf("Await of a job that fails = %+v, %v; want it failed", failed, err)
	}
}

// Await gives up after its wait and answers the row as it is then: running
// while a slow tool runs.
func TestAwaitTimesOut(t *testing.T) {
	h := newHome(t)
	pids := filepath.Join(t.TempDir(), "pids")
	q := New(h.st, h.fs, h.tools(), runs(t, "slow", "image", time.Minute, "sleeper", pids))
	start(t, q)
	r := Request{Source: h.source(t, "picture"), Recipe: "slow"}
	queued := request(t, q, r)
	derivetest.Eventually(t, "the slow job to run", func() bool { return h.stateOf(queued.DerivativeKey) == "running" })
	began := time.Now()
	d, err := q.Await(t.Context(), r, 300*time.Millisecond)
	if took := time.Since(began); err != nil || d.State != "running" || took < 300*time.Millisecond || took > 5*time.Second {
		t.Errorf("Await = %+v, %v after %s; want the row running after the 300 ms wait", d, err, took)
	}
}
