package derive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/logtest"
	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/profile"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// buildTools are the tools of a test's build lane: its scratch in the
// home's tmp, and node on its PATH.
func (h home) buildTools(t *testing.T) Tools {
	tools := h.tools()
	tools.BuildPath = derivetest.BuildPath(t)
	return tools
}

// builds is a build lane on the home's store, not running.
func (h home) builds(t *testing.T) *Builds {
	return NewBuilds(h.st, h.fs, h.buildTools(t))
}

// fake registers the folder dir as the profile fake, built by command
// within timeout seconds; a {copy} in it is main by default.
func (h home) fake(t *testing.T, dir, command string, timeout int) store.Profile {
	t.Helper()
	argv, err := profile.SplitCommand(command)
	if err != nil {
		t.Fatal(err)
	}
	defaults := map[string]string{}
	if slices.Contains(profile.Placeholders(argv), "copy") {
		defaults["copy"] = "main"
	}
	var p store.Profile
	err = h.st.Write(t.Context(), func(tx *store.Tx) error {
		p, err = tx.PutProfile(store.Profile{ID: "fake", Form: "folder", Path: dir, Entry: derivetest.FakeEntry, Out: derivetest.FakeOut,
			BuildCommand: argv, ArgDefaults: defaults, TimeoutSec: timeout})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// edit writes the fake folder's source.
func edit(t *testing.T, dir, source string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "src", "source.txt"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
}

// queueBuild asks b for a build of p with args, or fails the test.
func queueBuild(t *testing.T, b *Builds, p store.Profile, args map[string]string) store.ProfileBuild {
	t.Helper()
	build, err := b.Queue(t.Context(), p, args, nil)
	if err != nil {
		t.Fatal(err)
	}
	return build
}

// buildRow is the build id of the profile fake as it is, "" state when it
// is not there.
func (h home) buildRow(t *testing.T, id string) store.ProfileBuild {
	t.Helper()
	list, err := h.st.Builds(t.Context(), "", "fake", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range list {
		if b.ID == id {
			return b
		}
	}
	return store.ProfileBuild{}
}

// finished waits for build id to be done or failed, and returns it as it
// is.
func (h home) finished(t *testing.T, id string) store.ProfileBuild {
	t.Helper()
	var b store.ProfileBuild
	derivetest.Eventually(t, "build "+id+" to finish", func() bool {
		b = h.buildRow(t, id)
		return b.State == "done" || b.State == "failed"
	})
	return b
}

// blobText is a stored blob's text.
func (h home) blobText(t *testing.T, hash string) string {
	t.Helper()
	f, err := h.fs.Open(hash)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// manifest is a done build's manifest.
func (h home) manifest(t *testing.T, b store.ProfileBuild) profile.Manifest {
	t.Helper()
	if b.Manifest == "" {
		// a build the same as another has that one's manifest
		other, err := h.st.Build(t.Context(), b.ID)
		if err != nil {
			t.Fatal(err)
		}
		b = other
	}
	m, err := profile.ParseManifest([]byte(h.blobText(t, b.Manifest)))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// outputFile is the text of a file a done build made.
func (h home) outputFile(t *testing.T, b store.ProfileBuild, name string) string {
	t.Helper()
	f, ok := h.manifest(t, b).Files[name]
	if !ok {
		t.Fatalf("build %s made no %s", b.ID, name)
	}
	return h.blobText(t, f.Hash)
}

// mustBeDone fails the test unless b is done, with its log.
func (h home) mustBeDone(t *testing.T, b store.ProfileBuild) {
	t.Helper()
	if b.State != "done" {
		var log string
		if b.Log != "" {
			log = h.blobText(t, b.Log)
		}
		t.Fatalf("build %s is %s (%s), want done; its log:\n%s", b.ID, b.State, b.Error, log)
	}
}

// buildScratch is the build folders left in the home's tmp.
func (h home) buildScratch(t *testing.T) []string {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(h.dir, "tmp", "build-*"))
	if err != nil {
		t.Fatal(err)
	}
	return left
}

// noBuildScratch waits for the last build's folder to go, which it does just
// after the build is recorded as ended, and fails when one stays.
func (h home) noBuildScratch(t *testing.T) {
	t.Helper()
	derivetest.Eventually(t, "the builds' folders to go", func() bool { return len(h.buildScratch(t)) == 0 })
}

// pidsIn waits for a fake build to write n PIDs into path, and returns them.
func pidsIn(t *testing.T, path string, n int) []int {
	t.Helper()
	var pids []int
	derivetest.Eventually(t, strconv.Itoa(n)+" PIDs in "+path, func() bool {
		data, _ := os.ReadFile(path)
		pids = pids[:0]
		for field := range strings.FieldsSeq(string(data)) {
			if pid, err := strconv.Atoi(field); err == nil {
				pids = append(pids, pid)
			}
		}
		return len(pids) == n && strings.HasSuffix(string(data), "\n")
	})
	return pids
}

// tree is every entry under dir, each path to its type, mode, size,
// modification time and bytes or link target: what a write would change.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		what := fmt.Sprintf("%v %d %s", info.Mode(), info.Size(), info.ModTime().Format(time.RFC3339Nano))
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			what += " -> " + target
		case info.Mode().IsRegular():
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			what += " " + string(data)
		}
		entries[path] = what
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

// A build runs on the snapshot taken when it was asked for: an edit made
// while it waits for the lane never gets into it.
func TestSnapshotIsolatedFromLaterEdits(t *testing.T) {
	h := newHome(t)
	dir := derivetest.FakeFolder(t, "A")
	b := h.builds(t)
	queued := queueBuild(t, b, h.fake(t, dir, derivetest.FakeBuild, 60), nil)
	if queued.State != "queued" {
		t.Fatalf("the build asked for = %+v, want queued", queued)
	}
	edit(t, dir, "B")
	derivetest.RunBuilds(t, b)
	done := h.finished(t, queued.ID)
	h.mustBeDone(t, done)
	if entry := h.outputFile(t, done, "entry.js"); !strings.Contains(entry, `"A|main|local|fake"`) {
		t.Errorf("the build's entry.js = %q, want the source as it was asked for, A", entry)
	}
}

// Spiffa never writes in a profile's folder: a build copies it, every file
// but node_modules, which it links, and the output folder, which the
// build writes afresh, gitignored files included.
func TestBuildNeverWritesInTheFolder(t *testing.T) {
	h := newHome(t)
	dir := derivetest.FakeFolder(t, "A")
	before := tree(t, dir)
	b := h.builds(t)
	queued := queueBuild(t, b, h.fake(t, dir, derivetest.FakeBuild, 60), nil)

	snapshot := filepath.Join(h.dir, "tmp", "build-"+queued.ID, "src")
	if target, err := os.Readlink(filepath.Join(snapshot, "node_modules")); err != nil || target != filepath.Join(dir, "node_modules") {
		t.Errorf("the snapshot's node_modules: %q, %v, want a link to %s", target, err, filepath.Join(dir, "node_modules"))
	}
	for _, name := range []string{"local.json", ".gitignore", "build.mjs", "package.json", "src/source.txt"} {
		if _, err := os.Stat(filepath.Join(snapshot, name)); err != nil {
			t.Errorf("the snapshot's %s: %v", name, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(snapshot, "out")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the snapshot's output folder: %v, want none", err)
	}

	derivetest.RunBuilds(t, b)
	done := h.finished(t, queued.ID)
	h.mustBeDone(t, done)
	made := slices.Sorted(maps.Keys(h.manifest(t, done).Files))
	if len(made) != 2 || !regexp.MustCompile(`^chunk-[0-9a-f]{8}\.js$`).MatchString(made[0]) || made[1] != "entry.js" {
		t.Errorf("the build made %v, want entry.js and its chunk, not the stale file of the folder's own output", made)
	}
	if after := tree(t, dir); !maps.Equal(before, after) {
		for path := range after {
			if before[path] != after[path] {
				t.Errorf("%s changed: %q, was %q", path, after[path], before[path])
			}
		}
		for path := range before {
			if _, ok := after[path]; !ok {
				t.Errorf("%s is gone", path)
			}
		}
	}
	h.noBuildScratch(t)
}

// gitCheck is a build that writes into out/entry.js the repository git
// finds in the snapshot and in its sub/lib, "none" where it finds none.
const gitCheck = `import { spawnSync } from 'node:child_process';
import { mkdirSync, writeFileSync } from 'node:fs';
const found = (dir) => {
  const git = spawnSync('git', ['-C', dir, 'rev-parse', '--absolute-git-dir'], { encoding: 'utf8' });
  return git.status === 0 ? git.stdout.trim() : 'none';
};
mkdirSync('out', { recursive: true });
writeFileSync('out/entry.js', 'export const git = ' + JSON.stringify([found('.'), found('sub/lib')]) + ';\n');`

// A snapshot leaves out every .git, a repository's folder or the file a
// worktree has in its place, at any depth: the build's git commands see no
// repository, neither the user's nor a copy of it, and the build is read
// from its snapshot alone.
func TestSnapshotLeavesOutGit(t *testing.T) {
	git := testenv.Tool(t, "git")
	for _, c := range []struct {
		name string
		// whether the folder's own .git is a file, which leads to the
		// repository elsewhere, as a worktree's does; sub/lib's is the
		// other kind
		file bool
	}{{"a .git folder", false}, {"a .git file", true}} {
		t.Run(c.name, func(t *testing.T) {
			h := newHome(t)
			dir := derivetest.FakeFolder(t, "A")
			for _, repo := range []struct {
				dir  string
				file bool
			}{{dir, c.file}, {filepath.Join(dir, "sub", "lib"), !c.file}} {
				args := []string{"init", "-q", repo.dir}
				if repo.file {
					args = append(args, "--separate-git-dir", filepath.Join(t.TempDir(), "repo.git"))
				}
				if out, err := exec.Command(git, args...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "git.mjs"), []byte(gitCheck), 0o644); err != nil {
				t.Fatal(err)
			}
			// git looks no further up than the home
			t.Setenv("GIT_CEILING_DIRECTORIES", h.dir)
			b := h.builds(t)
			queued := queueBuild(t, b, h.fake(t, dir, "node git.mjs", 60), nil)

			snapshot := filepath.Join(h.dir, "tmp", "build-"+queued.ID, "src")
			if _, err := os.Stat(filepath.Join(snapshot, "sub", "lib")); err != nil {
				t.Errorf("the snapshot's sub/lib: %v", err)
			}
			for path := range tree(t, snapshot) {
				if filepath.Base(path) == ".git" {
					t.Errorf("the snapshot has %s", path)
				}
			}
			derivetest.RunBuilds(t, b)
			done := h.finished(t, queued.ID)
			h.mustBeDone(t, done)
			if entry := h.outputFile(t, done, derivetest.FakeEntry); entry != `export const git = ["none","none"];`+"\n" {
				t.Errorf("the build's git found %q, want no repository", entry)
			}
		})
	}
}

// A build over its profile's timeout fails, and nothing it started keeps
// running.
func TestBuildTimeoutKillsAndFails(t *testing.T) {
	h := newHome(t)
	pidfile := filepath.Join(t.TempDir(), "pids")
	t.Setenv("FAKE_BUILD_SLEEP", pidfile)
	b := h.builds(t)
	queued := queueBuild(t, b, h.fake(t, derivetest.FakeFolder(t, "A"), derivetest.FakeBuild+" --child", 1), nil)
	b.within = untilStarted(t, time.Second, pidfile, 2)
	derivetest.RunBuilds(t, b)
	pids := pidsIn(t, pidfile, 2)
	failed := h.finished(t, queued.ID)
	if failed.State != "failed" || failed.Error != "the build timed out after 1 s: see the log" {
		t.Errorf("the build = %s %q, want failed, timed out after 1 s", failed.State, failed.Error)
	}
	for _, pid := range pids {
		gone(t, pid)
	}
	if log := h.blobText(t, failed.Log); !strings.Contains(log, "spiffa: the build timed out after 1 s\n") {
		t.Errorf("the log says %q, want the timeout", log)
	}
	h.noBuildScratch(t)
}

// TestHelperBuildsProcess is the build lane of TestBuildsResumeAfterRestart,
// run in a process of its own that the test kills.
func TestHelperBuildsProcess(t *testing.T) {
	dir := os.Getenv("SPIFFA_TEST_BUILDS_HOME")
	if dir == "" {
		t.Skip("the build lane TestBuildsResumeAfterRestart runs and kills")
	}
	h := openHome(t, dir)
	if err := h.builds(t).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// A server killed mid-build leaves no build running, on macOS from the next
// start on: the next start queues it again on the snapshot it was asked
// for, keeps those of queued builds, removes the rest of tmp/build-*, and
// builds them all.
func TestBuildsResumeAfterRestart(t *testing.T) {
	h := newHome(t)
	dir := derivetest.FakeFolder(t, "A")
	p := h.fake(t, dir, derivetest.FakeBuild, 60)
	b := h.builds(t)
	first := queueBuild(t, b, p, nil)
	second := queueBuild(t, b, p, map[string]string{"copy": "try-b"})
	pidfile := filepath.Join(t.TempDir(), "pid")

	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperBuildsProcess$")
	cmd.Env = append(os.Environ(), "SPIFFA_TEST_BUILDS_HOME="+h.dir, "FAKE_BUILD_SLEEP="+pidfile)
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
	pid := pidsIn(t, pidfile, 1)[0]
	// the build command, a process this test started, should the lane miss it
	stopAtEnd(t, pid)
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	cmd.Wait()
	// the build command dies with the server on Linux (Pdeathsig) and on
	// Windows (the job); on macOS the next start's stopLeftovers ends it
	if runtime.GOOS != "darwin" {
		gone(t, pid)
	}
	if got := h.buildRow(t, first.ID); got.State != "running" {
		t.Fatalf("the build after the kill = %+v, want running; the lane's output:\n%s", got, log.String())
	}
	stray := filepath.Join(h.dir, "tmp", "build-stray")
	if err := os.MkdirAll(filepath.Join(stray, "src"), 0o700); err != nil {
		t.Fatal(err)
	}
	edit(t, dir, "B")

	derivetest.RunBuilds(t, h.builds(t))
	gone(t, pid)
	for _, c := range []struct {
		id, want string
	}{{first.ID, `"A|main|local|fake"`}, {second.ID, `"A|try-b|local|fake"`}} {
		done := h.finished(t, c.id)
		h.mustBeDone(t, done)
		if entry := h.outputFile(t, done, "entry.js"); !strings.Contains(entry, c.want) {
			t.Errorf("build %s's entry.js = %q, want %s from its snapshot", c.id, entry, c.want)
		}
	}
	h.noBuildScratch(t)
}

// A build the server goes away in the middle of is queued again when the
// next server starts, once: when the server goes away in the middle of it
// again, the next start fails it, with its log, which says so, and it
// never runs a third time. Asked for again, it is a new build.
func TestBuildStoppingTheServerTwiceFails(t *testing.T) {
	h := newHome(t)
	p := h.fake(t, derivetest.FakeFolder(t, "A"), derivetest.FakeBuild, 60)
	h.looksWith(t, "char-06", p.ID)
	queued := queueBuild(t, h.builds(t), p, nil)
	// a server claims the build, and goes away; a new one starts
	restart := func() store.ProfileBuild {
		t.Helper()
		var claimed *store.ProfileBuild
		if err := h.st.Write(t.Context(), func(tx *store.Tx) (err error) { claimed, err = tx.ClaimBuild(); return err }); err != nil ||
			claimed == nil || claimed.ID != queued.ID {
			t.Fatalf("the claim: %+v, %v, want %s", claimed, err, queued.ID)
		}
		if err := h.builds(t).start(t.Context()); err != nil {
			t.Fatal(err)
		}
		return h.buildRow(t, queued.ID)
	}
	if got := restart(); got.State != "queued" || got.Error != "" {
		t.Fatalf("the build after the first restart = %+v, want queued", got)
	}
	failed := restart()
	if failed.State != "failed" || failed.Error != store.StoppedMidBuild || failed.Log == "" {
		t.Fatalf("the build after the second restart = %+v, want failed, %q, with its log", failed, store.StoppedMidBuild)
	}
	if log := h.blobText(t, failed.Log); !strings.HasPrefix(log, "spiffa: a snapshot of ") || !strings.HasSuffix(log, "\nspiffa: "+store.StoppedMidBuild+"\n") {
		t.Errorf("its log says %q, want its snapshot, then why it failed", log)
	}
	if fails := h.events(t, "profile.failed"); len(fails) != 1 || fails[0] != `{"error":"`+store.StoppedMidBuild+`","id":"`+queued.ID+`","profile":"fake"}` {
		t.Errorf("profile.failed events %q, want one", fails)
	}
	h.noBuildScratch(t)

	b := h.builds(t)
	derivetest.RunBuilds(t, b)
	again := queueBuild(t, b, p, nil)
	if again.ID == queued.ID {
		t.Fatalf("the build asked for again is %s, the one that failed", again.ID)
	}
	h.mustBeDone(t, h.finished(t, again.ID))
	if got := h.buildRow(t, queued.ID); got.State != "failed" {
		t.Errorf("the build that failed = %+v, want it left failed", got)
	}
}

// Two builds that make the same bytes are one build: the second is the same
// as the first.
func TestSameOutputSameBuild(t *testing.T) {
	h := newHome(t)
	p := h.fake(t, derivetest.FakeFolder(t, "A"), derivetest.FakeBuild, 60)
	b := h.builds(t)
	derivetest.RunBuilds(t, b)
	first := h.finished(t, queueBuild(t, b, p, nil).ID)
	h.mustBeDone(t, first)
	second := h.finished(t, queueBuild(t, b, p, nil).ID)
	h.mustBeDone(t, second)
	if second.ID == first.ID || second.SameAs != first.ID || second.Output != first.Output || first.Output == "" {
		t.Errorf("the second build = %+v, want the same as %s, %s", second, first.ID, first.Output)
	}
	if read, err := h.st.Build(t.Context(), second.ID); err != nil || read.ID != first.ID {
		t.Errorf("Build(the second) = %+v, %v, want the first", read, err)
	}
}

// A build command runs as the argument list it was split into, never
// through a shell: ; is an argument like any other.
func TestCommandRunsWithoutAShell(t *testing.T) {
	h := newHome(t)
	pwned := filepath.Join(t.TempDir(), "pwned")
	b := h.builds(t)
	queued := queueBuild(t, b, h.fake(t, derivetest.FakeFolder(t, "A"), "node build.mjs ; touch '"+pwned+"'", 60), nil)
	derivetest.RunBuilds(t, b)
	done := h.finished(t, queued.ID)
	h.mustBeDone(t, done)
	argv, err := json.Marshal([]string{";", "touch", pwned})
	if err != nil {
		t.Fatal(err)
	}
	if log := h.blobText(t, done.Log); !strings.Contains(log, "argv "+string(argv)) {
		t.Errorf("the build's log says %q, want ;, touch and the path as its arguments", log)
	}
	if _, err := os.Stat(pwned); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s: %v, want no file: a shell ran the command", pwned, err)
	}
}

// A build that finds no room on the disk goes back to the queue, and the
// lane waits before it tries again, on the same snapshot: its command said
// so, and the disk has less than minRoom free. While it waits, its row says
// why, and the profile's assets hear once that it waits, not at each try.
func TestBuildWithoutRoomWaits(t *testing.T) {
	logged := logtest.Capture(t)
	h := newHome(t)
	t.Setenv("FAKE_BUILD_FAIL", "nospace")
	b := h.builds(t)
	b.noRoom = 200 * time.Millisecond
	b.free = func(string) (uint64, error) { return minRoom - 1, nil }
	p := h.fake(t, derivetest.FakeFolder(t, "A"), derivetest.FakeBuild, 60)
	h.looksWith(t, "char-06", p.ID)
	queued := queueBuild(t, b, p, nil)
	stop := derivetest.RunBuilds(t, b)
	derivetest.Eventually(t, "the lane to find no room twice", func() bool { return strings.Count(logged.String(), "found no room on the disk") >= 2 })
	why := "waiting for room: the disk where Spiffa keeps its files has under 256 MiB free; Spiffa tries again every 200ms"
	derivetest.Eventually(t, "the build to wait, saying why", func() bool {
		got := h.buildRow(t, queued.ID)
		return got.State == "queued" && got.Error == why
	})
	if waits := h.events(t, "profile.waiting"); len(waits) != 1 || waits[0] != `{"error":"`+why+`","id":"`+queued.ID+`","profile":"fake"}` {
		t.Errorf("profile.waiting events %q, want one", waits)
	}
	if got := waitingForRoom(noRoomWait); got != "waiting for room: the disk where Spiffa keeps its files has under 256 MiB free; Spiffa tries again every 5 minutes" {
		t.Errorf("the words of the lane's wait: %q", got)
	}
	stop()
	t.Setenv("FAKE_BUILD_FAIL", "")
	derivetest.RunBuilds(t, h.builds(t))
	if done := h.finished(t, queued.ID); done.Error != "" {
		t.Errorf("the build done after its wait says %q", done.Error)
	} else {
		h.mustBeDone(t, done)
	}
}

// looksWith gives asset slug a version that names the profile, so that the
// asset hears of the profile's builds.
func (h home) looksWith(t *testing.T, slug, profileID string) {
	t.Helper()
	err := h.st.Write(t.Context(), func(tx *store.Tx) error {
		a, err := tx.CreateAsset(store.Asset{Slug: slug, Kind: "model", Name: slug})
		if err != nil {
			return err
		}
		_, err = tx.AddVersion(store.Version{AssetID: a.ID, Profile: json.RawMessage(`{"id":"` + profileID + `"}`)})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// events are the payloads of the events of type typ, oldest first.
func (h home) events(t *testing.T, typ string) []string {
	t.Helper()
	list, err := h.st.EventsAfter(t.Context(), 0, store.Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range list {
		if e.Type == typ {
			out = append(out, string(e.Payload))
		}
	}
	return out
}

// A command that says ENOSPC while the disk has room failed on its own, as
// Node does at the system's limit of file watchers: the build fails like
// any other, and the lane goes on at once.
func TestBuildSayingNoRoomWithRoomFails(t *testing.T) {
	logged := logtest.Capture(t)
	h := newHome(t)
	t.Setenv("FAKE_BUILD_FAIL", "watchers")
	b := h.builds(t)
	b.noRoom = time.Hour
	b.free = func(string) (uint64, error) { return minRoom, nil }
	p := h.fake(t, derivetest.FakeFolder(t, "A"), derivetest.FakeBuild, 60)
	queued := queueBuild(t, b, p, nil)
	derivetest.RunBuilds(t, b)
	failed := h.finished(t, queued.ID)
	if failed.State != "failed" || failed.Error != "the build failed (exit 1): see the log" {
		t.Errorf("the build = %s %q, want failed (exit 1)", failed.State, failed.Error)
	}
	if log := h.blobText(t, failed.Log); !strings.Contains(log, "System limit for number of file watchers reached") {
		t.Errorf("the log says %q, want the command's words", log)
	}
	t.Setenv("FAKE_BUILD_FAIL", "")
	h.mustBeDone(t, h.finished(t, queueBuild(t, b, p, map[string]string{"copy": "try-b"}).ID))
	if strings.Contains(logged.String(), "found no room") {
		t.Errorf("the lane found no room: %s", logged.String())
	}
}

// What a build wrote itself does not count: one whose own files leave the
// disk without room fails, rather than wait for room it takes again on
// every try.
func TestBuildFillingTheDiskItselfFails(t *testing.T) {
	h := newHome(t)
	t.Setenv("FAKE_BUILD_FAIL", "nospace")
	b := h.builds(t)
	b.noRoom = time.Hour
	b.free = func(dir string) (uint64, error) {
		if _, err := os.Stat(filepath.Join(dir, "tmp")); err == nil {
			return 0, nil // the build's scratch is still there
		}
		return minRoom, nil
	}
	queued := queueBuild(t, b, h.fake(t, derivetest.FakeFolder(t, "A"), derivetest.FakeBuild, 60), nil)
	derivetest.RunBuilds(t, b)
	if failed := h.finished(t, queued.ID); failed.State != "failed" || failed.Error != "the build failed (exit 1): see the log" {
		t.Errorf("the build = %s %q, want failed (exit 1)", failed.State, failed.Error)
	}
}

// A build over its timeout fails as timed out, also when its command said
// it found no room and the disk has none.
func TestBuildTimeoutSayingNoRoomFails(t *testing.T) {
	h := newHome(t)
	pidfile := filepath.Join(t.TempDir(), "pid")
	t.Setenv("FAKE_BUILD_SLEEP", pidfile)
	t.Setenv("FAKE_BUILD_FAIL", "nospace")
	b := h.builds(t)
	b.noRoom = time.Hour
	b.free = func(string) (uint64, error) { return 0, nil }
	queued := queueBuild(t, b, h.fake(t, derivetest.FakeFolder(t, "A"), derivetest.FakeBuild, 1), nil)
	b.within = untilStarted(t, time.Second, pidfile, 1)
	derivetest.RunBuilds(t, b)
	pid := pidsIn(t, pidfile, 1)[0]
	failed := h.finished(t, queued.ID)
	if failed.State != "failed" || failed.Error != "the build timed out after 1 s: see the log" {
		t.Errorf("the build = %s %q, want failed, timed out after 1 s", failed.State, failed.Error)
	}
	gone(t, pid)
}

// Only the system's refusal of Spiffa's own write is a full disk (ENOSPC,
// EDQUOT); a tool's words are not.
func TestBuildNoRoomIsTheSystems(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{&fs.PathError{Op: "write", Path: "build.log", Err: syscall.ENOSPC}, true},
		{fmt.Errorf("storing the build's output: %w", &os.LinkError{Op: "rename", Old: "a", New: "b", Err: syscall.EDQUOT}), true},
		{errors.New("node: exit status 1: Error: ENOSPC: no space left on device, write"), false},
		{errors.New("node: exit status 1: Error: ENOSPC: System limit for number of file watchers reached"), false},
	} {
		if got := diskFull(c.err); got != c.want {
			t.Errorf("diskFull(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}

// freeSpace measures the room on the disk of a folder.
func TestFreeSpaceIsSomething(t *testing.T) {
	if free, err := freeSpace(t.TempDir()); err != nil || free == 0 {
		t.Errorf("freeSpace = %d, %v", free, err)
	}
}

// A build asked for while the lane's start-up is slow, its write failing
// and tried again, gives up with the request's context: the start-up never
// keeps a request waiting longer, and the request leaves no snapshot and
// no build. Once the start-up is written, the lane goes on, and a build
// asked for runs.
func TestBuildAskedForDuringSlowStartGivesUp(t *testing.T) {
	logged := logtest.Capture(t)
	h := newHome(t)
	p := h.fake(t, derivetest.FakeFolder(t, "A"), derivetest.FakeBuild, 60)
	// a build a server left running, which the start-up queues again
	left := queueBuild(t, h.builds(t), p, nil)
	if err := h.st.Write(t.Context(), func(tx *store.Tx) error { _, err := tx.ClaimBuild(); return err }); err != nil {
		t.Fatal(err)
	}
	mend := derivetest.BreakWrites(t, h.dir, "profile_builds", "UPDATE", "OLD.state = 'running'")
	b := h.builds(t)
	b.writeRetry = 10 * time.Millisecond
	derivetest.RunBuilds(t, b)
	derivetest.Eventually(t, "the start-up's write to fail", func() bool { return strings.Contains(logged.String(), "starting the build lane: ") })

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	answered := make(chan error, 1)
	go func() {
		_, err := b.Queue(ctx, p, map[string]string{"copy": "try-b"}, nil)
		answered <- err
	}()
	select {
	case err := <-answered:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("a build asked for during the start-up: %v, want the request's deadline", err)
		}
	case <-time.After(5 * time.Second):
		mend()
		t.Fatal("a build asked for during the start-up still waits, 5 s after its request's deadline")
	}
	if builds, err := h.st.Builds(t.Context(), "", p.ID, 0); err != nil || len(builds) != 1 || builds[0].ID != left.ID {
		t.Errorf("the builds after the request gave up: %+v, %v, want %s alone", builds, err, left.ID)
	}
	if scratch := h.buildScratch(t); len(scratch) != 1 || filepath.Base(scratch[0]) != "build-"+left.ID {
		t.Errorf("build folders %v, want %s's alone", scratch, left.ID)
	}

	mend()
	h.mustBeDone(t, h.finished(t, left.ID))
	h.mustBeDone(t, h.finished(t, queueBuild(t, b, p, map[string]string{"copy": "try-b"}).ID))
}

// Queue takes a snapshot without the lane's lock, so the lane's start
// leaves alone the folder of a snapshot being taken, which no build has
// yet, and removes the folders of none.
func TestStartLeavesSnapshotsBeingTaken(t *testing.T) {
	h := newHome(t)
	b := h.builds(t)
	b.taking.Store("taking", true)
	taking, stray := b.folder("taking"), b.folder("stray")
	for _, dir := range []string{taking, stray} {
		if err := os.MkdirAll(filepath.Join(dir, "src"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if left := h.buildScratch(t); !slices.Equal(left, []string{taking}) {
		t.Errorf("build folders %v, want the snapshot being taken alone", left)
	}
}

// A build asked for while one of the same arguments runs is a new build on
// a snapshot taken now, queued behind it; asked for again while that one is
// queued, it is joined, and the build takes the newer snapshot and note: the
// build answered always has the folder as it was when it was asked for.
func TestBuildAskedForWhileOneRunsQueuesAnother(t *testing.T) {
	h := newHome(t)
	dir := derivetest.FakeFolder(t, "A")
	pidfile := filepath.Join(t.TempDir(), "pid")
	t.Setenv("FAKE_BUILD_SLEEP", pidfile)
	p := h.fake(t, dir, derivetest.FakeBuild, 60)
	b := h.builds(t)
	first := queueBuild(t, b, p, nil)
	derivetest.RunBuilds(t, b)
	pid := pidsIn(t, pidfile, 1)[0]
	if got := h.buildRow(t, first.ID); got.State != "running" {
		t.Fatalf("the first build = %+v, want running", got)
	}

	edit(t, dir, "B")
	second, err := b.Queue(t.Context(), p, nil, json.RawMessage(`{"asked":2}`))
	if err != nil || second.ID == first.ID || second.State != "queued" {
		t.Fatalf("a build asked for while one runs = %+v, %v, want a new one queued", second, err)
	}
	edit(t, dir, "C")
	third, err := b.Queue(t.Context(), p, nil, json.RawMessage(`{"asked":3}`))
	if err != nil || third.ID != second.ID || string(third.Source) != `{"asked":3}` {
		t.Fatalf("a build asked for again = %+v, %v, want %s joined, with the newer note", third, err, second.ID)
	}
	if left := h.buildScratch(t); len(left) != 2 {
		t.Errorf("build folders %v, want the running build's and the queued one's", left)
	}

	t.Setenv("FAKE_BUILD_SLEEP", "")
	// the first build's own process, whose PID it wrote, which runs
	running, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := running.Kill(); err != nil {
		t.Fatal(err)
	}
	if failed := h.finished(t, first.ID); failed.State != "failed" {
		t.Errorf("the killed build = %+v, want failed", failed)
	}
	done := h.finished(t, second.ID)
	h.mustBeDone(t, done)
	if entry := h.outputFile(t, done, "entry.js"); !strings.Contains(entry, `"C|main|local|fake"`) {
		t.Errorf("the queued build's entry.js = %q, want the source as it was last asked for, C", entry)
	}
	h.noBuildScratch(t)
}

// Two requests for one build whose snapshots are done in the reverse order
// of the requests: the later request's, done first, is queued, and the
// earlier one joins it and drops its own snapshot and note, which are
// older, so the build answered to both has the folder as the later request
// found it. A build an earlier server queued has an older snapshot than any
// request to this one takes: a request joins it with its own.
func TestBuildJoinKeepsTheNewerSnapshot(t *testing.T) {
	h := newHome(t)
	dir := derivetest.FakeFolder(t, "A")
	p := h.fake(t, dir, derivetest.FakeBuild, 60)
	b := h.builds(t)
	copied, finish := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	b.snapshot = func(ctx context.Context, p store.Profile, dir string) error {
		err := takeSnapshot(ctx, p, dir)
		if calls.Add(1) == 1 {
			// the first request's copy, of the folder as it was then, is done last
			close(copied)
			select {
			case <-finish:
			case <-ctx.Done():
			}
		}
		return err
	}
	type answer struct {
		build store.ProfileBuild
		err   error
	}
	first := make(chan answer, 1)
	go func() {
		build, err := b.Queue(t.Context(), p, nil, json.RawMessage(`{"asked":1}`))
		first <- answer{build, err}
	}()
	<-copied
	edit(t, dir, "B")
	later, err := b.Queue(t.Context(), p, nil, json.RawMessage(`{"asked":2}`))
	if err != nil || later.State != "queued" {
		t.Fatalf("the later request = %+v, %v, want a build queued", later, err)
	}
	close(finish)
	earlier := <-first
	if earlier.err != nil || earlier.build.ID != later.ID || string(earlier.build.Source) != `{"asked":2}` {
		t.Fatalf("the earlier request, its snapshot done last = %+v, %v, want %s joined, with the later request's note",
			earlier.build, earlier.err, later.ID)
	}
	if read := h.buildRow(t, later.ID); string(read.Source) != `{"asked":2}` {
		t.Errorf("the build joined = %+v, want the later request's note", read)
	}
	if left := h.buildScratch(t); !slices.Equal(left, []string{b.folder(later.ID)}) {
		t.Errorf("build folders %v, want the queued build's alone", left)
	}

	edit(t, dir, "C")
	before := queueBuild(t, h.builds(t), p, map[string]string{"copy": "try-b"})
	edit(t, dir, "D")
	joined, err := b.Queue(t.Context(), p, map[string]string{"copy": "try-b"}, json.RawMessage(`{"asked":3}`))
	if err != nil || joined.ID != before.ID || string(joined.Source) != `{"asked":3}` {
		t.Fatalf("a request for a build an earlier server queued = %+v, %v, want %s joined, with this request's note", joined, err, before.ID)
	}

	derivetest.RunBuilds(t, b)
	for _, c := range []struct {
		id, want string
	}{{later.ID, `"B|main|local|fake"`}, {before.ID, `"D|try-b|local|fake"`}} {
		done := h.finished(t, c.id)
		h.mustBeDone(t, done)
		if entry := h.outputFile(t, done, "entry.js"); !strings.Contains(entry, c.want) {
			t.Errorf("build %s's entry.js = %q, want %s, from the newer snapshot", c.id, entry, c.want)
		}
	}
	h.noBuildScratch(t)
}

// A queued build whose folder is gone, as after a crash between Windows'
// renames or a removal by hand, takes the snapshot of the request that
// joins it, under its own name, and builds from that.
func TestBuildJoinedWithItsFolderGoneTakesTheNewSnapshot(t *testing.T) {
	h := newHome(t)
	dir := derivetest.FakeFolder(t, "A")
	p := h.fake(t, dir, derivetest.FakeBuild, 60)
	b := h.builds(t)
	queued := queueBuild(t, b, p, nil)
	if err := RemoveAll(b.folder(queued.ID)); err != nil {
		t.Fatal(err)
	}
	edit(t, dir, "B")
	joined, err := b.Queue(t.Context(), p, nil, json.RawMessage(`{"asked":2}`))
	if err != nil || joined.ID != queued.ID || string(joined.Source) != `{"asked":2}` {
		t.Fatalf("a request for a queued build whose folder is gone = %+v, %v, want %s joined, with this request's note", joined, err, queued.ID)
	}
	if left := h.buildScratch(t); !slices.Equal(left, []string{b.folder(queued.ID)}) {
		t.Errorf("build folders %v, want the queued build's alone", left)
	}

	derivetest.RunBuilds(t, b)
	done := h.finished(t, queued.ID)
	h.mustBeDone(t, done)
	if entry := h.outputFile(t, done, "entry.js"); !strings.Contains(entry, `"B|main|local|fake"`) {
		t.Errorf("the build's entry.js = %q, want the joining request's snapshot, B", entry)
	}
	h.noBuildScratch(t)
}

// loudBuild is a build that prints 10 MiB, outputLine(0) to
// outputLine(loudLines-1), then writes out/entry.js.
const loudBuild = `import { mkdirSync, writeFileSync } from 'node:fs';
let chunk = '';
for (let i = 0; i < 163840; i++) {
  chunk += 'line ' + String(i).padStart(8, '0') + ' ' + 'x'.repeat(49) + '\n';
  if (chunk.length >= 65536) {
    process.stdout.write(chunk);
    chunk = '';
  }
}
process.stdout.write(chunk);
mkdirSync('out', { recursive: true });
writeFileSync('out/entry.js', 'export const loud = true;\n');`

// loudLines is how many lines loudBuild prints, of 64 bytes each: 10 MiB.
const loudLines = (10 << 20) / 64

// outputLine is the line i of loudBuild's output.
func outputLine(i int) string {
	return fmt.Sprintf("line %08d %s\n", i, strings.Repeat("x", 49))
}

// A build's log keeps the first MiB and the last MiB of what its command
// printed, with a line between them that says how many bytes it left out.
func TestBuildLogKeepsHeadAndTail(t *testing.T) {
	h := newHome(t)
	dir := derivetest.FakeFolder(t, "A")
	if err := os.WriteFile(filepath.Join(dir, "loud.mjs"), []byte(loudBuild), 0o644); err != nil {
		t.Fatal(err)
	}
	b := h.builds(t)
	queued := queueBuild(t, b, h.fake(t, dir, "node loud.mjs", 60), nil)
	derivetest.RunBuilds(t, b)
	done := h.finished(t, queued.ID)
	h.mustBeDone(t, done)

	var want strings.Builder
	want.WriteString("spiffa: running node loud.mjs\n")
	kept := (1 << 20) / len(outputLine(0))
	for i := range kept {
		want.WriteString(outputLine(i))
	}
	want.WriteString("… 8388608 bytes left out …\n")
	for i := loudLines - kept; i < loudLines; i++ {
		want.WriteString(outputLine(i))
	}
	want.WriteString("spiffa: stored the 1 files of out as build " + done.Output + "\n")
	log := h.blobText(t, done.Log)
	_, after, found := strings.Cut(log, "\n")
	if !strings.HasPrefix(log, "spiffa: a snapshot of ") || !found || after != want.String() {
		t.Errorf("the log of a build that printed 10 MiB has %d bytes, %q … %q; want the snapshot's line, then %d bytes, %q … %q",
			len(log), head(log), log[max(0, len(log)-200):], want.Len(), head(want.String()), want.String()[want.Len()-200:])
	}
}

// head is the start of a long text.
func head(text string) string {
	return text[:min(200, len(text))]
}

// A build gets no variable of Spiffa's own (SPIFFA_*), so that no renderer comes
// to depend on Spiffa; the rest of the server's environment it gets.
func TestBuildSeesNoSpiffaVariables(t *testing.T) {
	t.Setenv("SPIFFA_HOME", "/home/someone/.spiffa")
	t.Setenv("SPIFFA_PORT", "7531")
	t.Setenv("GAME_KEEP", "kept")
	h := newHome(t)
	dir := derivetest.FakeFolder(t, "A")
	script := `import { mkdirSync, writeFileSync } from 'node:fs';
mkdirSync('out', { recursive: true });
const seen = Object.keys(process.env).filter((k) => k.startsWith('SPIFFA_') || k === 'GAME_KEEP').sort();
writeFileSync('out/entry.js', 'export const env = ' + JSON.stringify(seen) + ';\n');`
	if err := os.WriteFile(filepath.Join(dir, "env.mjs"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	b := h.builds(t)
	queued := queueBuild(t, b, h.fake(t, dir, "node env.mjs", 60), nil)
	derivetest.RunBuilds(t, b)
	done := h.finished(t, queued.ID)
	h.mustBeDone(t, done)
	if entry := h.outputFile(t, done, derivetest.FakeEntry); entry != `export const env = ["GAME_KEEP"];`+"\n" {
		t.Errorf("the build saw %q, want GAME_KEEP alone", entry)
	}
}

// stopping is a context that has ended, as the server's does when it stops
// right as a build finishes, whose end nothing waiting on it sees.
type stopping struct{ context.Context }

func (stopping) Err() error { return context.Canceled }

// A build that finished as the server stops is recorded, not queued again:
// its output is in the store already.
func TestBuildFinishedAsTheServerStopsIsRecorded(t *testing.T) {
	h := newHome(t)
	b := h.builds(t)
	queued := queueBuild(t, b, h.fake(t, derivetest.FakeFolder(t, "A"), derivetest.FakeBuild, 60), nil)
	var claimed *store.ProfileBuild
	if err := h.st.Write(t.Context(), func(tx *store.Tx) (err error) { claimed, err = tx.ClaimBuild(); return err }); err != nil || claimed == nil {
		t.Fatalf("the claim: %+v, %v", claimed, err)
	}
	if got := b.run(stopping{context.Background()}, *claimed); got != ran {
		t.Errorf("run = %d, want ran", got)
	}
	done := h.buildRow(t, queued.ID)
	h.mustBeDone(t, done)
	if entry := h.outputFile(t, done, "entry.js"); !strings.Contains(entry, `"A|main|local|fake"`) {
		t.Errorf("the build's entry.js = %q", entry)
	}
	h.noBuildScratch(t)
}

// Spiffa removes and stores only what a build writes in its snapshot: an
// output folder in the snapshot's node_modules, which leads to the
// profile's own, fails the build before anything is removed or run, and
// the user's files stay as they were.
func TestBuildOutputInNodeModulesFails(t *testing.T) {
	h := newHome(t)
	dir := derivetest.FakeFolder(t, "A")
	precious := filepath.Join(dir, "node_modules", "cache", "precious.txt")
	if err := errors.Join(os.MkdirAll(filepath.Dir(precious), 0o755), os.WriteFile(precious, []byte("the user's"), 0o644)); err != nil {
		t.Fatal(err)
	}
	before := tree(t, dir)
	p := h.fake(t, dir, derivetest.FakeBuild, 60)
	p.Out = "node_modules/cache"
	if err := h.st.Write(t.Context(), func(tx *store.Tx) error { _, err := tx.PutProfile(p); return err }); err != nil {
		t.Fatal(err)
	}
	b := h.builds(t)
	queued := queueBuild(t, b, p, nil)
	derivetest.RunBuilds(t, b)
	failed := h.finished(t, queued.ID)
	said := "the output folder " + filepath.Join("node_modules", "cache") + " goes through the link node_modules, which may lead out of the build's copy: " +
		"Spiffa removes and stores only what the build writes in its copy"
	if failed.State != "failed" || failed.Error != said+": see the log" {
		t.Errorf("the build = %s %q, want failed, %q", failed.State, failed.Error, said)
	}
	if log := h.blobText(t, failed.Log); !strings.Contains(log, "spiffa: "+said+"\n") || strings.Contains(log, "spiffa: running") {
		t.Errorf("the log says %q, want the link's words, and no command run", log)
	}
	if after := tree(t, dir); !maps.Equal(before, after) {
		t.Errorf("the profile's folder changed: %v, was %v", after, before)
	}
}

// A build that makes its output folder a link, leading out of its
// snapshot, fails: nothing is moved out of where the link leads.
func TestBuildOutputMadeALinkFails(t *testing.T) {
	h := newHome(t)
	dir := derivetest.FakeFolder(t, "A")
	elsewhere := t.TempDir()
	if err := os.WriteFile(filepath.Join(elsewhere, "precious.txt"), []byte("someone's"), 0o644); err != nil {
		t.Fatal(err)
	}
	script := `import { symlinkSync, writeFileSync } from 'node:fs';
symlinkSync(process.argv[2], 'out', 'junction'); // a junction on Windows, which needs no rights
writeFileSync('out/entry.js', 'export const x = 1;\n');`
	if err := os.WriteFile(filepath.Join(dir, "link.mjs"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	b := h.builds(t)
	queued := queueBuild(t, b, h.fake(t, dir, "node link.mjs '"+elsewhere+"'", 60), nil)
	derivetest.RunBuilds(t, b)
	failed := h.finished(t, queued.ID)
	if want := "the output folder out is a link, which may lead out of the build's copy: Spiffa removes and stores only what the build writes in its copy: see the log"; failed.State != "failed" || failed.Error != want {
		t.Errorf("the build = %s %q, want failed, %q", failed.State, failed.Error, want)
	}
	for name, text := range map[string]string{"precious.txt": "someone's", "entry.js": "export const x = 1;\n"} {
		if got, err := os.ReadFile(filepath.Join(elsewhere, name)); err != nil || string(got) != text {
			t.Errorf("%s where the link led: %q, %v, want it as written", name, got, err)
		}
	}
}

// A build that hard-links a file of the user's into its output stores a
// copy of it: the user's file keeps its mode and bytes.
func TestBuildHardLinkedOutputIsCopied(t *testing.T) {
	h := newHome(t)
	dir := derivetest.FakeFolder(t, "A")
	theirs := filepath.Join(dir, "node_modules", "fake", "index.js")
	before, err := os.Stat(theirs)
	if err != nil {
		t.Fatal(err)
	}
	script := `import { linkSync, mkdirSync } from 'node:fs';
mkdirSync('out');
linkSync('node_modules/fake/index.js', 'out/entry.js');`
	if err := os.WriteFile(filepath.Join(dir, "hardlink.mjs"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	b := h.builds(t)
	queued := queueBuild(t, b, h.fake(t, dir, "node hardlink.mjs", 60), nil)
	derivetest.RunBuilds(t, b)
	done := h.finished(t, queued.ID)
	h.mustBeDone(t, done)
	if entry := h.outputFile(t, done, "entry.js"); entry != "module.exports = { tag: 'fake' };\n" {
		t.Errorf("the build's entry.js = %q", entry)
	}
	after, err := os.Stat(theirs)
	if err != nil || after.Mode() != before.Mode() {
		t.Errorf("the user's file after the build: %v, %v, want mode %v", after, err, before.Mode())
	}
}

// fakeOrphan is a build that starts a child as npm starts its own, which
// ignores SIGTERM, writes its PID to $FAKE_PIDS.late, then writes
// out/late.js again and again; the build writes its own PID to $FAKE_PIDS,
// then waits, unless FAKE_PHASE is second, when it builds at once, slowly.
const fakeOrphan = `import { spawn } from 'node:child_process';
import { appendFileSync, mkdirSync, writeFileSync } from 'node:fs';
mkdirSync('out', { recursive: true });
if (process.env.FAKE_PHASE === 'second') {
  writeFileSync('out/entry.js', 'export const run = "second";\n');
  await new Promise((wake) => setTimeout(wake, 1000));
  process.exit(0);
}
spawn(process.execPath, ['late.mjs'], { stdio: 'ignore' });
appendFileSync(process.env.FAKE_PIDS, process.pid + '\n');
setInterval(() => {}, 1000);`

const fakeLate = `import { appendFileSync, mkdirSync, writeFileSync } from 'node:fs';
process.on('SIGTERM', () => {});
appendFileSync(process.env.FAKE_PIDS + '.late', process.pid + '\n');
setInterval(() => {
  mkdirSync('out', { recursive: true });
  writeFileSync('out/late.js', 'export const from = "the orphan of the killed run";\n');
}, 50);`

// stopAtEnd kills the process pid when the test ends, should it still
// run. It holds the process from now on, while the caller knows it runs (a
// pidfd on Linux, a handle on Windows), so that no later process with the
// same PID is ever killed; on macOS the hold is the PID alone.
func stopAtEnd(t *testing.T, pid int) {
	t.Helper()
	p, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		p.Kill()
		p.Release()
	})
}

// sleeper starts a process of this test's with the environment variable
// kv, which the test kills when it ends, and returns it.
func sleeper(t *testing.T, kv string) *exec.Cmd {
	t.Helper()
	// not the system's sleep: macOS tells nobody the environment of its own
	// programs
	cmd := exec.Command(testenv.FakeProgram(t, t.TempDir(), "sleeper"))
	cmd.Env = append(os.Environ(), kv)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	return cmd
}

// A server killed mid-build leaves what the build command started running,
// as npm's sh, node and vite, and on macOS the command itself: before the
// build runs again in its folder, the lane stops every process of its user
// with the build's own TMPDIR, SIGKILL after SIGTERM for one that ignores
// it, and logs each; so nothing the killed run writes gets into the
// rerun's output. A process with another TMPDIR, one under the build's
// included, is left alone.
func TestBuildRerunStopsWhatTheKilledRunLeft(t *testing.T) {
	testenv.SkipOnWindows(t, "a killed server's job ends its builds; nothing is left over")
	logged := logtest.Capture(t)
	h := newHome(t)
	dir := derivetest.FakeFolder(t, "A")
	for name, text := range map[string]string{"orphan.mjs": fakeOrphan, "late.mjs": fakeLate} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p := h.fake(t, dir, "node orphan.mjs", 60)
	first := queueBuild(t, h.builds(t), p, nil)
	pidfile := filepath.Join(t.TempDir(), "pids")

	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperBuildsProcess$")
	cmd.Env = append(os.Environ(), "SPIFFA_TEST_BUILDS_HOME="+h.dir, "FAKE_PIDS="+pidfile, "FAKE_PHASE=first")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pids := append(pidsIn(t, pidfile, 1), pidsIn(t, pidfile+".late", 1)...)
	// the build command and its orphan, processes this test started, should
	// the lane miss them
	for _, pid := range pids {
		stopAtEnd(t, pid)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	cmd.Wait()
	// the build command dies with the server on Linux (Pdeathsig); on macOS
	// it lives on, with the build's TMPDIR, until the rerun stops it
	if runtime.GOOS == "linux" {
		gone(t, pids[0])
	}
	if !proc.Alive(pids[1]) {
		t.Fatal("the build's child is gone after the kill, want it running, as npm's are")
	}
	tmp := filepath.Join(h.dir, "tmp", "build-"+first.ID, "tmp")
	others := []*exec.Cmd{sleeper(t, "TMPDIR="+tmp+"/x"), sleeper(t, "TMPDIR="+tmp+"-x")}

	t.Setenv("FAKE_PHASE", "second")
	b := h.builds(t)
	b.leftoverWait = 300 * time.Millisecond
	derivetest.RunBuilds(t, b)
	gone(t, pids[0])
	gone(t, pids[1])
	done := h.finished(t, first.ID)
	h.mustBeDone(t, done)
	if files := slices.Sorted(maps.Keys(h.manifest(t, done).Files)); !slices.Equal(files, []string{"entry.js"}) {
		t.Errorf("the rerun stored %v, want its own entry.js alone", files)
	}
	for _, sig := range []string{"SIGTERM", "SIGKILL"} {
		if want := fmt.Sprintf("stopping process %d (%s), which an earlier run of build %s left running", pids[1], sig, first.ID); !strings.Contains(logged.String(), want) {
			t.Errorf("the log does not say %q:\n%s", want, logged.String())
		}
	}
	for _, other := range others {
		if !proc.Alive(other.Process.Pid) {
			t.Errorf("a process with another TMPDIR (%v) ended, want it left running", other.Env[len(other.Env)-1])
		}
	}
}

// A build the lane finds still running when it claims the next is one
// whose end could not be written: what its run left running is stopped too
// before it runs again.
func TestBuildFoundRunningStopsItsLeftovers(t *testing.T) {
	testenv.SkipOnWindows(t, "a killed server's job ends its builds; nothing is left over")
	logged := logtest.Capture(t)
	h := newHome(t)
	p := h.fake(t, derivetest.FakeFolder(t, "A"), derivetest.FakeBuild, 60)
	b := h.builds(t)
	b.wakeEvery = time.Hour
	derivetest.RunBuilds(t, b)
	// a build done: the lane has started, and waits for the next
	h.mustBeDone(t, h.finished(t, queueBuild(t, b, p, nil).ID))
	// a build queued and claimed behind the lane's back, as its own claim
	// whose end was never written leaves it
	var claimed *store.ProfileBuild
	err := h.st.Write(t.Context(), func(tx *store.Tx) error {
		if _, _, err := tx.QueueBuild(store.ProfileBuild{ProfileID: p.ID}); err != nil {
			return err
		}
		var err error
		claimed, err = tx.ClaimBuild()
		return err
	})
	if err != nil || claimed == nil {
		t.Fatalf("the claim: %+v, %v", claimed, err)
	}
	left := sleeper(t, "TMPDIR="+filepath.Join(h.dir, "tmp", "build-"+claimed.ID, "tmp"))
	b.Wake()
	if failed := h.finished(t, claimed.ID); failed.State != "failed" || failed.Error != errSnapshotGone.Error() {
		t.Errorf("the build without its snapshot = %s %q", failed.State, failed.Error)
	}
	if want := fmt.Sprintf("stopping process %d (SIGTERM), which an earlier run of build %s left running", left.Process.Pid, claimed.ID); !strings.Contains(logged.String(), want) {
		t.Errorf("the log does not say %q:\n%s", want, logged.String())
	}
}
