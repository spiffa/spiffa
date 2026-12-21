// Package derivetest gives Go tests the derive tools of this checkout and
// the test files derive/testfixtures makes with them (make derive installs
// them).
package derivetest

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite" // the store's driver "sqlite"

	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// Dir is derive/, the folder of the pinned derive tools in the checkout
// this file is in.
func Dir() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "derive")
}

// generated is a folder of test files a script of derive/testfixtures
// makes, once per test binary, into a temporary folder, which Run removes.
type generated struct {
	mu   sync.Mutex
	dir  string
	made error
}

var fixtures, mediaFixtures generated

// from is the folder of the files script makes, which the first call runs
// with node and with the programs of tools, each in its SPIFFA_ setting. A
// program that is not there skips the test (testenv.Tool), and the next
// call looks for it again.
func (g *generated) from(t testing.TB, script string, tools ...string) string {
	t.Helper()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.dir == "" && g.made == nil {
		cmd := exec.Command(testenv.Tool(t, "node"), filepath.Join(Dir(), "testfixtures", script))
		cmd.Env = os.Environ()
		for _, tool := range tools {
			cmd.Env = append(cmd.Env, "SPIFFA_"+strings.ToUpper(tool)+"="+testenv.Tool(t, tool))
		}
		if g.dir, g.made = os.MkdirTemp("", "spiffa-fixtures-"); g.made == nil {
			cmd.Args = append(cmd.Args, g.dir)
			if out, err := cmd.CombinedOutput(); err != nil {
				g.made = fmt.Errorf("node %s: %w (run make derive in the checkout if its packages are missing)\n%s", script, err, out)
			}
		}
	}
	if g.made != nil {
		t.Fatal(g.made)
	}
	return g.dir
}

// Fixtures is the folder of fixtures.mjs's files (box.glb, parts-v1.glb …).
func Fixtures(t testing.TB) string {
	t.Helper()
	return fixtures.from(t, "fixtures.mjs")
}

// MediaFixtures is the folder of media-fixtures.mjs's files (count-24.mp4,
// tone-1k.wav, room/ …).
func MediaFixtures(t testing.TB) string {
	t.Helper()
	return mediaFixtures.from(t, "media-fixtures.mjs", "ffmpeg")
}

// HeadlessShell is the headless Chromium the tests use: SPIFFA_CHROMIUM's,
// else the one that playwright-core installed for its own version. Without
// one the test is skipped, as without a tool (testenv.Tool).
func HeadlessShell(t testing.TB) string {
	t.Helper()
	path := os.Getenv("SPIFFA_CHROMIUM")
	if path == "" {
		cmd := exec.Command(testenv.Tool(t, "node"), filepath.Join(Dir(), "testfixtures", "headless-shell.mjs"))
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("node headless-shell.mjs: %v (run make derive in the checkout)", err)
		}
		path = strings.TrimSpace(string(out))
	}
	if _, err := os.Stat(path); err == nil {
		return path
	}
	if os.Getenv("SPIFFA_REQUIRE_TOOLS") == "1" {
		t.Fatalf("no headless Chromium at %s, which SPIFFA_REQUIRE_TOOLS=1 requires", path)
	}
	t.Skipf("no headless Chromium at %s", path)
	return ""
}

// Run runs a package's tests, then removes the fixtures they made; a
// package that uses Fixtures or MediaFixtures runs its tests through it:
//
//	func TestMain(m *testing.M) { os.Exit(derivetest.Run(m)) }
func Run(m *testing.M) int {
	code := m.Run()
	for _, dir := range []string{fixtures.dir, mediaFixtures.dir} {
		if dir != "" {
			os.RemoveAll(dir)
		}
	}
	return code
}

// BreakWrites makes the writes on (INSERT or UPDATE) of the table table,
// such as derivatives, in the database of home that match when, an SQL
// condition on the rows NEW and OLD, fail as a full disk refuses them,
// until mend is called: a trigger written by a connection of its own, as
// another program would.
func BreakWrites(t testing.TB, home, table, on, when string) (mend func()) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(home, "spiffa.db")+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	exec := func(query string) {
		t.Helper()
		if _, err := db.ExecContext(context.Background(), query); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE TRIGGER broken BEFORE " + on + " ON " + table + " WHEN " + when +
		" BEGIN SELECT RAISE(ABORT, 'database or disk is full'); END")
	return func() { exec("DROP TRIGGER broken") }
}

// FinishDerived makes the derived files of recipe made from the blob
// source in home that are queued or running done, each with file as what
// it made, stored in home; FailDerived fails them for good with why. Each
// does as their lane would, through a store of its own, as another program
// would, so that a test finishes what the server it runs asked for while
// that lane is off (SPIFFA_DERIVE_LANES). At least one must be queued or
// running.
func FinishDerived(t testing.TB, home, source, recipe string, file []byte) {
	t.Helper()
	fs, err := files.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	// no extension: its type is sniffed
	blob, err := fs.IngestReader(context.Background(), bytes.NewReader(file), recipe, int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	endDerived(t, home, source, recipe, func(tx *store.Tx, k store.DerivativeKey) error { return tx.FinishDerivative(k, blob, "") })
}

// FailDerived is FinishDerived's failure: the derived files fail for good
// with why.
func FailDerived(t testing.TB, home, source, recipe, why string) {
	t.Helper()
	endDerived(t, home, source, recipe, func(tx *store.Tx, k store.DerivativeKey) error { return tx.FailDerivative(k, why, "", 0) })
}

// endDerived writes end of each derived file of recipe made from source in
// home that is queued or running, in one write.
func endDerived(t testing.TB, home, source, recipe string, end func(tx *store.Tx, k store.DerivativeKey) error) {
	t.Helper()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rows, err := st.DerivativesOf(context.Background(), source, recipe)
	if err != nil {
		t.Fatal(err)
	}
	rows = slices.DeleteFunc(rows, func(d store.Derivative) bool { return d.State != "queued" && d.State != "running" })
	if len(rows) == 0 {
		t.Fatalf("no %s of %s is queued or running", recipe, source)
	}
	err = st.Write(context.Background(), func(tx *store.Tx) error {
		for _, d := range rows {
			if err := end(tx, d.DerivativeKey); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// FakeBuild, FakeOut and FakeEntry register the fake profile folder of
// WriteFakeProfile: its build command, the folder the build writes and the
// module in it.
const (
	FakeBuild = "node build.mjs --copy {copy}"
	FakeOut   = "out"
	FakeEntry = "entry.js"
)

// fakeBuild is the fake profile's build.mjs (WriteFakeProfile).
const fakeBuild = `// A render profile's own build, as Spiffa's tests fake it.
import { spawn } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import fake from 'fake';

const args = process.argv.slice(2);
console.log('argv ' + JSON.stringify(args));
const failure = {
  '1': 'npm ERR! network request to https://registry.npmjs.org/three failed, reason: getaddrinfo EAI_AGAIN',
  nospace: 'Error: ENOSPC: no space left on device, write',
  watchers: "Error: ENOSPC: System limit for number of file watchers reached, watch 'src'",
}[process.env.FAKE_BUILD_FAIL];
if (failure) {
  console.error(failure);
  if (!process.env.FAKE_BUILD_SLEEP) process.exit(1);
}
const at = args.indexOf('--copy');
const name = at >= 0 ? args[at + 1] : 'none';
const local = JSON.parse(readFileSync('local.json', 'utf8'));
const source = readFileSync('src/source.txt', 'utf8');
if (process.env.FAKE_BUILD_SLEEP) {
  const pids = [process.pid];
  if (args.includes('--child')) {
    pids.push(spawn(process.execPath, ['-e', 'setTimeout(() => {}, 60000)'], { stdio: 'ignore' }).pid);
  }
  writeFileSync(process.env.FAKE_BUILD_SLEEP, pids.join('\n') + '\n');
  await new Promise((wake) => setTimeout(wake, 60000));
  if (failure) process.exit(1);
}
const text = [source, name, local.tag, fake.tag].join('|');
const hash = createHash('sha256').update(text).digest('hex').slice(0, 8);
mkdirSync('out', { recursive: true });
writeFileSync('out/entry.js', "import './chunk-" + hash + ".js';\nexport const source = " + JSON.stringify(text) + ';\n');
writeFileSync('out/chunk-' + hash + '.js', 'export const name = ' + JSON.stringify(name) + ';\n');
`

// WriteFakeProfile writes a render profile's folder, as a user keeps one,
// into dir: package.json; build.mjs, its build; node_modules/fake/index.js,
// a module the build imports; local.json, which .gitignore lists and the
// build reads; src/source.txt, holding source; and out/stale.js, which an
// earlier build left in its output folder.
//
// Run with FakeBuild in the folder, build.mjs prints its arguments as
// "argv [...]", then writes out/entry.js and out/chunk-<hash>.js, which
// hold the source's text and the name --copy gives ("none" without it).
// With FAKE_BUILD_FAIL=1 it fails as npm does without a network ("npm ERR!
// network …"), with FAKE_BUILD_FAIL=nospace as on a full disk ("ENOSPC: no
// space left on device"), with FAKE_BUILD_FAIL=watchers as Node at the
// system's limit of file watchers ("ENOSPC: System limit for number of file
// watchers reached"): it prints the failure and exits 1. With
// FAKE_BUILD_SLEEP=<file> it writes its PID into the file, and with --child
// the PID of a child it starts, which sleeps too, then sleeps a minute
// before it builds; with FAKE_BUILD_FAIL as well, it prints the failure
// first and exits 1 after the sleep.
func WriteFakeProfile(t testing.TB, dir, source string) {
	t.Helper()
	if err := WriteFakeFolder(dir, source); err != nil {
		t.Fatal(err)
	}
}

// WriteFakeFolder is WriteFakeProfile for a caller that is not a Go test:
// the page's smoke tests write the folder with
//
//	go run ./internal/derive/derivetest/fakeprofile DIR
func WriteFakeFolder(dir, source string) error {
	for name, text := range map[string]string{
		"package.json":               `{"name": "fake-profile", "private": true, "scripts": {"build": "node build.mjs"}}` + "\n",
		"build.mjs":                  fakeBuild,
		"node_modules/fake/index.js": "module.exports = { tag: 'fake' };\n",
		"local.json":                 `{"tag": "local"}` + "\n",
		".gitignore":                 "local.json\nnode_modules/\nout/\n",
		"src/source.txt":             source,
		"out/stale.js":               "export const stale = true;\n",
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// FakeFolder is a new fake profile folder (WriteFakeProfile), in a
// temporary folder of the test's, whose source says source.
func FakeFolder(t testing.TB, source string) string {
	t.Helper()
	dir := testenv.TempDir(t)
	WriteFakeProfile(t, dir, source)
	return dir
}

// RunBuilds runs a build lane until the test ends or stop is called; stop
// waits for Run to return. A Run that returns an error fails the test.
func RunBuilds(t testing.TB, lane interface{ Run(context.Context) error }) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := lane.Run(ctx); err != nil {
			t.Errorf("the build lane: %v", err)
		}
	}()
	var stopped bool
	stop = func() {
		if !stopped {
			stopped = true
			cancel()
			<-done
		}
	}
	t.Cleanup(stop)
	return stop
}

// Eventually waits for ok to hold, asking every 20 ms, and fails the test,
// naming what it waited for, after two minutes: what takes a moment on an idle
// machine takes many on a busy one, so the limit only ends a hang.
func Eventually(t testing.TB, what string, ok func() bool) {
	t.Helper()
	EventuallyIn(t, 2*time.Minute, what, ok)
}

// EventuallyIn is Eventually that waits up to limit.
func EventuallyIn(t testing.TB, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	for until := time.Now().Add(limit); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatalf("waited %.0f s for %s", limit.Seconds(), what)
		}
	}
}

// BuildPath is the PATH a test's profile builds run with: the folder of
// the tests' node (testenv.Tool), then the system's, which on Windows are
// those of the tests' own PATH.
func BuildPath(t testing.TB) string {
	t.Helper()
	list := []string{filepath.Dir(testenv.Tool(t, "node")), "/usr/bin", "/bin"}
	if runtime.GOOS == "windows" {
		list = append(list[:1], os.Getenv("PATH"))
	}
	return strings.Join(list, string(os.PathListSeparator))
}

// Cache is the tool cache the tests share, never a live home's:
// SPIFFA_TEST_CACHE, or spiffa-test/cache in the user's cache folder.
func Cache() string {
	if dir := os.Getenv("SPIFFA_TEST_CACHE"); dir != "" {
		return dir
	}
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	return filepath.Join(base, "spiffa-test", "cache")
}
