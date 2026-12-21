// Package setup installs what Spiffa makes thumbnails and previews with (Setup),
// and says what of Spiffa works on this machine and what is missing
// (Doctor).
package setup

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/filelock"
	"github.com/spiffa/spiffa/internal/install"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/proc"
)

const (
	// downloadWait is how long one of Setup's downloads may take.
	downloadWait = 30 * time.Minute
	// toolWait is how long the headless shell may take to start and stop, and
	// sharp to make a picture, and versionWait a tool to tell its version.
	toolWait, versionWait = time.Minute, 10 * time.Second
	// scratch is how the name starts of the folder in the tools' home that a
	// Setup downloads into.
	scratch = "setup-"
)

// progressEvery is how often a download says how far it is.
var progressEvery = 5 * time.Second

// setup is one run of Setup.
type setup struct {
	cfg config.Config
	out io.Writer
	// tmp takes what a download has not all got yet, and unlock lets other
	// Setups of the home go on.
	tmp    string
	unlock func()
}

func (s *setup) say(format string, args ...any) { fmt.Fprintf(s.out, format+"\n", args...) }

// Setup installs what the tools of derived files need, and only what does
// not work yet: the tools themselves, unpacked into Spiffa's home unless they
// are a checkout's (layout.Layout.Unpack); their npm packages, in the
// versions and with the checksums of package-lock.json, when sharp, one of
// them, makes no picture; and the headless Chromium that draws pictures of the
// viewer, the build that the pinned playwright-core names, in Playwright's own
// cache, unless SPIFFA_CHROMIUM names one. It says on out what it downloads
// before it does, and how far it is every few seconds. The programs and the
// browser it found to work are recorded for the server
// (config.Config.RecordPrograms, derive.RecordBrowser), whose environment is
// another than this one's.
//
// installed tells that there is something new for the server, also when it
// failed later: one that runs already takes it once it is started again. An
// error is an Unfinished.
//
// A download that fails, or is stopped as ctx ends, leaves nothing half
// installed that a later run would take for whole. One Setup runs at a time
// in a home; another waits for it until ctx ends.
func Setup(ctx context.Context, cfg config.Config, tools fs.FS, out io.Writer) (installed bool, err error) {
	s := &setup{cfg: cfg, out: out}
	if installed, err = s.tools(ctx, tools); err != nil {
		return installed, Unfinished{offPictures, err}
	}
	defer s.unlock()
	defer os.RemoveAll(s.tmp)
	browser, err := s.browser(ctx)
	if err != nil {
		err = Unfinished{offBrowser, err}
	}
	return installed || browser, err
}

// Unfinished is why Setup did not install all it is to: Off is what does not
// work without the rest.
type Unfinished struct {
	Off string
	Err error
}

func (e Unfinished) Error() string { return e.Err.Error() }
func (e Unfinished) Unwrap() error { return e.Err }

// tools unpacks the tools, finds the programs they run on and installs their
// packages. Without an error it leaves the lock of the tools' home taken and
// the folder s.tmp in it, for the browser.
func (s *setup) tools(ctx context.Context, tools fs.FS) (installed bool, err error) {
	home := s.cfg.Layout.ToolsHome
	if err := os.MkdirAll(home, 0o700); err != nil {
		return false, err
	}
	if s.unlock, err = s.lock(ctx, filepath.Join(home, "setup.lock")); err != nil {
		return false, err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(s.tmp) // "" removes nothing
			s.unlock()
		}
	}()
	written, err := s.cfg.Layout.Unpack(ctx, tools)
	if err != nil {
		return false, err
	}
	if len(written) > 0 {
		s.say("Unpacked the thumbnail tools into %s.", s.cfg.DeriveDir)
	}
	noted, err := s.programs(ctx)
	if err != nil {
		return noted, err
	}
	if s.tmp, err = scratchIn(home); err != nil {
		return false, err
	}
	if installed, err = s.packages(ctx); err != nil {
		return installed, err // a server without them has no need of the programs noted
	}
	return installed || noted, nil
}

// NotePrograms notes the programs that work here for the server, as Setup
// does, and tells whether that is anything new for it: install has the server
// start with them, rather than once more after Setup. What is wrong with one,
// Setup says. out is told of another Setup it waits for.
func NotePrograms(ctx context.Context, cfg config.Config, out io.Writer) (changed bool) {
	home := cfg.Layout.ToolsHome
	if os.MkdirAll(home, 0o700) != nil {
		return false
	}
	s := &setup{cfg: cfg, out: out}
	unlock, err := s.lock(ctx, filepath.Join(home, "setup.lock"))
	if err != nil {
		return false
	}
	defer unlock()
	changed, _ = s.programs(ctx)
	return changed
}

// programs finds the programs that work here, and has the rest of Setup use
// them and the server too (config.Config.RecordPrograms): this window's own
// first, as you may have installed one just now, then the one the server has.
// No Node.js that works is an error, once the others are noted: previews of
// videos and sounds need ffmpeg and ffprobe alone, and nothing else does.
func (s *setup) programs(ctx context.Context) (changed bool, err error) {
	var use config.Programs
	var why error
	for _, path := range []string{s.cfg.Here.Node, s.cfg.Node} {
		if path == "" || use.Node != "" {
			continue
		}
		version, err := firstLine(ctx, path, "--version")
		switch {
		case ctx.Err() != nil:
			return false, ctx.Err()
		case err == nil && nodeWorks(version):
			use.Node = path
		case why == nil && err != nil:
			why = err
		case why == nil:
			why = errors.New(oldNode(path, version))
		}
	}
	runs := func(paths ...string) string {
		for _, path := range paths {
			if path != "" {
				if _, err := firstLine(ctx, path, "-hide_banner", "-version"); err == nil {
					return path
				}
			}
		}
		return ""
	}
	use.FFmpeg, use.FFprobe = runs(s.cfg.Here.FFmpeg, s.cfg.FFmpeg), runs(s.cfg.Here.FFprobe, s.cfg.FFprobe)
	if err := ctx.Err(); err != nil {
		return false, err
	}
	s.cfg = s.cfg.With(use)
	for _, path := range []*string{&use.Node, &use.FFmpeg, &use.FFprobe} {
		*path = install.Lasting(*path)
	}
	if changed, err = s.cfg.RecordPrograms(use); err == nil && s.cfg.Node == "" {
		err = cmp.Or(why, config.ErrNoNode)
	}
	return changed, err
}

// lock takes the lock at path, saying so when another Setup holds it, and
// waits for that until ctx ends.
func (s *setup) lock(ctx context.Context, path string) (unlock func(), err error) {
	// an ended context tries once
	once, cancel := context.WithCancel(ctx)
	cancel()
	if unlock, err := filelock.Lock(once, path); !errors.Is(err, context.Canceled) {
		return unlock, err
	}
	s.say("Waiting for another spiffa setup to end ...")
	return filelock.Lock(ctx, path)
}

// scratchIn makes a folder for downloads in home, and removes the ones that
// runs that were killed left there. The temp folder is no place for them: it
// may be in memory, or small.
func scratchIn(home string) (string, error) {
	left, err := filepath.Glob(filepath.Join(home, scratch+"*"))
	if err != nil {
		return "", err
	}
	for _, path := range left {
		if info, err := os.Lstat(path); err == nil && info.IsDir() {
			if err := os.RemoveAll(path); err != nil {
				return "", err
			}
		}
	}
	return os.MkdirTemp(home, scratch)
}

// packages installs the tools' npm packages, unless they are there and work.
func (s *setup) packages(ctx context.Context) (installed bool, err error) {
	if derive.Installed(s.cfg.DeriveDir) == nil {
		if _, err := picturesWork(ctx, s.cfg); err == nil {
			s.say("The tools' npm packages are installed in %s.", s.cfg.DeriveDir)
			return false, nil
		} else if ctx.Err() != nil {
			return false, ctx.Err()
		}
		s.say("The tools' npm packages in %s make no pictures: installing them again.", s.cfg.DeriveDir)
	}
	if err := s.npm(ctx); err != nil {
		return false, err
	}
	if _, err := picturesWork(ctx, s.cfg); err != nil {
		return true, fmt.Errorf("the tools' npm packages are installed, and make no pictures: %w", err)
	}
	return true, nil
}

// npm runs npm ci in the tools' folder, which installs what its
// package-lock.json pins and checks each package against its checksum there:
// the optional ones too, whatever the user's .npmrc leaves out, as sharp's
// program for this system is one. It asks a registry that does not answer
// once more, not for a minute.
func (s *setup) npm(ctx context.Context) error {
	modules := filepath.Join(s.cfg.DeriveDir, "node_modules")
	if info, err := os.Lstat(modules); err == nil && links.Is(info) {
		return fmt.Errorf("%s is a link, and npm ci would empty the folder it leads to: remove the link, then run spiffa setup again", modules)
	}
	npm, err := proc.LookPathIn("npm", s.cfg.BuildPath)
	if err != nil {
		return fmt.Errorf("npm is not on the PATH the tools run with (%s): install npm, which comes with Node.js, or set SPIFFA_BUILD_PATH", s.cfg.BuildPath)
	}
	s.say("Installing the tools' npm packages in %s, with npm (about 15 MB to download) ...", s.cfg.DeriveDir)
	said, err := s.download(ctx, []string{s.tmp, modules}, nil, npm, "ci", "--include=optional", "--no-audit", "--no-fund",
		"--fetch-retries=1", "--fetch-retry-mintimeout=1000", "--fetch-retry-maxtimeout=3000")
	if err != nil {
		// npm writes this file last: without it, what is there is not whole
		if _, missing := os.Stat(filepath.Join(modules, ".package-lock.json")); errors.Is(missing, fs.ErrNotExist) {
			err = errors.Join(npmFailure(ctx, said, err), os.RemoveAll(modules))
		} else {
			err = npmFailure(ctx, said, err)
		}
		return fmt.Errorf("installing the npm packages: %w", err)
	}
	return derive.Installed(s.cfg.DeriveDir)
}

// browser finds the headless shell that works here, installing Playwright's
// where none does, and records it for the server.
func (s *setup) browser(ctx context.Context) (installed bool, err error) {
	found, err := browserWorks(ctx, s.cfg, derive.Chromium(s.cfg))
	if err != nil && s.cfg.Chromium == "" && ctx.Err() == nil {
		// the one recorded may be gone, or damaged, beside one that is not
		if derive.Chromium(s.cfg) != "" {
			found, err = browserWorks(ctx, s.cfg, "")
		}
		for _, afresh := range []bool{false, true} {
			why := told(err)
			// a system that lacks its libraries needs no other browser
			if err == nil || ctx.Err() != nil || why.fix != "" {
				break
			}
			if !afresh && !why.missing {
				continue // playwright takes it for installed
			}
			if err := s.playwright(ctx, afresh); err != nil {
				return installed, err
			}
			installed = true
			found, err = browserWorks(ctx, s.cfg, "")
		}
	}
	if err != nil {
		return installed, err
	}
	// without the note, as in a folder this user cannot write in, the server
	// looks for playwright's own, and pictures that failed wait for a Retry
	_ = derive.RecordBrowser(s.cfg.DeriveDir, found)
	s.say("The headless Chromium works (%s).", found.Version)
	return installed, nil
}

// playwright has the pinned playwright-core install the headless shell of
// its own version. Playwright takes one that has its mark for installed,
// damaged or not: afresh has it install that one again. By default it would remove from its cache, which other programs
// share, the browsers of projects it no longer finds; this has it leave them.
func (s *setup) playwright(ctx context.Context, afresh bool) error {
	args := []string{filepath.Join(s.cfg.DeriveDir, "node_modules", "playwright-core", "cli.js"), "install", "--only-shell"}
	what := "Installing the headless Chromium, which draws pictures of models and scenes, into Playwright's cache"
	if afresh {
		args = append(args, "--force")
		what = "The headless Chromium is damaged: installing it again"
	}
	s.say("%s (about 120 MB to download, and 400 MB of disk while it is unpacked) ...", what)
	said, err := s.download(ctx, []string{s.tmp}, []string{"PLAYWRIGHT_SKIP_BROWSER_GC=1"}, s.cfg.Node, append(args, "chromium")...)
	if err != nil {
		return fmt.Errorf("installing the headless Chromium: %w", playwrightFailure(ctx, said, err))
	}
	return nil
}

// download runs a tool that downloads, in the tools' folder, with tmp for
// what it has not all got yet, and returns what it said. Every progressEvery
// it says how much came so far, as the folders into tell, which the tool
// writes to, or that it unpacks what came (unpacks).
func (s *setup) download(ctx context.Context, into []string, env []string, name string, args ...string) (said string, err error) {
	ctx, cancel := context.WithTimeout(ctx, downloadWait)
	defer cancel()
	ended := make(chan struct{})
	var telling sync.WaitGroup
	var words wordsOf
	telling.Go(func() {
		start, every := time.Now(), time.NewTicker(progressEvery)
		defer every.Stop()
		// a download that is unpacked is removed, and the next starts at 0
		var size, earlier int64
		for {
			select {
			case <-ended:
				return
			case <-every.C:
				now := sizeOf(into)
				if now < size {
					earlier += size - now
				}
				size = now
				far := fmt.Sprintf("%d MB so far", (earlier+size)/1e6)
				if unpacks(words.String()) {
					far = "unpacking"
				}
				s.say("  ... %s, after %d s", far, int(time.Since(start).Seconds()))
			}
		}
	})
	_, err = derive.Exec(ctx, derive.ExecOptions{Dir: s.cfg.DeriveDir, TmpDir: s.tmp, Path: s.cfg.BuildPath, NoSpiffaEnv: true, Env: env,
		Stdout: &words, Stderr: &words}, name, args...)
	close(ended)
	telling.Wait()
	return words.String(), err
}

// wordsOf are the words of a tool while it runs.
type wordsOf struct {
	mu    sync.Mutex
	words bytes.Buffer
}

func (w *wordsOf) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.words.Write(p)
}

func (w *wordsOf) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.words.String()
}

// unpacks tells that a download is all there and not unpacked yet, by what
// Playwright said: the part that came, in percent, then where it is once it
// is unpacked.
func unpacks(said string) bool {
	return strings.LastIndex(said, "100% of ") > strings.LastIndex(said, " downloaded to ")
}

// sizeOf is the bytes of the files in dirs, as far as they can be read.
func sizeOf(dirs []string) (bytes int64) {
	for _, dir := range dirs {
		_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				if info, err := d.Info(); err == nil {
					bytes += info.Size()
				}
			}
			return nil
		})
	}
	return bytes
}

// offline are the errors of a machine that reaches no server, as Node.js
// names them.
var offline = regexp.MustCompile(`\b(ENOTFOUND|EAI_AGAIN|ECONNREFUSED|ECONNRESET|ETIMEDOUT|ENETUNREACH|EHOSTUNREACH|ERR_SOCKET_TIMEOUT)\b`)

// noConnection is the error of a tool that did not reach server, if what it
// said tells of that; nil when not.
func noConnection(said, server string) error {
	if code := offline.FindString(said); code != "" {
		return fmt.Errorf("no connection to %s (%s): run spiffa setup again once there is one", server, code)
	}
	return nil
}

var (
	// npmLine is a line of what npm says went wrong, and npmDetail one that
	// is a detail of it rather than the reason.
	npmLine   = regexp.MustCompile(`(?m)^npm (?:error|ERR!) (.+)$`)
	npmDetail = regexp.MustCompile(`^(code|errno|syscall|path|dest|network|at |A complete log|    )|^/`)
	// npmRemedy is the command npm says to run, on the line after it says so
	npmRemedy = regexp.MustCompile(`(?im)^npm (?:error|ERR!) .*\brun:\s*\n(?:npm (?:error|ERR!)\s*\n)*npm (?:error|ERR!)\s+(\S.*)$`)
	npmLog    = regexp.MustCompile(`A complete log of this run can be found in:\s*(?:npm (?:error|ERR!)\s*)?(\S.*)`)
)

// npmFailure is why npm ci failed with err, from what it said: its reason in
// a line, never its stack trace, the command it says mends it, and where npm's
// log is.
func npmFailure(ctx context.Context, said string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	why := noConnection(said, "the npm registry")
	if why == nil {
		for _, line := range npmLine.FindAllStringSubmatch(said, -1) {
			if !npmDetail.MatchString(line[1]) {
				why = errors.New("npm says: " + strings.TrimSpace(line[1]))
				break
			}
		}
	}
	if why == nil {
		why = firstLineOf(err)
	}
	if mends := npmRemedy.FindStringSubmatch(said); mends != nil {
		why = fmt.Errorf("%w; npm says to run: %s", why, strings.TrimSpace(mends[1]))
	}
	if at := npmLog.FindStringSubmatch(said); at != nil {
		why = fmt.Errorf("%w (npm's log: %s)", why, strings.TrimSpace(at[1]))
	}
	return why
}

// playwrightFailure is why playwright's install failed with err, from what
// it said, in a line.
func playwrightFailure(ctx context.Context, said string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if why := noConnection(said, "Playwright's server"); why != nil {
		return why
	}
	for line := range strings.Lines(said) {
		if why, ok := strings.CutPrefix(strings.TrimSpace(line), "Error: "); ok {
			return errors.New("Playwright says: " + why)
		}
	}
	return firstLineOf(err)
}

// firstLineOf is err with the first line of its words alone.
func firstLineOf(err error) error {
	line, _, _ := strings.Cut(err.Error(), "\n")
	return errors.New(strings.TrimSpace(line))
}

// toolError is why a tool of derived files does not work here, as doctor.mjs
// tells: fix is what to do, when it knows, and missing that it is not
// installed.
type toolError struct {
	why, fix string
	missing  bool
}

func (e toolError) Error() string {
	if e.fix != "" {
		return e.why + ": " + e.fix
	}
	return e.why
}

// told is the toolError in err, the zero one without it.
func told(err error) toolError {
	e, _ := errors.AsType[toolError](err)
	return e
}

// picturesWork has sharp, which makes the thumbnails, make a picture, and
// returns its version.
func picturesWork(ctx context.Context, cfg config.Config) (string, error) {
	works, err := ask(ctx, cfg, "pictures", "")
	return works.Version, err
}

// browserWorks starts the headless shell at path, playwright's own for "",
// and has it draw.
func browserWorks(ctx context.Context, cfg config.Config, path string) (derive.Browser, error) {
	return ask(ctx, cfg, "browser", path)
}

// ask runs doctor.mjs for what, with the headless shell at chromium.
func ask(ctx context.Context, cfg config.Config, what, chromium string) (derive.Browser, error) {
	ctx, cancel := context.WithTimeout(ctx, toolWait)
	defer cancel()
	// playwright leaves its folders there when a browser does not start
	tmp, err := os.MkdirTemp("", "spiffa-doctor-")
	if err != nil {
		return derive.Browser{}, err
	}
	defer os.RemoveAll(tmp)
	said, err := derive.Exec(ctx, derive.ExecOptions{TmpDir: tmp, Path: cfg.BuildPath, NoSpiffaEnv: true, Env: []string{"SPIFFA_CHROMIUM=" + chromium}},
		cfg.Node, filepath.Join(cfg.DeriveDir, "doctor.mjs"), what)
	var answer struct {
		derive.Browser
		Error, Fix string
		Missing    bool
	}
	if json.Unmarshal(bytes.TrimSpace(said), &answer) == nil {
		switch {
		case answer.Error != "":
			return derive.Browser{}, toolError{why: answer.Error, fix: answer.Fix, missing: answer.Missing}
		case err == nil && answer.Version != "":
			return answer.Browser, nil
		}
	}
	if err == nil {
		err = fmt.Errorf("doctor.mjs answered %q", said)
	}
	return derive.Browser{}, fmt.Errorf("trying the tools' %s: %w", what, err)
}

// firstLine is the first line the tool at path prints with args.
func firstLine(ctx context.Context, path string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, versionWait)
	defer cancel()
	said, err := derive.Exec(ctx, derive.ExecOptions{}, path, args...)
	line, _, _ := strings.Cut(strings.TrimSpace(string(said)), "\n")
	return strings.TrimSpace(line), err
}

// oldestNode is the oldest Node.js that the tools' packages run on, its major
// and minor version, as config.ErrNoNode says it.
var oldestNode = []int{20, 9}

// nodeWorks tells whether version, as node --version prints it, is
// oldestNode or later.
func nodeWorks(version string) bool {
	var got []int
	for _, part := range strings.SplitN(strings.TrimPrefix(version, "v"), ".", 3) {
		n, err := strconv.Atoi(part)
		if err != nil {
			break
		}
		got = append(got, n)
	}
	return len(got) >= 2 && slices.Compare(got[:2], oldestNode) >= 0
}

// oldNode says that node is older than the tools run on.
func oldNode(path, version string) string {
	return fmt.Sprintf("%s is Node.js %s, and Spiffa's tools need Node.js %d.%d or later: put one on the PATH first, or set SPIFFA_NODE",
		path, cmp.Or(strings.TrimPrefix(version, "v"), "of no version it tells"), oldestNode[0], oldestNode[1])
}
