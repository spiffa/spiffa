package cloudflared

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/filelock"
	"github.com/spiffa/spiffa/internal/oserr"
	"github.com/spiffa/spiffa/internal/rename"
)

const (
	// stall is how long the download waits for its next byte, the first
	// included, before it gives up. A slow download has no other limit.
	stall = 30 * time.Second
	// renameWait is how long a program that Windows has open, for a virus
	// scan of the new one for example, is waited out.
	renameWait = 5 * time.Second
	// partial is the name, as os.CreateTemp takes it, of a file that is not
	// checked yet.
	partial = ".cloudflared-*.part"
	// lockFile has two downloads take turns.
	lockFile = ".cloudflared.lock"
)

// Path is where Spiffa's own copy of cloudflared is in its home, whether or
// not it is there.
func Path(home string) string { return path(home, runtime.GOOS+"/"+runtime.GOARCH) }

func path(home, target string) string {
	name := "cloudflared"
	if strings.HasPrefix(target, "windows/") {
		name += ".exe"
	}
	return filepath.Join(home, "bin", name)
}

// Size is how many bytes Get would download for home, 0 when its copy is
// there, as its size tells, and for a system without a pinned file.
func Size(home string) int64 {
	asset := assets[runtime.GOOS+"/"+runtime.GOARCH]
	program := asset.File
	if asset.Program != nil {
		program = *asset.Program
	}
	if info, err := os.Stat(Path(home)); err == nil && info.Size() == program.Size {
		return 0
	}
	return asset.Size
}

// Remove takes Spiffa's own copy out of home, and its folder when nothing
// else is in it. No tunnel may be running on it.
func Remove(home string) error {
	dir := filepath.Dir(Path(home))
	for _, path := range []string{Path(home), filepath.Join(dir, lockFile)} {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	_ = os.Remove(dir) // it stays while it holds something
	return nil
}

// Get makes sure that Spiffa's own copy of cloudflared is the pinned
// version, and returns its path. It downloads nothing when it is; a copy of
// another version, or a damaged one, is replaced, so no tunnel may be
// running on it. progress, when it is not nil, is told after each part how
// many of the download's bytes are there.
//
// The download is over HTTPS alone, through the proxy that the environment
// names, into a file nobody can run. Only once its size and SHA-256 are the
// pin's does it get its name and become a program. Whatever goes wrong
// before that, ctx ending included, nothing of it is left, and an earlier
// copy stays as it was. Only one download runs at a time, in this process
// and others: a second Get waits for it and finds its copy.
//
// The error of an ended ctx is ctx's; any other one is an Error, which tells
// how to do without the download.
func Get(ctx context.Context, home string, progress func(done, total int64)) (string, error) {
	return GetFor(ctx, runtime.GOOS+"/"+runtime.GOARCH, home, progress)
}

// GetFor is Get for another system than this one, a GOOS/GOARCH.
func GetFor(ctx context.Context, target, home string, progress func(done, total int64)) (string, error) {
	asset, ok := assets[target]
	if !ok {
		return "", &Error{Fault: Unknown, Err: fmt.Errorf("Spiffa knows no cloudflared to download for %s", target)}
	}
	return newSource(Releases+"/download/"+Version+"/", asset).get(ctx, path(home, target), progress)
}

// Fault is what went wrong with a download.
type Fault int

const (
	Failed    Fault = iota
	Unreached       // no connection to where it comes from, or one sent on to
	Broken          // the connection broke, or stalled, partway
	Wrong           // what came is not the file
	NoRoom          // the disk is full
	Unknown         // there is no pinned file for this system
)

// Error is why there is no copy of cloudflared after Get.
type Error struct {
	Fault Fault
	// Err is the technical reason.
	Err error
}

func (e *Error) Error() string {
	if e.Fault == Unknown {
		return e.Err.Error() + ": " + YourOwn
	}
	return fmt.Sprintf("downloading cloudflared %s: %v; try again, or %s", Version, e.Err, YourOwn)
}

func (e *Error) Unwrap() error { return e.Err }

// faulty is an error of a step of the download, with the fault it is.
type faulty struct {
	error
	fault Fault
}

func (f faulty) Unwrap() error { return f.error }

func as(fault Fault, err error) error { return faulty{err, fault} }

// YourOwn is how to use the quick tunnel without Spiffa's download.
const YourOwn = "install cloudflared yourself (" + Releases + ") and put it on the PATH, or name it with SPIFFA_CLOUDFLARED"

// source is where an asset comes from.
type source struct {
	base  string // the address of the release's folder, with the last slash
	asset Asset
	// transport makes the requests; it is this source's own.
	transport *http.Transport
	stall     time.Duration
	// disk, when it is not nil, stands between what is written and the file
	// it goes to: the tests' full disk.
	disk func(io.Writer) io.Writer
}

func newSource(base string, asset Asset) *source {
	transport := http.DefaultTransport.(*http.Transport).Clone() // with the environment's proxy
	transport.DisableCompression = true                          // the bytes as they are hashed
	return &source{base: base, asset: asset, transport: transport, stall: stall}
}

// get is Get, with the program's path.
func (s *source) get(ctx context.Context, path string, progress func(done, total int64)) (string, error) {
	err := s.place(ctx, path, progress)
	switch {
	case err == nil:
		return path, nil
	case ctx.Err() != nil:
		return "", fmt.Errorf("downloading cloudflared: %w", ctx.Err())
	case oserr.NoSpace(err):
		return "", &Error{NoRoom, fmt.Errorf("no room on the disk for it in %s: %w", filepath.Dir(path), err)}
	}
	e := &Error{Err: err}
	if f, ok := errors.AsType[faulty](err); ok {
		e.Fault = f.fault
	}
	return "", e
}

// place puts the program at path, unless it is there.
func (s *source) place(ctx context.Context, path string, progress func(done, total int64)) (err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	unlock, err := filelock.Lock(ctx, filepath.Join(dir, lockFile))
	if err != nil {
		return err
	}
	defer unlock()
	program := s.asset.File
	if s.asset.Program != nil {
		program = *s.asset.Program
	}
	if isFile(path, program) {
		return os.Chmod(path, 0o700)
	}

	// the lock is ours, so any such file is one a killed download left
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if old, _ := filepath.Match(partial, e.Name()); !old {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}

	ready, err := s.create(dir, s.asset.File, func(w io.Writer) error { return s.download(ctx, w, progress) })
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(ready) }() // it is gone once renamed
	if s.asset.Program != nil {
		archive := ready
		ready, err = s.create(dir, program, func(w io.Writer) error { return unpack(w, archive) })
		_ = os.Remove(archive)
		if err != nil {
			return fmt.Errorf("unpacking %s: %w", s.asset.Name, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Chmod(ready, 0o700); err != nil {
		return err
	}
	return rename.Path(ready, path, renameWait)
}

// create writes a new file in dir with write and returns its path once it
// is what want says, to the byte; otherwise it leaves none. Only this user
// can read the file, and nobody can run it.
func (s *source) create(dir string, want File, write func(io.Writer) error) (path string, err error) {
	f, err := os.CreateTemp(dir, partial) // 0600
	if err != nil {
		return "", err
	}
	defer func() {
		if err = errors.Join(err, f.Close()); err != nil {
			_ = os.Remove(f.Name())
			path = ""
		}
	}()
	var out io.Writer = f
	if s.disk != nil {
		out = s.disk(f)
	}
	sum := &checked{out: out, want: want, hash: sha256.New()}
	if err := write(sum); err != nil {
		return "", err
	}
	if err := sum.check(); err != nil {
		return "", as(Wrong, err)
	}
	// on the disk before it has its name: the service manager runs it by that
	// name after a power cut too, and checks nothing
	return f.Name(), f.Sync()
}

// checked passes on what is written to it and hashes it, and refuses the
// first byte over the size it wants.
type checked struct {
	out  io.Writer
	want File
	hash hash.Hash
	size int64
}

func (c *checked) Write(p []byte) (int, error) {
	if c.size+int64(len(p)) > c.want.Size {
		return 0, as(Wrong, fmt.Errorf("it is larger than the %d bytes it should be", c.want.Size))
	}
	n, err := c.out.Write(p)
	c.hash.Write(p[:n])
	c.size += int64(n)
	return n, err
}

// check tells whether what was written is the file wanted.
func (c *checked) check() error {
	if c.size != c.want.Size {
		return fmt.Errorf("it is %d bytes, not the %d it should be", c.size, c.want.Size)
	}
	if sum := hex.EncodeToString(c.hash.Sum(nil)); sum != c.want.SHA256 {
		return fmt.Errorf("it is not the file Spiffa knows and was deleted: its SHA-256 is %s, not %s", sum, c.want.SHA256)
	}
	return nil
}

// isFile tells whether the file at path, and no link to one, is want.
func isFile(path string, want File) bool {
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() != want.Size {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	sum := &checked{out: io.Discard, want: want, hash: sha256.New()}
	_, err = io.Copy(sum, f)
	return err == nil && sum.check() == nil
}

// download writes the asset, as the server sends it, to w.
func (s *source) download(ctx context.Context, w io.Writer, progress func(done, total int64)) (err error) {
	errStalled := fmt.Errorf("nothing came for %s", s.stall)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	idle := time.AfterFunc(s.stall, func() { cancel(errStalled) })
	defer idle.Stop()
	defer func() {
		// whichever way net/http tells of an ended ctx, it ended for this
		if err != nil && context.Cause(ctx) == errStalled {
			err = as(Broken, errStalled)
		}
	}()

	defer s.transport.CloseIdleConnections()
	client := &http.Client{Transport: s.transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return errors.New("it sent the download on to an address without HTTPS")
		}
		if len(via) >= 10 {
			return errors.New("it sent the download on too many times")
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+s.asset.Name, nil)
	if err != nil {
		return err
	}
	if req.URL.Scheme != "https" {
		return fmt.Errorf("%s is not HTTPS", s.base)
	}
	resp, err := client.Do(req)
	if err != nil {
		// the host, not the address: one a release sends on to is long and signed
		host := req.URL.Host
		if failed, ok := errors.AsType[*url.Error](err); ok {
			err = failed.Err
			if u, perr := url.Parse(failed.URL); perr == nil {
				host = u.Host
			}
		}
		if reached, ok := errors.AsType[*net.OpError](err); ok && reached.Op == "dial" {
			return as(Unreached, fmt.Errorf("%s cannot be reached: is this machine on the internet? (%w)", host, reached.Err))
		}
		return as(Unreached, fmt.Errorf("%s: %w", host, err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %d %s", req.URL, resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	var done int64
	buf := make([]byte, 64<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			idle.Reset(s.stall)
			if _, err := w.Write(buf[:n]); err != nil {
				return err
			}
			done += int64(n)
			if progress != nil {
				progress(done, s.asset.Size)
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return as(Broken, fmt.Errorf("the connection broke after %d of %d bytes: %w", done, s.asset.Size, err))
		}
	}
}

// unpack writes the program in the archive at path, a .tgz that holds it
// alone, to w.
func unpack(w io.Writer, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	zipped, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	files := tar.NewReader(zipped)
	for {
		h, err := files.Next()
		if err == io.EOF {
			return errors.New("there is no cloudflared in it")
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeReg && h.Name == "cloudflared" {
			_, err := io.Copy(w, files)
			return err
		}
	}
}
