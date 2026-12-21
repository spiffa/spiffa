package files

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/rename"
)

// ErrOutsideRoots is IngestPath's refusal of a path that is not inside one
// of the allowed folders, or that leads out of them through a symlink.
var ErrOutsideRoots = errors.New("outside the allowed folders")

// ErrBadPath is IngestPath's refusal of a path it reads no file from: one
// that is not absolute, cannot be opened or is not a regular file.
var ErrBadPath = errors.New("no file to read there")

// badPath is an ErrBadPath that says why; errors.Is matches the reason too.
type badPath struct{ err error }

func (e badPath) Error() string   { return e.err.Error() }
func (e badPath) Unwrap() []error { return []error{e.err, ErrBadPath} }

// mimeTypes are the MIME types of the extensions Spiffa knows; the type of any
// other file is sniffed from its first bytes.
var mimeTypes = map[string]string{
	".glb":      "model/gltf-binary",
	".ktx2":     "image/ktx2",
	".png":      "image/png",
	".jpg":      "image/jpeg",
	".jpeg":     "image/jpeg",
	".webp":     "image/webp",
	".gif":      "image/gif",
	".svg":      "image/svg+xml",
	".tif":      "image/tiff",
	".tiff":     "image/tiff",
	".mp4":      "video/mp4",
	".webm":     "video/webm",
	".mov":      "video/quicktime",
	".mkv":      "video/x-matroska",
	".m4v":      "video/mp4",
	".wav":      "audio/wav",
	".ogg":      "audio/ogg",
	".opus":     "audio/opus",
	".mp3":      "audio/mpeg",
	".flac":     "audio/flac",
	".m4a":      "audio/mp4",
	".aac":      "audio/aac",
	".md":       "text/markdown",
	".markdown": "text/markdown",
	".txt":      "text/plain",
	".json":     "application/json",
	".js":       "text/javascript",
	".mjs":      "text/javascript",
	".css":      "text/css",
	".wasm":     "application/wasm",
}

// MIMEFor is the MIME type of name's extension, any case, or "" for one
// Spiffa does not know.
func MIMEFor(name string) string {
	return mimeTypes[strings.ToLower(filepath.Ext(name))]
}

// IngestPath stores the file at path, which must be an absolute path inside
// one of roots. It is read through an os.Root of the first root that
// contains it. A symlink that os.Root will not follow, an absolute one or
// one leading out of that root, is resolved, and its target is read through
// an os.Root of the root that holds it. Only a path outside every root, or a
// symlink whose target is, is an ErrOutsideRoots, and then nothing is
// stored; a path that names no regular file is an ErrBadPath. A file whose
// bytes are stored already keeps the stored blob.
func (f *Files) IngestPath(ctx context.Context, path string, roots []string) (Blob, error) {
	src, err := f.OpenInRoots(path, roots)
	if err != nil {
		return Blob{}, err
	}
	defer src.Close()
	return f.ingest(ctx, src, path)
}

// IngestReader stores what r holds, a file named name, whose extension
// decides its MIME type when Spiffa knows it; otherwise the type is sniffed.
// More than maxBytes is refused with an *http.MaxBytesError, and nothing is
// stored.
func (f *Files) IngestReader(ctx context.Context, r io.Reader, name string, maxBytes int64) (Blob, error) {
	return f.ingest(ctx, http.MaxBytesReader(nil, io.NopCloser(r), maxBytes), name)
}

// OpenInRoots is OpenInRoots that never opens a file in the store's home.
func (f *Files) OpenInRoots(path string, roots []string) (*os.File, error) {
	return OpenInRoots(path, roots, f.home)
}

// OpenInRoots opens the regular file at path, an absolute path, through the
// first of roots that contains it, or, when a symlink leads out of that
// root, through the root that holds the symlink's target: where IngestPath
// reads from, with its refusals, ErrOutsideRoots and ErrBadPath. A root
// contains what is in it by whichever name path has for that (links.Holder):
// the folder that a root is a link to, and the other way round. What it opened
// is then looked at where the system says it is (links.Opened): a file in one
// of except, as Spiffa's home, or outside every root, is refused, also where a
// link on its path was changed between the checks and the open.
func OpenInRoots(path string, roots []string, except ...string) (*os.File, error) {
	if !filepath.IsAbs(path) {
		return nil, badPath{fmt.Errorf("%s is not an absolute path", path)}
	}
	root, rel, named := within(path, roots)
	if !named {
		outside := fmt.Errorf("%s is %w", path, ErrOutsideRoots) // also of one that is not there
		if links.OnNetwork(path) {
			return nil, outside // and not looked at
		}
		var err error
		if root, rel, err = links.Holder(path, roots...); err != nil || root == "" {
			return nil, outside
		}
	}
	var file *os.File
	var err error
	if named && runtime.GOOS == "windows" {
		// within takes proj for Proj there, which are two in a folder whose
		// names keep their case apart
		file, err = openTarget(path, roots)
	} else if file, err = openIn(root, rel); escapes(err) {
		file, err = openTarget(path, roots)
	}
	if escapes(err) || errors.Is(err, ErrOutsideRoots) {
		return nil, fmt.Errorf("%s is %w", path, ErrOutsideRoots)
	}
	if err != nil {
		return nil, badPath{fmt.Errorf("opening %s: %w", path, err)}
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%s is not a file", path)
	}
	if err != nil {
		file.Close()
		return nil, badPath{err}
	}
	if !openedIn(file, roots, except) {
		file.Close()
		return nil, fmt.Errorf("%s is %w", path, ErrOutsideRoots)
	}
	return file, nil
}

// openedIn tells whether the file is where the system says it is in one of
// roots and in none of except. One whose place cannot be told is not.
func openedIn(file *os.File, roots, except []string) bool {
	at, err := links.Opened(file)
	if err != nil {
		return false
	}
	if out, _, err := links.Holder(at, except...); err != nil || out != "" {
		return false
	}
	in, _, err := links.Holder(at, roots...)
	return err == nil && in != ""
}

// within finds the first of roots that contains path, by the names alone,
// and path relative to it. On Windows it takes a name in another case for the
// same, as most folders there do: openTarget tells the two apart.
func within(path string, roots []string) (root, rel string, ok bool) {
	for _, r := range roots {
		// Rel cleans both paths, so a local rel has no ".." and path is
		// inside r, not merely starting with the same letters.
		if p, err := filepath.Rel(r, path); err == nil && filepath.IsLocal(p) {
			return r, p, true
		}
	}
	return "", "", false
}

// openIn opens rel through an os.Root of root.
func openIn(root, rel string) (*os.File, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer r.Close() // files opened through it stay open
	// O_NONBLOCK keeps the open of a FIFO from waiting for a writer; a
	// regular file reads as usual.
	return r.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}

// InRoots tells whether path, an absolute path, is inside one of roots once
// its symlinks are resolved, by where it leads: where IngestPath reads from,
// for a folder whose files are read later. A path that cannot be resolved, as
// one that is not there, is not, nor is one on the network (links.OnNetwork)
// that none of them has by name, which is not looked at.
func InRoots(path string, roots []string) bool {
	if _, _, named := within(path, roots); !named && links.OnNetwork(path) {
		return false
	}
	root, _, err := links.Holder(path, roots...)
	return err == nil && root != ""
}

// openTarget opens the file path leads to after all its symlinks, which
// os.Root follows only when they are relative and stay in their own root. The
// target is opened through an os.Root of the root that holds it, so a link
// changed to lead out after it was resolved is still refused. A target
// outside every root is an ErrOutsideRoots.
func openTarget(path string, roots []string) (*os.File, error) {
	root, rel, err := links.Holder(path, roots...)
	if err != nil {
		return nil, err
	}
	if root == "" {
		return nil, ErrOutsideRoots
	}
	return openIn(root, rel)
}

// escapes reports whether err is an os.Root's refusal of a path that leads
// out of the root, as a symlink pointing out of it does. The os package does
// not export that error, so this compares its text;
// TestIngestRefusesSymlinkEscape fails if the text ever changes.
func escapes(err error) bool {
	var pe *fs.PathError
	return errors.As(err, &pe) && pe.Err.Error() == "path escapes from parent"
}

// ingest streams r through SHA-256 into a temporary file in tmp/, fsyncs it
// and renames it into blobs/ as a read-only file. A hash that is stored
// already keeps its file, which is touched (place). Any failure, a
// canceled ctx included, removes the temporary file, so a part of a file
// never becomes a blob. name, when given, decides the MIME type by its
// extension.
func (f *Files) ingest(ctx context.Context, r io.Reader, name string) (Blob, error) {
	fail := func(err error) (Blob, error) {
		if name == "" {
			return Blob{}, fmt.Errorf("storing a file: %w", err)
		}
		return Blob{}, fmt.Errorf("storing %s: %w", name, err)
	}
	tmp, err := os.CreateTemp(f.tmp, "ingest-*")
	if err != nil {
		return fail(err)
	}
	renamed := false
	defer func() {
		tmp.Close() // a second Close only returns an error
		if !renamed {
			os.Remove(tmp.Name())
		}
	}()

	hash := sha256.New()
	var head sniffHead
	size, err := io.Copy(io.MultiWriter(tmp, hash, &head), ctxReader{ctx, r})
	if err == nil {
		// A cancel after the last read still stops the rename.
		err = ctx.Err()
	}
	if err == nil {
		err = tmp.Chmod(0o444)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if err == nil {
		err = tmp.Close()
	}
	if err != nil {
		return fail(err)
	}

	b := newBlob(hash.Sum(nil), size, head, name)
	renamed, err = f.place(tmp.Name(), b.Hash)
	if err != nil {
		return fail(err)
	}
	return b, nil
}

// IngestOwned stores the file at path, which Spiffa wrote under home/tmp, by
// renaming it into the store, so a big file is never written twice. When
// its bytes are stored already, path is removed and the stored file is
// touched (place). A file with another name too, a hard link, which may be
// someone else's, as a build that hard-links a package's file makes, is
// copied instead, and only its name at path removed: its other names keep
// the file as it was. A path outside home/tmp is an ErrOutsideRoots, and
// one that names no regular file (a symlink, a folder) an ErrBadPath;
// either is left as it is. name, when given, decides the MIME type by its
// extension.
func (f *Files) IngestOwned(ctx context.Context, path, name string) (Blob, error) {
	if !filepath.IsAbs(path) {
		return Blob{}, badPath{fmt.Errorf("%s is not an absolute path", path)}
	}
	if _, _, ok := within(path, []string{f.tmp}); !ok {
		return Blob{}, fmt.Errorf("%s is %w", path, ErrOutsideRoots)
	}
	// openOwned refuses a link, which a rename would store as a link
	file, err := openOwned(path)
	if err != nil {
		return Blob{}, badPath{fmt.Errorf("opening %s: %w", path, err)}
	}
	defer file.Close()
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%s is not a file", path)
	}
	if err != nil {
		return Blob{}, badPath{err}
	}
	// A file whose names cannot be counted is copied too: a copy changes
	// no one's file.
	if n, err := linkCount(file); err != nil || n > 1 {
		b, err := f.ingest(ctx, file, name)
		if err != nil {
			return Blob{}, err
		}
		return b, removeOwned(file, path)
	}

	hash := sha256.New()
	var head sniffHead
	size, err := io.Copy(io.MultiWriter(hash, &head), ctxReader{ctx, file})
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = file.Chmod(0o444)
	}
	if err == nil {
		err = file.Sync()
	}
	var moved bool
	b := newBlob(hash.Sum(nil), size, head, name)
	if err == nil {
		moved, err = f.place(path, b.Hash)
	}
	if err == nil && !moved {
		err = removeOwned(file, path)
	}
	if err != nil {
		return Blob{}, fmt.Errorf("storing %s: %w", path, err)
	}
	return b, nil
}

// newBlob is the blob of a file whose SHA-256 is sum: its MIME type is the
// one name's extension has, else the one its first bytes (head) tell.
func newBlob(sum []byte, size int64, head sniffHead, name string) Blob {
	b := Blob{Hash: hex.EncodeToString(sum), Size: size, MIME: MIMEFor(name)}
	if b.MIME == "" {
		b.MIME = http.DetectContentType(head)
	}
	return b
}

// place moves the finished, read-only file at path into the store as the
// blob of hash, and tells whether it did. When that blob is stored already,
// it touches the stored file instead, so that a sweep of files unused for a
// while keeps it, and leaves path to the caller. It holds the store (Hold)
// meanwhile, for a caller that does not: a sweep that read the stored file's
// time before it was touched would remove it after.
func (f *Files) place(path, hash string) (moved bool, err error) {
	defer f.Hold()()
	dest := f.Path(hash)
	dir := filepath.Dir(dest)
	for until := time.Now().Add(placeWait); ; time.Sleep(time.Millisecond) {
		now := time.Now()
		if err = os.Chtimes(dest, now, now); err == nil {
			return false, nil
		}
		if errors.Is(err, fs.ErrNotExist) {
			if err = os.MkdirAll(dir, 0o700); err != nil {
				return false, err
			}
			// Two ingests of the same bytes at once may both rename; the
			// second replaces the first with the same bytes.
			if err = os.Rename(path, dest); err == nil {
				// The rename is only durable once the directory is synced.
				return true, syncDir(dir)
			}
		}
		// Windows renames nothing over a read-only file, such as the blob
		// another ingest just put there
		if !rename.InUse(err) || time.Now().After(until) {
			return false, err
		}
	}
}

// placeWait is how long place tries a file again that Windows says is in use.
const placeWait = 5 * time.Second

// sniffHead keeps the first 512 bytes written to it, all that
// http.DetectContentType reads.
type sniffHead []byte

func (h *sniffHead) Write(p []byte) (int, error) {
	if room := 512 - len(*h); room > 0 {
		*h = append(*h, p[:min(room, len(p))]...)
	}
	return len(p), nil
}

// ctxReader stops reading once its context is done.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
