package derive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"uuid"

	"github.com/kballard/go-shellquote"

	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/profile"
	"github.com/spiffa/spiffa/internal/store"
)

// BuildLane is the lane of profile builds, as SPIFFA_DERIVE_LANES names it.
const BuildLane = "build"

// The parts of a build's folder, SPIFFA_HOME/tmp/build-<id>: the snapshot of
// the profile's folder, which the build command runs in; its TMPDIR; and
// the log every step of the build writes to.
const (
	snapshotDir = "src"
	buildTmpDir = "tmp"
	buildLog    = "build.log"
)

// Builds is the lane that builds render profiles with their own build
// commands, one build at a time, the oldest first. A build runs on a
// snapshot of its profile's folder taken when it was asked for (Queue), so
// that Spiffa never writes in the folder and nothing changed there later
// gets into it. The queue is the store's profile_builds, so builds survive
// a restart.
type Builds struct {
	st    *store.Store
	fs    *files.Files
	tools Tools
	// mu is the lock of Run's start, which removes the folders of builds
	// that are not queued, and of Queue's write that queues or joins a
	// build: a channel with room for one, held by filling it (lock), so
	// that a request that waits for it gives up with its context.
	mu chan struct{}
	// taking holds the ids of the builds whose snapshots Queue is taking,
	// without mu: start leaves their folders alone.
	taking sync.Map
	// snapshot takes the snapshot of a profile's folder that a build runs
	// on (takeSnapshot); a test may make it slow.
	snapshot func(ctx context.Context, p store.Profile, dir string) error
	// asked numbers Queue's requests in the order they come, and snapshots
	// holds, for each build this lane queued or joined, the number of the
	// request whose snapshot it has (a uint64). Queue reads and writes it
	// under mu, so that two joins of a build never cross; end lets go of a
	// build's number once the build has ended. A build with none, queued
	// before this server started, has an older snapshot than any request
	// to this one takes.
	asked     atomic.Uint64
	snapshots sync.Map
	// wake holds the lane's signal that a build may be queued.
	wake                                     chan struct{}
	wakeEvery, writeRetry, recordFor, noRoom time.Duration
	// leftoverWait is how long stopLeftovers waits for what it stopped to
	// end, after SIGTERM and again after SIGKILL.
	leftoverWait time.Duration
	// within gives a build its time.
	within timeLimit
	// free is the room left on the disk of a path (freeSpace).
	free func(path string) (uint64, error)
	// waiting holds the builds that found no room on the disk since this
	// lane last ran them to an end, so that the profile's assets hear once
	// that one waits (WaitBuild). Only the lane's own loop uses it.
	waiting map[string]bool
}

// minRoom is the room on the disk of the build folders under which a build
// command that says it found no room is believed (roomless).
const minRoom = 256 << 20

// leftoverWait is how long the lane waits for what an earlier run of a
// build left running to end once it is stopped (stopLeftovers).
const leftoverWait = 5 * time.Second

// NewBuilds is the build lane on st and fs, which runs builds with the
// tools' PATH and in their TmpDir; Run works it.
func NewBuilds(st *store.Store, fs *files.Files, tools Tools) *Builds {
	return &Builds{st: st, fs: fs, tools: tools, mu: make(chan struct{}, 1), snapshot: takeSnapshot, wake: make(chan struct{}, 1),
		wakeEvery: wakeEvery, writeRetry: writeRetry, recordFor: recordFor, noRoom: noRoomWait, leftoverWait: leftoverWait,
		within: context.WithTimeout, free: freeSpace, waiting: map[string]bool{}}
}

// ErrNoRoom and ErrFolderGone are why Queue took no snapshot: the disk of
// the build folders has no room for it, or the profile's folder is not
// there.
var (
	ErrNoRoom     = errors.New("no room on the disk for the build's snapshot")
	ErrFolderGone = errors.New("the profile's folder is gone")
)

// Off tells whether SPIFFA_DERIVE_LANES leaves the lane out: Run then runs
// no build.
func (b *Builds) Off() bool {
	return b.tools.Lanes != nil && !slices.Contains(b.tools.Lanes, BuildLane)
}

// folder is the folder of build id.
func (b *Builds) folder(id string) string {
	return filepath.Join(b.tools.TmpDir, "build-"+id)
}

// lock takes mu, or gives up with ctx's error when ctx ends first.
func (b *Builds) lock(ctx context.Context) error {
	select {
	case b.mu <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// unlock lets go of mu.
func (b *Builds) unlock() {
	<-b.mu
}

// Queue asks for a build of the profile p with args, over its argument
// defaults, and source, a note for people. It first takes the snapshot
// the build runs on, then queues the build and wakes the lane. A build of
// the same profile and arguments that is queued, and so has not started,
// is joined instead: it takes this snapshot and note, and its older
// snapshot is dropped; but when it has the snapshot of a request made
// after this one, whose copy was done first, it keeps that and its note,
// and this snapshot is dropped. One that is running is not joined: a new
// build is queued behind it. So the build answered always runs on the
// folder as it was when it was asked for, or as a later request for it
// found it. It returns the build as the store has it; a snapshot the disk
// has no room for is an ErrNoRoom, and one of a folder that is gone an
// ErrFolderGone. Only the write that queues or joins the build holds the
// lane's lock (mu), which Run's start holds while it works: waiting for
// it, Queue gives up with ctx's error when ctx ends.
func (b *Builds) Queue(ctx context.Context, p store.Profile, args map[string]string, source json.RawMessage) (store.ProfileBuild, error) {
	asked := b.asked.Add(1)
	id := uuid.NewV4().String()
	dir := b.folder(id)
	b.taking.Store(id, true)
	defer b.taking.Delete(id)
	if err := b.snapshot(ctx, p, dir); err != nil {
		b.remove(dir)
		if diskFull(err) {
			err = fmt.Errorf("%w: %w", ErrNoRoom, err)
		}
		return store.ProfileBuild{}, err
	}
	if err := b.lock(ctx); err != nil {
		b.remove(dir)
		return store.ProfileBuild{}, err
	}
	defer b.unlock()
	var build store.ProfileBuild
	var isNew bool
	err := b.st.Write(ctx, func(tx *store.Tx) error {
		var err error
		build, isNew, err = tx.QueueBuild(store.ProfileBuild{ID: id, Project: p.Project, ProfileID: p.ID, Args: args, Source: source})
		if err != nil {
			return err
		}
		if isNew {
			b.snapshots.Store(id, asked)
			return nil
		}
		if had, ok := b.snapshots.Load(build.ID); ok && had.(uint64) > asked {
			// it has the snapshot of a later request, and that one's note
			return nil
		}
		if build, err = tx.NoteBuild(build.ID, source); err != nil {
			return err
		}
		// the lane cannot claim the build joined while this write lasts
		if err := b.takeOver(build.ID, dir); err != nil {
			return err
		}
		b.snapshots.Store(build.ID, asked)
		return nil
	})
	// dir now holds no build's snapshot, unless it is the new build's
	if err != nil || !isNew {
		b.remove(dir)
	}
	if err != nil {
		if isNew {
			b.snapshots.Delete(id)
		}
		return store.ProfileBuild{}, err
	}
	if isNew {
		b.Wake()
	}
	return build, nil
}

// takeOver gives build id, which is queued, the snapshot in the build
// folder newer, and newer the folder the build had, by exchanging the two
// (exchange: one step on Linux and macOS, three renames under the lane's
// lock on Windows); a build whose folder is gone takes newer's, by a
// rename that on Windows waits out a file in use (renameFolder), as
// exchange's do.
func (b *Builds) takeOver(id, newer string) error {
	folder := b.folder(id)
	err := exchange(newer, folder)
	if errors.Is(err, fs.ErrNotExist) {
		return renameFolder(newer, folder)
	}
	if err != nil {
		return fmt.Errorf("giving build %s the newer snapshot: %w", id, err)
	}
	return nil
}

// takeSnapshot copies the folder of p, where a link to it leads now, into
// dir's snapshot, through os.Root, so that no link in it leads the copy
// out: every file, gitignored ones too, but the output folder, which the
// build writes afresh; node_modules, the folder's packages, which are
// linked rather than copied; and each .git, a repository's folder or the
// file a worktree has in its place, so that the build's git commands see
// no repository, and the build is read from its snapshot alone. Links are
// copied as links (copyLink; on Windows, junctions or copies), and the
// node_modules links are junctions there (linkFolder). It says what it
// copied in dir's log.
func takeSnapshot(ctx context.Context, p store.Profile, dir string) error {
	failed := func(err error) error { return fmt.Errorf("taking a snapshot of %s: %w", p.Path, err) }
	// a folder that is not there, or is no folder now, is gone
	gone := func(err error) error {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return fmt.Errorf("%w: %w", ErrFolderGone, failed(err))
		}
		return failed(err)
	}
	from, err := links.Resolve(p.Path)
	if err != nil {
		return gone(err)
	}
	src, err := os.OpenRoot(from)
	if err != nil {
		return gone(err)
	}
	defer src.Close()
	to := filepath.Join(dir, snapshotDir)
	if err := os.MkdirAll(to, 0o700); err != nil {
		return failed(err)
	}
	dst, err := os.OpenRoot(to)
	if err != nil {
		return failed(err)
	}
	defer dst.Close()

	out := filepath.ToSlash(filepath.Clean(p.Out))
	var copied, linked int
	err = fs.WalkDir(src.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == "." {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		isLink := entryIsLink(d)
		switch {
		case d.Name() == "node_modules" && (d.IsDir() || isLink):
			linked++
			if err := linkFolder(dst, to, path, filepath.Join(from, filepath.FromSlash(path))); err != nil {
				return err
			}
			return skipDir(d)
		case path == out, d.Name() == ".git":
			return skipDir(d)
		case isLink:
			return copyLink(src, dst, from, to, path)
		case d.IsDir():
			info, err := d.Info()
			if err != nil {
				return err
			}
			return dst.Mkdir(path, info.Mode().Perm()|0o700)
		case d.Type().IsRegular():
			copied++
			return copyFile(src, dst, path)
		}
		// a socket, a pipe or a device is no file of a build
		return nil
	})
	if err != nil {
		return failed(err)
	}
	return appendLog(dir, fmt.Sprintf("spiffa: a snapshot of %s: %d files copied, %d node_modules linked\n", p.Path, copied, linked))
}

// entryIsLink tells whether the entry d of a walk is a link (links.Is). Its
// type says a symlink; an irregular one is asked for its info, as a Windows
// junction is irregular.
func entryIsLink(d fs.DirEntry) bool {
	switch {
	case d.Type()&fs.ModeSymlink != 0:
		return true
	case d.Type()&fs.ModeIrregular == 0:
		return false
	}
	info, err := d.Info()
	return err == nil && links.Is(info)
}

// skipDir skips what is under d in a walk, when d is a folder.
func skipDir(d fs.DirEntry) error {
	if d.IsDir() {
		return fs.SkipDir
	}
	return nil
}

// copyFile copies the file at path in src to path in dst, with its
// permissions, which give its owner reading and writing. A file that is
// no longer a file is left out.
func copyFile(src, dst *os.Root, path string) error {
	in, err := src.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	return copyOpened(in, dst, path)
}

// copyOpened copies the file in, which is open, to path in dst, as
// copyFile does.
func copyOpened(in *os.File, dst *os.Root, path string) error {
	info, err := in.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return err
	}
	out, err := dst.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm()|0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// appendLog adds text to the log in a build's folder dir.
func appendLog(dir, text string) error {
	f, err := os.OpenFile(filepath.Join(dir, buildLog), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	return errors.Join(err, f.Close())
}

// Wake tells the lane that a build may be queued, without waiting.
func (b *Builds) Wake() {
	select {
	case b.wake <- struct{}{}:
	default: // the lane has a wake waiting already
	}
}

// Run works the lane until ctx ends. It starts by queueing again the builds
// a stopped or killed server left running, failing those it went away in
// the middle of twice (store.StoppedMidBuild), and removing the folders in
// tmp of builds that are not queued; a start-up write that fails is tried
// again until it is written, and Run returns its error when ctx ends first.
// Unless SPIFFA_DERIVE_LANES leaves the lane out, it then runs the queued
// builds, and between them waits for one (Wake), or for wakeEvery, and once
// a build found no room on the disk, for noRoom. A build that ctx stops
// goes back to the queue with its snapshot, for the next Run, and what it
// left running is stopped before it runs again (stopLeftovers).
func (b *Builds) Run(ctx context.Context) error {
	if err := b.start(ctx); err != nil {
		return err
	}
	if b.Off() {
		log.Printf("profile builds: the %s lane is off (SPIFFA_DERIVE_LANES)", BuildLane)
		return nil
	}
	tick := time.NewTicker(b.wakeEvery)
	defer tick.Stop()
	for ctx.Err() == nil {
		switch b.next(ctx) {
		case ran:
			continue
		case full:
			select {
			case <-ctx.Done():
			case <-time.After(b.noRoom):
			}
			continue
		}
		select {
		case <-ctx.Done():
		case <-b.wake:
		case <-tick.C:
		}
	}
	return nil
}

// start queues again the builds left running, each of which counts an
// attempt, as the server before went away in the middle of it; stops what
// their runs left running; and fails those on their last attempt
// (failLast). Then it removes the folders of builds that are not queued:
// those a stopped server left of builds that ended, or of snapshots it took
// for builds it never queued. It keeps the folders of snapshots being taken
// (taking), and that of a build still running on its last attempt whose
// failure could not be written yet, which the lane's next claim fails with
// its log. It holds mu, so no build is queued or joined meanwhile, and
// returns ctx's error when ctx ends before it has mu.
func (b *Builds) start(ctx context.Context) error {
	if err := b.lock(ctx); err != nil {
		return fmt.Errorf("the build lane did not start: %w", err)
	}
	defer b.unlock()
	var requeued, last []string
	err := writeUntil(ctx, b.st, b.writeRetry, "starting the build lane", func(tx *store.Tx) error {
		var err error
		requeued, last, err = tx.RequeueRunningBuilds(true)
		return err
	})
	if err != nil {
		return fmt.Errorf("the build lane did not start: %w", err)
	}
	if len(requeued) > 0 {
		log.Printf("profile builds queued again: %d left running", len(requeued))
	}
	b.leftRunning(requeued, last)
	folders, err := filepath.Glob(filepath.Join(b.tools.TmpDir, "build-*"))
	if err != nil {
		return err
	}
	for _, dir := range folders {
		id := strings.TrimPrefix(filepath.Base(dir), "build-")
		if _, taking := b.taking.Load(id); taking {
			continue
		}
		build, err := b.st.Build(ctx, id)
		switch {
		case err == nil && (build.State == "queued" || build.State == "running"):
			continue
		case err != nil && !errors.Is(err, store.ErrNotFound):
			log.Printf("keeping %s: %v", dir, err)
			continue
		}
		b.remove(dir)
	}
	return nil
}

// remove removes a build's folder; one that stays is logged, and the next
// Run's start removes it.
func (b *Builds) remove(dir string) {
	if err := RemoveAll(dir); err != nil {
		log.Printf("removing %s: %v", dir, err)
	}
}

// next claims the oldest queued build and runs it. The lane runs one build
// at a time, so a build still running is one whose end could not be
// written: it is queued again first, and what its run left running is
// stopped; one on its last attempt is failed (failLast).
func (b *Builds) next(ctx context.Context) claimed {
	var build *store.ProfileBuild
	var requeued, last []string
	err := b.st.Write(ctx, func(tx *store.Tx) error {
		var err error
		if requeued, last, err = tx.RequeueRunningBuilds(false); err != nil {
			return err
		}
		build, err = tx.ClaimBuild()
		return err
	})
	if err != nil && ctx.Err() == nil {
		log.Printf("claiming a profile build: %v", err)
	}
	if err != nil {
		return idle
	}
	b.leftRunning(requeued, last)
	if build == nil {
		return idle
	}
	return b.run(ctx, *build)
}

// leftRunning ends the runs of the builds left running
// (store.RequeueRunningBuilds): it stops what they left running, then fails
// those on their last attempt, last (failLast).
func (b *Builds) leftRunning(requeued, last []string) {
	for _, id := range slices.Concat(requeued, last) {
		b.stopLeftovers(id)
	}
	for _, id := range last {
		b.failLast(id)
	}
}

// failLast fails build id, which the server went away in the middle of on
// its last attempt (store.StoppedMidBuild), with its log, which says so
// last; once that is written, its folder is removed.
func (b *Builds) failLast(id string) {
	log.Printf("build %s fails: %s", id, store.StoppedMidBuild)
	if err := appendLog(b.folder(id), "spiffa: "+store.StoppedMidBuild+"\n"); err != nil {
		log.Printf("noting in the log of build %s why it failed: %v", id, err)
	}
	b.end("build "+id, id, profile.Output{}, "", nil, errors.New(store.StoppedMidBuild))
}

// run makes a claimed build and records what came of it, with its log,
// then removes its folder. A build that finished is recorded, also when
// ctx ended meanwhile: its output is in the store already. When ctx ends
// before it finished, as the server stops, it goes back to the queue, and
// so does a build that finds no room on the disk, with why it waits
// (WaitBuild); either keeps its folder.
func (b *Builds) run(ctx context.Context, build store.ProfileBuild) claimed {
	out, entry, release, err := b.attempt(ctx, build, b.folder(build.ID))
	what := "build " + build.ID + " of " + build.ProfileID
	switch {
	case err == nil:
	case ctx.Err() != nil:
		writeRetried(b.st, what, b.writeRetry, b.recordFor, func(tx *store.Tx) error {
			_, _, err := tx.RequeueRunningBuilds(false)
			return err
		})
		return idle
	case diskFull(err):
		log.Printf("%s found no room on the disk; the %s lane waits %s: %v", what, BuildLane, b.noRoom, err)
		first, why := !b.waiting[build.ID], waitingForRoom(b.noRoom)
		b.waiting[build.ID] = true
		writeRetried(b.st, what, b.writeRetry, b.recordFor, func(tx *store.Tx) error { return tx.WaitBuild(build.ID, why, first) })
		return full
	}
	delete(b.waiting, build.ID)
	b.end(what, build.ID, out, entry, release, err)
	return ran
}

// end records how build id, what in the server's log, ended: done with
// out, what it stored, and its entry module, or failed with err; with its
// log. Once that is written, its folder is removed. release lets go of the
// file store's hold that keeps what the build stored until then
// (runAndStore); nil for none.
func (b *Builds) end(what, id string, out profile.Output, entry string, release func(), err error) {
	dir := b.folder(id)
	// the log too stays held until the write that records it
	if release == nil {
		release = b.fs.Hold()
	}
	defer release()
	logBlob, logErr := b.fs.IngestOwned(context.Background(), filepath.Join(dir, buildLog), buildLog)
	if logErr != nil && !errors.Is(logErr, fs.ErrNotExist) {
		log.Printf("storing the log of %s: %v", what, logErr)
	}
	written := writeRetried(b.st, what, b.writeRetry, b.recordFor, func(tx *store.Tx) error {
		if err != nil {
			return tx.FailBuild(id, logBlob, err.Error())
		}
		for _, blob := range out.Blobs {
			if err := tx.AddBlob(blob); err != nil {
				return err
			}
		}
		_, err := tx.FinishBuild(id, out.Manifest, logBlob, out.Hash, entry, nil)
		return err
	})
	if written {
		b.remove(dir)
		b.snapshots.Delete(id)
	}
}

// failure is why a build failed, as its row tells it, sending the reader to
// its log.
type failure string

func (f failure) Error() string { return string(f) + ": see the log" }

// errSnapshotGone fails a build whose folder is not there.
var errSnapshotGone = errors.New("the build's snapshot is gone: ask for the build again")

// waitingForRoom is why a build waits that found no room on the disk, as
// its row tells it while it is queued again (WaitBuild), when the lane
// tries again after wait.
func waitingForRoom(wait time.Duration) string {
	every := wait.String()
	switch {
	case wait == time.Minute:
		every = "minute"
	case wait > time.Minute && wait%time.Minute == 0:
		every = fmt.Sprintf("%d minutes", wait/time.Minute)
	}
	return fmt.Sprintf("waiting for room: the disk where Spiffa keeps its files has under %d MiB free; Spiffa tries again every %s", minRoom>>20, every)
}

// outputLink fails a build whose output folder out, in its snapshot src,
// is a link or is reached through one, before Spiffa removes or stores
// anything there: a link may lead out of the snapshot, as each
// node_modules does to the profile's own, and Spiffa removes and stores
// only what the build writes in its snapshot. What is not there yet is no
// link: the build makes it.
func outputLink(src, out string) error {
	out = filepath.Clean(out)
	if out == "." {
		return nil
	}
	parts := strings.Split(out, string(filepath.Separator))
	for i := range parts {
		part := filepath.Join(parts[:i+1]...)
		info, err := os.Lstat(filepath.Join(src, part))
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return nil
		}
		if err != nil {
			return err
		}
		if !links.Is(info) {
			continue
		}
		const keeps = "which may lead out of the build's copy: Spiffa removes and stores only what the build writes in its copy"
		if part == out {
			return failure(fmt.Sprintf("the output folder %s is a link, %s", out, keeps))
		}
		return failure(fmt.Sprintf("the output folder %s goes through the link %s, %s", out, part, keeps))
	}
	return nil
}

// attempt runs a claimed build in its folder dir, within its profile's
// timeout, and stores what it wrote in the profile's output folder; it
// returns that, the profile's entry module, and the release of the file
// store's hold its store took, which lasts until what it stored is
// recorded (runAndStore). Every step writes to the build's log, and a step
// that fails says why there.
func (b *Builds) attempt(ctx context.Context, build store.ProfileBuild, dir string) (profile.Output, string, func(), error) {
	logFile, err := os.OpenFile(filepath.Join(dir, buildLog), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if errors.Is(err, fs.ErrNotExist) {
		return profile.Output{}, "", nil, errSnapshotGone
	}
	if err != nil {
		return profile.Output{}, "", nil, err
	}
	defer logFile.Close()
	out, entry, release, err := b.runAndStore(ctx, build, dir, logFile)
	if err != nil && ctx.Err() == nil {
		said := err.Error()
		if f, ok := errors.AsType[failure](err); ok {
			said = string(f)
		}
		fmt.Fprintf(logFile, "spiffa: %s\n", said)
	}
	return out, entry, release, err
}

// runAndStore runs a build's command on its snapshot in dir, then stores
// its output, writing to logTo; see attempt. Once the command is done it
// holds the file store (files.Files.Hold), so that no sweep removes what it
// stores before it is recorded, and returns the hold's release with what
// it stored; with an error, nil and no hold.
func (b *Builds) runAndStore(ctx context.Context, build store.ProfileBuild, dir string, logTo io.Writer) (profile.Output, string, func(), error) {
	p, err := b.st.Profile(ctx, build.Project, build.ProfileID)
	if err != nil {
		return profile.Output{}, "", nil, err
	}
	if len(p.BuildCommand) == 0 {
		return profile.Output{}, "", nil, fmt.Errorf("%s has no build command any more", p.ID)
	}
	argv, err := profile.Fill(p.BuildCommand, build.Args, p.ArgDefaults)
	if err != nil {
		return profile.Output{}, "", nil, err
	}
	src := filepath.Join(dir, snapshotDir)
	if _, err := os.Stat(src); err != nil {
		return profile.Output{}, "", nil, errSnapshotGone
	}
	// a build a stopped server left midway starts again without what it
	// wrote; its scratch starts empty
	output, tmp := filepath.Join(src, p.Out), filepath.Join(dir, buildTmpDir)
	if err := outputLink(src, p.Out); err != nil {
		return profile.Output{}, "", nil, err
	}
	if filepath.Clean(p.Out) != "." {
		if err := RemoveAll(output); err != nil {
			return profile.Output{}, "", nil, err
		}
	}
	if err := errors.Join(RemoveAll(tmp), os.Mkdir(tmp, 0o700)); err != nil {
		return profile.Output{}, "", nil, err
	}

	building, cancel := b.within(ctx, time.Duration(p.TimeoutSec)*time.Second)
	defer cancel()
	timedOut := failure(fmt.Sprintf("the build timed out after %d s", p.TimeoutSec))
	fmt.Fprintf(logTo, "spiffa: running %s\n", shellquote.Join(argv...))
	printed, err := openOutputLog(filepath.Join(dir, buildLog))
	if err != nil {
		return profile.Output{}, "", nil, err
	}
	_, err = Exec(building, ExecOptions{Dir: src, TmpDir: tmp, Path: b.tools.BuildPath, NoSpiffaEnv: true, Stdout: printed, Stderr: printed},
		argv[0], argv[1:]...)
	logged := printed.Close()
	// the command may have made its output folder a link
	linked := outputLink(src, p.Out)
	exit, exited := errors.AsType[*exec.ExitError](err)
	switch {
	case err == nil:
	case ctx.Err() != nil:
		return profile.Output{}, "", nil, err
	case errors.Is(context.Cause(building), context.DeadlineExceeded):
		return profile.Output{}, "", nil, timedOut
	case logged != nil && !exited:
		return profile.Output{}, "", nil, fmt.Errorf("writing the build's log: %w", err)
	case !exited:
		return profile.Output{}, "", nil, fmt.Errorf("the build did not run: %w", err)
	case b.roomless(err, dir, written(src, p.Out, tmp, linked == nil)...):
		return profile.Output{}, "", nil, fmt.Errorf("the disk has less than %d MiB free (%w): %w", minRoom>>20, syscall.ENOSPC, err)
	case exit.ExitCode() >= 0:
		return profile.Output{}, "", nil, failure(fmt.Sprintf("the build failed (exit %d)", exit.ExitCode()))
	default:
		return profile.Output{}, "", nil, failure(fmt.Sprintf("the build failed (%s)", exit.ProcessState))
	}
	if logged != nil {
		return profile.Output{}, "", nil, fmt.Errorf("writing the build's log: %w", logged)
	}
	if linked != nil {
		return profile.Output{}, "", nil, linked
	}

	paths, err := profile.Walk(output)
	if errors.Is(err, fs.ErrNotExist) {
		return profile.Output{}, "", nil, failure(fmt.Sprintf("the build wrote no %s folder", p.Out))
	}
	if err != nil {
		return profile.Output{}, "", nil, err
	}
	release := b.fs.Hold()
	stored, err := profile.StoreOutput(building, b.fs, p.ID, p.Entry, paths, nil, func(path string) (files.Blob, error) {
		return b.fs.IngestOwned(building, path, filepath.Base(path))
	})
	if err != nil {
		release()
	}
	switch {
	case err == nil:
	case ctx.Err() != nil:
		return profile.Output{}, "", nil, err
	case errors.Is(context.Cause(building), context.DeadlineExceeded):
		return profile.Output{}, "", nil, timedOut
	case errors.Is(err, profile.ErrNoEntry):
		return profile.Output{}, "", nil, failure(fmt.Sprintf("the build wrote no %s", filepath.Join(p.Out, p.Entry)))
	default:
		return profile.Output{}, "", nil, fmt.Errorf("storing the build's output: %w", err)
	}
	fmt.Fprintf(logTo, "spiffa: stored the %d files of %s as build %s\n", len(paths), p.Out, stored.Hash)
	return stored, p.Entry, release, nil
}

// written are the folders a build writes in its folder that may be
// removed: the output folder out of its snapshot src, unless that is the
// snapshot itself or, as outputLink tells, reached through a link
// (withOutput false), and its scratch tmp.
func written(src, out, tmp string, withOutput bool) []string {
	if filepath.Clean(out) == "." || !withOutput {
		return []string{tmp}
	}
	return []string{filepath.Join(src, out), tmp}
}

// roomless tells whether a build command that failed with err, in the
// build folder dir, failed for want of room on the disk: it said so
// (noRoom's words), and with what it wrote removed (the folders leftovers,
// which its next run starts without), the disk of dir still has less than
// minRoom free. With room to spare the command failed on its own, as Node
// does at the system's limit of file watchers ("ENOSPC: System limit for
// number of file watchers reached"), and the build fails as any other.
func (b *Builds) roomless(err error, dir string, leftovers ...string) bool {
	if !noRoom(err) {
		return false
	}
	for _, path := range leftovers {
		if err := RemoveAll(path); err != nil {
			log.Printf("removing %s: %v", path, err)
		}
	}
	free, err := b.free(dir)
	if err != nil {
		log.Printf("measuring the room on the disk of %s: %v", dir, err)
		return false
	}
	return free < minRoom
}
