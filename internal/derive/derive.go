// Package derive makes the files Spiffa derives from stored ones, such as a
// model's stats or a picture's thumbnail. Each is a row of the store's
// derivatives table, so the queue survives a restart, and a Recipe makes it
// in a lane: a worker that runs one job at a time, so that tools heavy on
// memory never run side by side. A job runs in a scratch folder of its own
// under SPIFFA_HOME/tmp, and what it makes is stored by a rename.
package derive

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/oserr"
	"github.com/spiffa/spiffa/internal/store"
)

// Tools are where the tools are that recipes run, and how.
type Tools struct {
	Node, Chromium string
	// DeriveDir holds the pinned derive tools (config.Config.DeriveDir).
	DeriveDir string
	// BuildPath is the PATH a tool runs with.
	BuildPath string
	// TmpDir is SPIFFA_HOME/tmp, where each job gets its scratch folder.
	TmpDir string
	// Cache holds the tools' caches.
	Cache string
	// Port is the local listener's, for a tool that opens Spiffa's pages.
	Port int
	// FFmpeg and FFprobe are the ffmpeg lanes' tools: SPIFFA_FFMPEG and
	// SPIFFA_FFPROBE.
	FFmpeg, FFprobe string
	// Stamps are the tools' versions, by lane: the ffmpeg lanes' is
	// ffmpeg's (FFmpegStamp), and every other lane's, under "", the node
	// tools': the SHA-256 of DeriveDir's node_modules/.package-lock.json,
	// "none" while they are not installed, or older than their lock file; the
	// browser lane's has the headless shell's version too, once spiffa setup
	// found that it works (RecordBrowser). A
	// row that failed under another stamp of its lane is queued again at
	// start, so installing the tools, or a new ffmpeg, after a failure for
	// want of them makes what failed (StampOf).
	Stamps map[string]string
	// Lanes are the lanes Run works: SPIFFA_DERIVE_LANES, or nil for every
	// recipe's.
	Lanes []string
	// ViewCopyMin is the size in bytes over which a model gets a light
	// copy: SPIFFA_VIEWCOPY_MIN; AudioCopyMin is the size over which a
	// sound gets a light copy, its proxy: SPIFFA_AUDIOCOPY_MIN.
	ViewCopyMin, AudioCopyMin int64
	// refused tells that no job is to run the node tools (Refused).
	refused bool
}

// StampOf is the stamp of the tools of lane (Stamps): its own, else the
// node tools'.
func (t Tools) StampOf(lane string) string {
	if s, ok := t.Stamps[lane]; ok {
		return s
	}
	return t.Stamps[""]
}

// Refused are t when Spiffa could not bring the node tools in DeriveDir up
// to this version, which its log tells with the reason: no job runs them,
// whatever the folder looks like, and what fails for it is made once a start
// could (Stamps). The other tools stay as they are.
func (t Tools) Refused() Tools {
	t.refused = true
	t.Stamps = maps.Clone(t.Stamps)
	if t.Stamps == nil {
		t.Stamps = map[string]string{}
	}
	t.Stamps[""] = notInstalled
	delete(t.Stamps, browserLane)
	return t
}

// installed refuses the node tools that no job is to run, with what to do:
// those Refused, ones with no node to run them, or a folder Installed does.
func (t Tools) installed() error {
	switch {
	case t.refused:
		return missingTool{errors.New(partial(t.DeriveDir))}
	case t.Node == "":
		return missingTool{config.ErrNoNode}
	}
	if err := Installed(t.DeriveDir); err != nil {
		return missingTool{err}
	}
	return nil
}

// missingTool is the failure of a job for want of a tool: one that is not
// there, or that says that it could not start (Exec, cannotStart). It is
// recorded under the stamp of tools that are not there (notInstalled), not
// under the ones the server found as it started: the file is then made by the
// first server that starts with the tool there, also when that is the very
// tool the server had started with.
type missingTool struct{ error }

func (e missingTool) Unwrap() error { return e.error }

// stampOfFailure is the stamp a failure of lane for err is recorded under: a
// tool's own failure (missingTool) as that of tools that are not there, and so
// is any failure of a lane whose programs do not start now (starts).
func (t Tools) stampOfFailure(ctx context.Context, lane string, err error) string {
	if _, missing := errors.AsType[missingTool](err); missing || !t.starts(ctx, lane) {
		return notInstalled
	}
	return t.StampOf(lane)
}

// starts tells whether the programs that lane's jobs run start: whether they
// tell their version. One that its system does not start, as for want of a
// library, ends with a status or a signal that it may also end with for a
// file, so it is asked for something that no file is in. One that does not
// answer in time is taken to start: the machine may be busy. One that the
// tools do not name ran no job.
func (t Tools) starts(ctx context.Context, lane string) bool {
	var programs []string
	version := "-version"
	switch lane {
	case FFmpegLane, TranscodeLane:
		programs = []string{t.FFmpeg, t.FFprobe}
	case "gltf", "image", "vips", browserLane:
		programs, version = []string{t.Node}, "--version"
	}
	ctx, cancel := context.WithTimeout(ctx, stampWait)
	defer cancel()
	for _, program := range programs {
		if program == "" {
			continue
		}
		if _, err := Exec(ctx, ExecOptions{}, program, version); err != nil && ctx.Err() == nil {
			return false
		}
	}
	return true
}

// ToolsFor are the tools cfg names, and their stamps.
func ToolsFor(cfg config.Config) Tools {
	ffmpeg := FFmpegStamp(cfg.FFmpeg)
	t := Tools{Node: cfg.Node, Chromium: Chromium(cfg), DeriveDir: cfg.DeriveDir, BuildPath: cfg.BuildPath,
		TmpDir: files.TmpDir(cfg.Home), Cache: cfg.Cache, Port: cfg.Port, FFmpeg: cfg.FFmpeg, FFprobe: cfg.FFprobe,
		Stamps: map[string]string{FFmpegLane: ffmpeg, TranscodeLane: ffmpeg}, Lanes: cfg.DeriveLanes,
		ViewCopyMin: cfg.ViewCopyMin, AudioCopyMin: cfg.AudioCopyMin}
	t.Stamps[""] = notInstalled
	if t.installed() == nil {
		t.Stamps[""] = stamp(cfg.DeriveDir)
		if b, ok := recordedBrowser(cfg.DeriveDir); ok {
			t.Stamps[browserLane] = t.Stamps[""] + " " + b.Version
			if t.Chromium == "" {
				t.Stamps[browserLane] = notInstalled // it is gone
			}
		}
	}
	return t
}

// notInstalled is the stamp of tools that are not there, and of what failed
// for want of them (Tools.Stamps).
const notInstalled = "none"

// Browser is a headless shell that spiffa setup found to work here: its
// version and its program.
type Browser struct {
	Version string `json:"version"`
	Path    string `json:"path"`
}

// browserRecord is the file beside the npm packages in deriveDir that
// RecordBrowser writes.
func browserRecord(deriveDir string) string {
	return filepath.Join(deriveDir, "node_modules", ".spiffa-browser")
}

// RecordBrowser notes that the headless shell b works for the tools in
// deriveDir, for every program that draws with it (Chromium): the server may
// run with other variables than spiffa setup did, such as
// PLAYWRIGHT_BROWSERS_PATH, and would look for it elsewhere. Its version is
// part of the browser lane's stamp (Tools.Stamps), so that the pictures that
// failed for want of a browser are made once the server starts again.
func RecordBrowser(deriveDir string, b Browser) error {
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return os.WriteFile(browserRecord(deriveDir), append(data, '\n'), 0o600)
}

// recordedBrowser is what RecordBrowser noted last for the tools in
// deriveDir.
func recordedBrowser(deriveDir string) (b Browser, ok bool) {
	data, err := os.ReadFile(browserRecord(deriveDir))
	return b, err == nil && json.Unmarshal(data, &b) == nil && b.Version != ""
}

// Chromium is the headless shell that pictures are taken in: SPIFFA_CHROMIUM's,
// else the one spiffa setup found to work, while it is there; "" leaves it to
// playwright-core to find the one it installed for its own version.
func Chromium(cfg config.Config) string {
	if cfg.Chromium != "" {
		return cfg.Chromium
	}
	if b, ok := recordedBrowser(cfg.DeriveDir); ok {
		if info, err := os.Stat(b.Path); err == nil && info.Mode().IsRegular() {
			return b.Path
		}
	}
	return ""
}

// stamp is the version of the node tools installed in deriveDir
// (Tools.Stamps), of their packages and their scripts: "none" while no job
// runs them, as they are not installed or older than their lock file
// (Installed), so that what failed for it is made once they are.
func stamp(deriveDir string) string {
	if Installed(deriveDir) != nil {
		return notInstalled
	}
	scripts, _ := filepath.Glob(filepath.Join(deriveDir, "*.mjs")) // sorted; it fails only on a bad pattern
	sum := sha256.New()
	for _, path := range append([]string{filepath.Join(deriveDir, "node_modules", ".package-lock.json")}, scripts...) {
		data, err := os.ReadFile(path)
		if err != nil {
			return notInstalled
		}
		fmt.Fprintf(sum, "%s %d\n", filepath.Base(path), len(data))
		sum.Write(data)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// Job is a claimed derivative for a recipe to make: from the blob at
// SourcePath, in Dir, a fresh scratch folder under Tools.TmpDir that is
// removed once the job is done. Files is the file store, for a recipe that
// runs in Spiffa and stores what it makes itself (Result.Blob).
type Job struct {
	Derivative store.Derivative
	SourcePath string
	Dir        string
	Tools      Tools
	Files      *files.Files
}

// ExecOptions are how a job runs a tool: in its folder, which is its
// TMPDIR too, with the build PATH.
func (j Job) ExecOptions() ExecOptions {
	return ExecOptions{Dir: j.Dir, TmpDir: j.Dir, Path: j.Tools.BuildPath}
}

// Result is what a recipe made: the file at Path, under the job's folder,
// which is stored by a rename; Name gives its type by its extension. A
// recipe that stored what it made itself gives it as Blob, and no Path.
// ToolVersion says which tools made it; "" is the tools' stamp.
type Result struct {
	Path, Name, ToolVersion string
	Blob                    files.Blob
}

// Recipe makes one kind of derived file in a lane, within Timeout. Rev
// goes up whenever what it makes changes, so files made before are made
// again. Run returns a Transient error for a failure worth one more try.
// A Quiet recipe's files emit no events: nobody waits for them, as a gzip
// twin is served once it is there.
type Recipe struct {
	Name    string
	Rev     int
	Lane    string
	Timeout time.Duration
	Quiet   bool
	Run     func(ctx context.Context, j Job) (Result, error)
}

// Request asks for a derived file of the blob Source, made by Recipe with
// Params (a JSON object, nil for none). Priority orders a lane's jobs, the
// highest first; below 0 is a backfill, which emits no events. AssetID and
// VersionID are who asks, whom the file's events name.
type Request struct {
	Source, Recipe     string
	Params             any
	Priority           int
	AssetID, VersionID string
}

const (
	// retryAfter is how long a transient failure waits for its retry.
	retryAfter = time.Minute
	// wakeEvery is how often an idle lane looks for jobs that came due,
	// such as a retry, without a request waking it.
	wakeEvery = 30 * time.Second
	// writeRetry is how long the queue waits to try a failed write of its
	// own again, as a full or busy disk refuses it; each next try waits
	// twice as long, up to writeRetryMax.
	writeRetry, writeRetryMax = 250 * time.Millisecond, 10 * time.Second
	// recordFor is how long a job's result is tried to be written, the
	// server's stop notwithstanding.
	recordFor = time.Minute
	// noRoomWait is how long a lane waits to claim its next job once a job
	// found no room on the disk.
	noRoomWait = 5 * time.Minute
)

// Queue runs the recipes' jobs, one lane at a time each.
type Queue struct {
	st      *store.Store
	fs      *files.Files
	tools   Tools
	recipes []Recipe
	byName  map[string]Recipe
	// wake holds a lane's signal that a job may be due.
	wake                                                 map[string]chan struct{}
	retryAfter, wakeEvery, writeRetry, recordFor, noRoom time.Duration
	// within gives a job its time.
	within timeLimit
	// ended holds, by lane, a channel closed as the lane's next job ends
	// (Await), made on first need.
	endedMu sync.Mutex
	ended   map[string]chan struct{}
	// begun tells that Run queued what there was to make, and again how many
	// of it an earlier server left or failed (Making).
	begun atomic.Bool
	again atomic.Int64
}

// timeLimit gives what it bounds the time d: after it the context has ended, its
// cause context.DeadlineExceeded. It is context.WithTimeout, but for a test that
// says itself when the time is over.
type timeLimit func(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc)

// New is a queue of recipes on st and fs; Run works it.
func New(st *store.Store, fs *files.Files, tools Tools, recipes ...Recipe) *Queue {
	q := &Queue{st: st, fs: fs, tools: tools, recipes: recipes, byName: map[string]Recipe{},
		wake: map[string]chan struct{}{}, retryAfter: retryAfter, wakeEvery: wakeEvery, writeRetry: writeRetry,
		recordFor: recordFor, noRoom: noRoomWait, within: context.WithTimeout, ended: map[string]chan struct{}{}}
	for _, r := range recipes {
		q.byName[r.Name] = r
		if q.wake[r.Lane] == nil {
			q.wake[r.Lane] = make(chan struct{}, 1)
		}
	}
	return q
}

// Recipes are the queue's recipes.
func (q *Queue) Recipes() []Recipe {
	return slices.Clone(q.recipes)
}

// noRecipeError is a request of a derived file Spiffa does not make.
type noRecipeError string

func (e noRecipeError) Error() string {
	return fmt.Sprintf("Spiffa makes no thumbnail or preview %q", string(e))
}
func (noRecipeError) Unwrap() error { return store.ErrInvalid }

// row is the queue's row of a request, at its recipe's rev; a quiet
// recipe's names no asset.
func (q *Queue) row(r Request) (store.Derivative, error) {
	recipe, ok := q.byName[r.Recipe]
	if !ok {
		return store.Derivative{}, noRecipeError(r.Recipe)
	}
	hash, params, err := store.ParamsHash(r.Params)
	if err != nil {
		return store.Derivative{}, err
	}
	d := store.Derivative{DerivativeKey: store.DerivativeKey{Source: r.Source, Recipe: r.Recipe, Rev: recipe.Rev, ParamsHash: hash},
		Params: params, Lane: recipe.Lane, Priority: r.Priority, AssetID: r.AssetID, VersionID: r.VersionID}
	if recipe.Quiet {
		d.AssetID, d.VersionID = "", ""
	}
	return d, nil
}

// Request queues a derived file, at the recipe's rev, unless it is queued,
// made or failed already: then it returns that row as it is (a failed one
// runs again only through Retry). A queued one wakes its lane.
func (q *Queue) Request(ctx context.Context, r Request) (store.Derivative, error) {
	d, err := q.row(r)
	if err != nil {
		return store.Derivative{}, err
	}
	err = q.st.Write(ctx, func(tx *store.Tx) error {
		d, err = tx.EnqueueDerivative(d)
		return err
	})
	if err != nil {
		return store.Derivative{}, err
	}
	if d.State == "queued" {
		q.wakeLane(d.Lane)
	}
	return d, nil
}

// RequestAll asks for each of requests as Request does, in one write, so
// that the files of a version, or of a backfill, are queued at once or not
// at all, and in one transaction rather than one each. A request of a
// recipe the queue does not make fails them all before anything is
// written.
func (q *Queue) RequestAll(ctx context.Context, requests []Request) error {
	rows := make([]store.Derivative, 0, len(requests))
	for _, r := range requests {
		d, err := q.row(r)
		if err != nil {
			return err
		}
		rows = append(rows, d)
	}
	woken := map[string]bool{}
	err := q.st.Write(ctx, func(tx *store.Tx) error {
		clear(woken)
		for _, d := range rows {
			d, err := tx.EnqueueDerivative(d)
			if err != nil {
				return err
			}
			woken[d.Lane] = woken[d.Lane] || d.State == "queued"
		}
		return nil
	})
	if err != nil {
		return err
	}
	for lane, queued := range woken {
		if queued {
			q.wakeLane(lane)
		}
	}
	return nil
}

// Await asks for r (Request), then waits until its row is done or failed,
// for at most wait: it reads the row again as each job of its lane ends,
// never on a timer. It answers the row as it then is, in any state; once
// ctx ends, the row as last read and ctx's error.
func (q *Queue) Await(ctx context.Context, r Request, wait time.Duration) (store.Derivative, error) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	recipe, ok := q.byName[r.Recipe]
	if !ok {
		return store.Derivative{}, noRecipeError(r.Recipe)
	}
	// taken before the row is read, so a job that ends meanwhile is seen
	lane := recipe.Lane
	ended := q.endOf(lane)
	d, err := q.Request(ctx, r)
	for err == nil && d.State != "done" && d.State != "failed" {
		select {
		case <-ended:
		case <-timer.C:
			return q.st.Derivative(ctx, d.DerivativeKey)
		case <-ctx.Done():
			return d, ctx.Err()
		}
		ended = q.endOf(lane)
		d, err = q.st.Derivative(ctx, d.DerivativeKey)
	}
	return d, err
}

// endOf is a channel that closes as the next job of lane ends (jobEnded).
func (q *Queue) endOf(lane string) <-chan struct{} {
	q.endedMu.Lock()
	defer q.endedMu.Unlock()
	c, ok := q.ended[lane]
	if !ok {
		c = make(chan struct{})
		q.ended[lane] = c
	}
	return c
}

// jobEnded tells whoever awaits a job of lane that one ended (Await).
func (q *Queue) jobEnded(lane string) {
	q.endedMu.Lock()
	defer q.endedMu.Unlock()
	if c, ok := q.ended[lane]; ok {
		close(c)
		delete(q.ended, lane)
	}
}

// Shown is the derived file that Spiffa shows of what r asks for: the row of
// the recipe's current rev, asked for now when it is not there, once it is
// done; meanwhile the newest done row of any rev and params, a picture that
// may be stale, when there is one; else the current rev's row as it is. A
// request that cannot be written is logged and answered as queued: the
// next look asks again.
func (q *Queue) Shown(ctx context.Context, r Request) (store.Derivative, error) {
	want, err := q.row(r)
	if err != nil {
		return store.Derivative{}, err
	}
	current, err := q.st.Derivative(ctx, want.DerivativeKey)
	if errors.Is(err, store.ErrNotFound) {
		if current, err = q.Request(ctx, r); err != nil {
			if ctx.Err() == nil {
				log.Printf("asking for %s of %s: %v", r.Recipe, r.Source, err)
			}
			want.State = "queued"
			current, err = want, nil
		}
	}
	if err != nil || current.State == "done" {
		return current, err
	}
	stale, err := q.st.NewestDone(ctx, r.Source, r.Recipe)
	if err != nil || stale == nil {
		return current, err
	}
	return *stale, nil
}

// CurrentRevs are the current rev of each of recipes, by its name: a
// collection drops the derived files of a lower rev.
func CurrentRevs(recipes []Recipe) map[string]int {
	revs := make(map[string]int, len(recipes))
	for _, r := range recipes {
		revs[r.Name] = r.Rev
	}
	return revs
}

// Current tells whether k is of a recipe the queue makes, at its rev.
func (q *Queue) Current(k store.DerivativeKey) bool {
	r, ok := q.byName[k.Recipe]
	return ok && r.Rev == k.Rev
}

// Retry queues a failed derivative of a recipe's current rev again and
// wakes its lane; one of another rev, or of a recipe Spiffa no longer makes,
// is refused, as it would only fail again.
func (q *Queue) Retry(ctx context.Context, k store.DerivativeKey) error {
	if !q.Current(k) {
		return fmt.Errorf("Spiffa no longer makes %s rev %d: %w", k.Recipe, k.Rev, store.ErrInvalid)
	}
	if err := q.st.Write(ctx, func(tx *store.Tx) error { return tx.RetryDerivative(k) }); err != nil {
		return err
	}
	q.wakeLane(q.byName[k.Recipe].Lane)
	return nil
}

// wakeLane tells a lane's worker that a job may be due, without waiting.
func (q *Queue) wakeLane(lane string) {
	select {
	case q.wake[lane] <- struct{}{}:
	default: // the worker has a wake waiting already
	}
}

// ClearScratch removes what matches each of patterns, such as derive-*, in
// tmpDir: the scratch a stopped or killed server left behind. One server
// runs on a home, so none of it is in use.
func ClearScratch(tmpDir string, patterns ...string) error {
	var errs []error
	for _, pattern := range patterns {
		matches, err := filepath.Glob(filepath.Join(tmpDir, pattern))
		errs = append(errs, err)
		for _, m := range matches {
			errs = append(errs, RemoveAll(m))
		}
	}
	return errors.Join(errs...)
}

// RemoveAll removes path and all it holds, such as a job's scratch folder.
// What a read-only folder holds, as npm and Go leave their caches, can be
// removed only once the folder is writable, so the folders are made so
// when a first try fails.
func RemoveAll(path string) error {
	if os.RemoveAll(path) == nil {
		return nil
	}
	// a folder is made writable before it is read, so its folders are seen
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	return os.RemoveAll(path)
}

// Run works the queue until ctx ends: it removes the scratch a killed
// server left, queues again the jobs it left running (RequeueRunning) and
// those that failed under other tools, fails quietly the queued jobs of a
// recipe, rev or lane it does not make (FailNotMade), then runs a worker
// per lane (lanes) and waits for them. A start-up write that fails is
// tried again until it is written or ctx ends. A job that ctx stops goes
// back to the queue, its attempt not counted, for the next Run.
func (q *Queue) Run(ctx context.Context) {
	if err := ClearScratch(q.tools.TmpDir, "derive-*"); err != nil {
		log.Printf("clearing the scratch of thumbnails and previews: %v", err)
	}
	made := make([]store.Made, 0, len(q.recipes))
	for _, r := range q.recipes {
		made = append(made, store.Made{Recipe: r.Name, Rev: r.Rev, Lane: r.Lane})
	}
	var running, stopped, failed, notMade int
	start := func(tx *store.Tx) error {
		running, stopped, failed = 0, 0, 0
		// each lane under its own tools; then the rows of a lane no recipe
		// has, which fail below
		for _, lane := range append(q.recipeLanes(), "") {
			// a row stopped on its last attempt fails under these tools, so
			// the line below leaves it failed
			r, s, err := tx.RequeueRunning(lane, q.tools.StampOf(lane))
			if err != nil {
				return err
			}
			running, stopped = running+r, stopped+s
			if lane == "" {
				continue
			}
			f, err := tx.RequeueFailedOlderTools(lane, q.tools.StampOf(lane))
			if err != nil {
				return err
			}
			failed += f
		}
		var err error
		notMade, err = tx.FailNotMade(made, q.tools.StampOf)
		return err
	}
	if writeUntil(ctx, q.st, q.writeRetry, "starting the queue of thumbnails and previews", start) != nil {
		return
	}
	q.again.Store(int64(running + failed))
	q.begun.Store(true)
	if running > 0 || stopped > 0 || failed > 0 || notMade > 0 {
		log.Printf("thumbnails and previews queued again: %d left running, %d failed under other tools; failed: %d %s, %d no longer made",
			running, failed, stopped, store.StoppedMidJob, notMade)
	}
	lanes := q.lanes()
	if len(lanes) == 0 {
		log.Print("thumbnails and previews: working no lane")
	} else {
		log.Printf("thumbnails and previews: working the lanes %s", strings.Join(lanes, ", "))
	}
	for _, lane := range q.tools.Lanes {
		if _, ok := q.wake[lane]; !ok && lane != BuildLane {
			log.Printf("SPIFFA_DERIVE_LANES names %q, a lane no recipe has", lane)
		}
	}
	var wg sync.WaitGroup
	for _, lane := range lanes {
		wg.Go(func() { q.work(ctx, lane) })
	}
	wg.Wait()
}

// Making is what the queue has to make: whether it has Begun (Run), how many
// files it queued Again as it did, that an earlier server left or failed
// under other tools, how many are Queued now or run, and how many failed for
// Want of a tool that this server found as it started, which the next one
// makes.
func (q *Queue) Making(ctx context.Context) (api.Making, error) {
	out := api.Making{Begun: q.begun.Load(), Again: int(q.again.Load())}
	work, err := q.st.DerivativeWork(ctx, notInstalled)
	if err != nil {
		return api.Making{}, err
	}
	for _, w := range work {
		out.Queued += w.Queued
		if q.tools.StampOf(w.Lane) != notInstalled {
			out.Wanting += w.Unmade
		}
	}
	return out, nil
}

// lanes are the lanes Run works: every recipe's, or those of them that
// Tools.Lanes names.
func (q *Queue) lanes() []string {
	return slices.DeleteFunc(q.recipeLanes(), func(lane string) bool { return q.tools.Lanes != nil && !slices.Contains(q.tools.Lanes, lane) })
}

// recipeLanes are the lanes of the queue's recipes, each once.
func (q *Queue) recipeLanes() []string {
	var out []string
	for _, r := range q.recipes {
		if !slices.Contains(out, r.Lane) {
			out = append(out, r.Lane)
		}
	}
	return out
}

// claimed is what came of a lane's claim (next).
type claimed int

const (
	// idle: no job was due, or the claim could not be written
	idle claimed = iota
	// ran: a job ran, and the lane goes on
	ran
	// full: a job found no room on the disk, and went back to the queue
	full
)

// work runs a lane's due jobs one at a time until ctx ends; between them it
// waits for a request or for wakeEvery, when a retry may have come due,
// and once a job found no room on the disk, for noRoomWait.
func (q *Queue) work(ctx context.Context, lane string) {
	tick := time.NewTicker(q.wakeEvery)
	defer tick.Stop()
	for ctx.Err() == nil {
		switch q.next(ctx, lane) {
		case ran:
			continue
		case full:
			select {
			case <-ctx.Done():
			case <-time.After(q.noRoom):
			}
			continue
		}
		select {
		case <-ctx.Done():
		case <-q.wake[lane]:
		case <-tick.C:
		}
	}
}

// next claims the lane's next due job and runs it. A lane runs one job at
// a time, so a row of it still running is one whose result could not be
// written: it is queued again first (RequeueRunning).
func (q *Queue) next(ctx context.Context, lane string) claimed {
	var d *store.Derivative
	err := q.st.Write(ctx, func(tx *store.Tx) error {
		if _, _, err := tx.RequeueRunning(lane, q.tools.StampOf(lane)); err != nil {
			return err
		}
		var err error
		d, err = tx.ClaimDerivative(lane, store.Now())
		return err
	})
	if err != nil && ctx.Err() == nil {
		log.Printf("claiming a thumbnail or preview of lane %s: %v", lane, err)
	}
	if err != nil || d == nil {
		return idle
	}
	return q.run(ctx, *d)
}

// run makes a claimed derivative and records what came of it. When ctx
// ends meanwhile, as the server stops, or the job finds no room on the
// disk, the row goes back to the queue, its attempt not counted.
func (q *Queue) run(ctx context.Context, d store.Derivative) claimed {
	recipe, ok := q.byName[d.Recipe]
	if !ok || recipe.Rev != d.Rev {
		// made now, it would be what the recipe makes today
		q.record(d, func(tx *store.Tx) error {
			return tx.FailDerivative(d.DerivativeKey, fmt.Sprintf("Spiffa no longer makes %s rev %d", d.Recipe, d.Rev), q.tools.StampOf(d.Lane), 0)
		})
		q.jobEnded(d.Lane)
		return ran
	}
	out, toolVersion, release, err := q.makeFile(ctx, recipe, d)
	// what was made stays held until what came of the job is written
	defer release()
	unclaim := func(tx *store.Tx) error { return tx.UnclaimDerivative(d.DerivativeKey) }
	switch {
	case ctx.Err() != nil:
		q.record(d, unclaim)
		return idle
	case err != nil && noRoom(err):
		log.Printf("%s of %s found no room on the disk; lane %s waits %s: %v", d.Recipe, d.Source, d.Lane, q.noRoom, err)
		q.record(d, unclaim)
		return full
	}
	stamp := ""
	if err != nil {
		stamp = q.tools.stampOfFailure(ctx, d.Lane, err)
	}
	recorded := q.record(d, func(tx *store.Tx) error {
		if err == nil {
			return tx.FinishDerivative(d.DerivativeKey, out, toolVersion)
		}
		var after time.Duration
		if isTransient(err) {
			after = q.retryAfter
		}
		return tx.FailDerivative(d.DerivativeKey, err.Error(), stamp, after)
	})
	q.jobEnded(d.Lane)
	if recorded && err == nil {
		switch d.Recipe {
		case ViewCopyRecipe:
			q.afterViewCopy(ctx, d)
		case ProxyRecipe:
			q.afterProxy(ctx, d, out)
		}
	}
	return ran
}

// noRoom tells whether err is a disk without room: out of space or over a
// quota, as Go says it (diskFull) or a tool does (node's "ENOSPC: no space
// left on device").
func noRoom(err error) bool {
	if diskFull(err) {
		return true
	}
	said := strings.ToLower(err.Error())
	return strings.Contains(said, "enospc") || strings.Contains(said, "edquot") ||
		strings.Contains(said, "no space left on device") || strings.Contains(said, "disk quota exceeded")
}

// diskFull tells whether err is a write the system refused for want of
// room: out of space or over a quota (oserr.NoSpace), as errors.Is finds
// them. A tool's words are not.
func diskFull(err error) bool {
	return oserr.NoSpace(err)
}

// errSwept is a recipe's file that a sweep removed after the recipe stored
// it itself (Result.Blob), before the queue held the store: made again
// soon, it is stored afresh.
var errSwept = Transient(errors.New("a sweep removed the file it made before it was recorded"))

// makeFile runs a recipe on a claimed derivative in a scratch folder of its
// own, within the recipe's time, and stores what it made. It returns with
// the file store held (files.Files.Hold) from the store on, so that no
// sweep removes the file before its write records it: release lets go. A
// file the recipe stored itself, before the hold, must still be there. A
// job over its time, or without room for its folder, is a Transient
// failure; a recipe that panics fails its job, and the server goes on.
func (q *Queue) makeFile(ctx context.Context, recipe Recipe, d store.Derivative) (out files.Blob, toolVersion string, release func(), err error) {
	release = func() {}
	dir, err := os.MkdirTemp(q.tools.TmpDir, "derive-*")
	if err != nil {
		return files.Blob{}, "", release, Transient(err)
	}
	defer func() {
		if err := RemoveAll(dir); err != nil {
			log.Printf("removing the scratch of %s of %s: %v", recipe.Name, d.Source, err)
		}
	}()
	jobCtx, cancel := ctx, context.CancelFunc(func() {})
	if recipe.Timeout > 0 {
		jobCtx, cancel = q.within(ctx, recipe.Timeout)
	}
	defer cancel()
	res, err := runRecipe(jobCtx, recipe, Job{Derivative: d, SourcePath: q.fs.Path(d.Source), Dir: dir, Tools: q.tools, Files: q.fs})
	if err != nil && ctx.Err() == nil && errors.Is(context.Cause(jobCtx), context.DeadlineExceeded) {
		return files.Blob{}, "", release, Transient(fmt.Errorf("timed out after %s: %w", recipe.Timeout, err))
	}
	if err != nil {
		return files.Blob{}, "", release, err
	}
	held := q.fs.Hold()
	out = res.Blob
	if res.Path != "" {
		out, err = q.fs.IngestOwned(ctx, res.Path, res.Name)
		if err != nil {
			err = fmt.Errorf("storing what %s made: %w", recipe.Name, err)
		}
	} else {
		err = q.stillStored(out)
	}
	if err != nil {
		held()
		return files.Blob{}, "", release, err
	}
	return out, cmp.Or(res.ToolVersion, q.tools.StampOf(d.Lane)), held, nil
}

// stillStored refuses, as errSwept, a file a recipe stored itself whose
// file is gone; one that is no blob is left for its record to refuse.
func (q *Queue) stillStored(b files.Blob) error {
	if !files.ValidHash(b.Hash) {
		return nil
	}
	file, err := q.fs.Open(b.Hash)
	if errors.Is(err, fs.ErrNotExist) {
		return errSwept
	}
	if err != nil {
		return err
	}
	return file.Close()
}

// runRecipe runs a recipe's job; a panic is the job's failure, logged with
// its stack, so that a recipe that runs in Spiffa never takes it down.
func runRecipe(ctx context.Context, recipe Recipe, j Job) (res Result, err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("%s of %s panicked: %v\n%s", recipe.Name, j.Derivative.Source, p, debug.Stack())
			err = fmt.Errorf("%s panicked: %v", recipe.Name, p)
		}
	}()
	return recipe.Run(ctx, j)
}

// record writes what came of a job (writeRetried), and tells whether it
// did. A row whose write failed for good stays running, and the lane's
// next claim, or the next Run, queues it again.
func (q *Queue) record(d store.Derivative, write func(tx *store.Tx) error) bool {
	return writeRetried(q.st, d.Recipe+" of "+d.Source, q.writeRetry, q.recordFor, write)
}

// writeRetried writes what came of a job, what. A write that fails, as a
// full or busy disk refuses it, is tried again ever later, the first time
// after first, for up to total, also once the server stops, so that a
// result is not lost to a moment's failure; a row that is gone is not. It
// tells whether the write was made.
func writeRetried(st *store.Store, what string, first, total time.Duration, write func(tx *store.Tx) error) bool {
	until := time.Now().Add(total)
	for wait := first; ; wait = min(2*wait, writeRetryMax) {
		err := st.Write(context.Background(), write)
		if err == nil {
			return true
		}
		if errors.Is(err, store.ErrNotFound) {
			return false
		}
		if time.Now().Add(wait).After(until) {
			log.Printf("recording %s: %v; it runs again", what, err)
			return false
		}
		log.Printf("recording %s: %v; trying again in %s", what, err, wait)
		time.Sleep(wait)
	}
}

// writeUntil makes a lane's start-up write, what. One that fails is tried
// again ever later, the first time after first, until it is written, or
// ctx ends: then it returns the write's error.
func writeUntil(ctx context.Context, st *store.Store, first time.Duration, what string, write func(tx *store.Tx) error) error {
	for wait := first; ; wait = min(2*wait, writeRetryMax) {
		err := st.Write(ctx, write)
		if err == nil || ctx.Err() != nil {
			return err
		}
		log.Printf("%s: %v; trying again in %s", what, err, wait)
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
	}
}
