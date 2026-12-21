package files

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/rename"
	"github.com/spiffa/spiffa/internal/testenv"
)

// openTest opens a file store in a fresh home and returns it with the home.
func openTest(t *testing.T) (*Files, string) {
	t.Helper()
	home := filepath.Join(t.TempDir(), "home")
	f, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	return f, home
}

// write writes a file and returns its path.
func write(t *testing.T, path string, data []byte) string {
	t.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// stored lists the files under home's blobs and tmp, relative to home.
func stored(t *testing.T, home string) []string {
	t.Helper()
	var out []string
	for _, dir := range []string{"blobs", "tmp"} {
		err := filepath.WalkDir(filepath.Join(home, dir), func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				rel, _ := filepath.Rel(home, path)
				out = append(out, rel)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// storesNothing fails the test when anything is in home's blobs or tmp.
func storesNothing(t *testing.T, home string) {
	t.Helper()
	if got := stored(t, home); len(got) != 0 {
		t.Errorf("stored %v, want nothing", got)
	}
}

func hashOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestIngestDedupes(t *testing.T) {
	f, home := openTest(t)
	root := t.TempDir()
	data := []byte("glTF binary bytes")
	a := write(t, filepath.Join(root, "a.glb"), data)
	b := write(t, filepath.Join(root, "b.glb"), data)

	first, err := f.IngestPath(t.Context(), a, []string{root})
	if err != nil {
		t.Fatal(err)
	}
	want := Blob{Hash: hashOf(data), Size: int64(len(data)), MIME: "model/gltf-binary"}
	if first != want {
		t.Fatalf("IngestPath = %+v, want %+v", first, want)
	}
	second, err := f.IngestPath(t.Context(), b, []string{root})
	if err != nil || second != want {
		t.Fatalf("the same bytes again = %+v, %v; want %+v", second, err, want)
	}
	third, err := f.IngestReader(t.Context(), bytes.NewReader(data), "", 1<<20)
	if err != nil || third.Hash != want.Hash {
		t.Fatalf("the same bytes from a reader = %+v, %v; want hash %s", third, err, want.Hash)
	}
	h := want.Hash
	if got, want := stored(t, home), []string{filepath.Join("blobs", "sha256", h[:2], h[2:4], h)}; !equal(got, want) {
		t.Fatalf("stored %v, want %v", got, want)
	}
}

func equal(a, b []string) bool {
	return strings.Join(a, "\n") == strings.Join(b, "\n")
}

func TestIngestRefusesOutsideRoots(t *testing.T) {
	f, home := openTest(t)
	root := t.TempDir()
	for _, path := range []string{testenv.SystemFile(), root + "/../../etc/passwd", root + "-other/x.glb"} {
		_, err := f.IngestPath(t.Context(), path, []string{root})
		want := path + " is outside the allowed folders"
		if err == nil || err.Error() != want || !errors.Is(err, ErrOutsideRoots) {
			t.Errorf("IngestPath(%s): %v, want %q, an ErrOutsideRoots", path, err, want)
		}
	}
	if _, err := f.IngestPath(t.Context(), testenv.SystemFile(), nil); !errors.Is(err, ErrOutsideRoots) {
		t.Errorf("IngestPath with no roots: %v, want ErrOutsideRoots", err)
	}
	storesNothing(t, home)
}

// A folder is in the roots by its name and by where its symlinks lead, as
// IngestPath reads its files; one that is not there is not.
func TestInRoots(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	linkedRoot := filepath.Join(t.TempDir(), "root")
	for link, target := range map[string]string{filepath.Join(root, "out"): outside, filepath.Join(root, "in"): filepath.Join(root, "real"), linkedRoot: root} {
		if err := links.Dir(target, link); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string]bool{
		root: true, filepath.Join(root, "real"): true, filepath.Join(root, "in"): true, filepath.Join(root, "gone"): false,
		filepath.Join(root, "out"): false, filepath.Join(root, "out", "x"): false, outside: false, filepath.Dir(root): false,
		root + "x": false,
	} {
		if got := InRoots(path, []string{root}); got != want {
			t.Errorf("InRoots(%s) = %t, want %t", path, got, want)
		}
	}
	if !InRoots(filepath.Join(linkedRoot, "real"), []string{linkedRoot}) {
		t.Errorf("a folder in a root that is a symlink is outside it")
	}
}

func TestIngestRefusesSymlinkEscape(t *testing.T) {
	f, home := openTest(t)
	root, outside := t.TempDir(), t.TempDir()
	secret := write(t, filepath.Join(outside, "secret.glb"), []byte("not yours"))
	refused := func(path string) {
		t.Helper()
		_, err := f.IngestPath(t.Context(), path, []string{root})
		if want := path + " is outside the allowed folders"; err == nil || err.Error() != want || !errors.Is(err, ErrOutsideRoots) {
			t.Errorf("IngestPath(%s): %v, want %q, an ErrOutsideRoots", path, err, want)
		}
		storesNothing(t, home)
	}
	if err := links.Dir(outside, filepath.Join(root, "dir")); err != nil {
		t.Fatal(err)
	}
	refused(filepath.Join(root, "dir", "secret.glb"))
	for name, target := range map[string]string{"absolute.glb": secret, "relative.glb": filepath.Join("..", filepath.Base(outside), "secret.glb")} {
		link := filepath.Join(root, name)
		testenv.Symlink(t, target, link)
		refused(link)
	}

	// A symlink that stays inside the root is followed.
	write(t, filepath.Join(root, "real.glb"), []byte("yours"))
	testenv.Symlink(t, "real.glb", filepath.Join(root, "inside.glb"))
	if b, err := f.IngestPath(t.Context(), filepath.Join(root, "inside.glb"), []string{root}); err != nil || b.Hash != hashOf([]byte("yours")) {
		t.Fatalf("a symlink inside the root = %+v, %v", b, err)
	}
}

// A folder behind a link, as a Mac's temporary folder and many a home folder
// are, has two names: a root named by either has what is in it by the other.
// A link in it that leads out of the roots stays refused by both, and so does
// a file outside, told as one that is not there is.
func TestRootsAreTheirFoldersByEveryWay(t *testing.T) {
	f, home := openTest(t)
	base := t.TempDir()
	real, outside := filepath.Join(base, "real"), filepath.Join(base, "outside")
	for _, dir := range []string{filepath.Join(real, "project", "kit"), outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(real, "project", "kit", "mine.glb"), []byte("yours"))
	write(t, filepath.Join(outside, "secret.glb"), []byte("not yours"))
	way := filepath.Join(base, "way")
	if err := errors.Join(links.Dir(real, way), links.Dir(outside, filepath.Join(real, "project", "out"))); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{way, real}, {real, way}} {
		roots, folder := []string{filepath.Join(c[0], "project")}, filepath.Join(c[1], "project")
		for _, path := range []string{filepath.Join(folder, "out", "secret.glb"), filepath.Join(c[1], "project"), filepath.Join(outside, "secret.glb"),
			filepath.Join(c[1], "gone.glb"), filepath.Join(folder, "gone.glb")} {
			_, err := f.IngestPath(t.Context(), path, roots)
			want := path + " is outside the allowed folders"
			if path == folder {
				want = path + " is not a file"
			}
			if err == nil || err.Error() != want {
				t.Errorf("IngestPath(%s, %v): %v, want %q", path, roots, err, want)
			}
			storesNothing(t, home)
		}
		if InRoots(filepath.Join(folder, "out"), roots) || !InRoots(filepath.Join(folder, "kit"), roots) || !InRoots(folder, roots) {
			t.Errorf("InRoots of what is in %s by the name %s, or leads out of it, is wrong", roots, folder)
		}
	}
	for _, c := range [][2]string{{way, real}, {real, way}} {
		roots, path := []string{filepath.Join(c[0], "project")}, filepath.Join(c[1], "project", "kit", "mine.glb")
		if b, err := f.IngestPath(t.Context(), path, roots); err != nil || b.Hash != hashOf([]byte("yours")) {
			t.Errorf("IngestPath(%s, %v) = %+v, %v; want the file", path, roots, b, err)
		}
	}
}

// symlink makes link point to target.
func symlink(t *testing.T, target, link string) string {
	t.Helper()
	testenv.Symlink(t, target, link)
	return link
}

// TestIngestFollowsLinksThatStayInTheRoots: os.Root follows no absolute
// symlink and none out of its own root, yet a link whose target is in an
// allowed folder is allowed, as the scene viewer's absolute links into the
// game's assets are.
func TestIngestFollowsLinksThatStayInTheRoots(t *testing.T) {
	f, home := openTest(t)
	a, b := t.TempDir(), t.TempDir()
	write(t, filepath.Join(a, "real.glb"), []byte("in a"))
	if err := os.Mkdir(filepath.Join(b, "kit"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(b, "kit", "props.glb"), []byte("in b"))
	secret := write(t, filepath.Join(t.TempDir(), "secret.glb"), []byte("not yours"))
	symlink(t, secret, filepath.Join(b, "out.glb"))
	roots := []string{a, b}

	refused := map[string][]string{
		// Into b, then out of both roots.
		symlink(t, filepath.Join(b, "out.glb"), filepath.Join(a, "chain.glb")): roots,
		// Into b, which is not allowed this time.
		symlink(t, filepath.Join(b, "kit", "props.glb"), filepath.Join(a, "props.glb")): {a},
	}
	for path, roots := range refused {
		_, err := f.IngestPath(t.Context(), path, roots)
		if want := path + " is outside the allowed folders"; err == nil || err.Error() != want || !errors.Is(err, ErrOutsideRoots) {
			t.Errorf("IngestPath(%s, %v): %v, want %q, an ErrOutsideRoots", path, roots, err, want)
		}
	}
	// A link to nothing is a missing file, wherever it points.
	dangling := symlink(t, filepath.Join(a, "missing.glb"), filepath.Join(a, "dangling.glb"))
	if _, err := f.IngestPath(t.Context(), dangling, roots); !errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrOutsideRoots) {
		t.Errorf("IngestPath(%s): %v, want fs.ErrNotExist", dangling, err)
	}
	storesNothing(t, home)

	// A root that is itself a symlink holds what its target holds.
	aLink := symlink(t, a, filepath.Join(t.TempDir(), "a-link"))
	for _, c := range []struct {
		path  string
		roots []string
		want  string
	}{
		// An absolute link inside its own root, to a file and to a folder.
		{symlink(t, filepath.Join(a, "real.glb"), filepath.Join(a, "abs.glb")), roots, "in a"},
		{filepath.Join(symlink(t, a, filepath.Join(a, "self")), "real.glb"), roots, "in a"},
		{filepath.Join(aLink, "abs.glb"), []string{aLink}, "in a"},
		// From one root into the other, absolute and relative, to a file and
		// to a folder.
		{filepath.Join(a, "props.glb"), roots, "in b"},
		{symlink(t, filepath.Join("..", filepath.Base(b), "kit", "props.glb"), filepath.Join(a, "rel.glb")), roots, "in b"},
		{filepath.Join(symlink(t, filepath.Join(b, "kit"), filepath.Join(a, "kit")), "props.glb"), roots, "in b"},
	} {
		if got, err := f.IngestPath(t.Context(), c.path, c.roots); err != nil || got.Hash != hashOf([]byte(c.want)) {
			t.Errorf("IngestPath(%s, %v) = %+v, %v; want the bytes %q", c.path, c.roots, got, err, c.want)
		}
	}
}

// A folder is no file to store (a FIFO, on Unix: fifo_unix_test.go).
func TestIngestPathRefusesWhatIsNotAFile(t *testing.T) {
	f, home := openTest(t)
	root := t.TempDir()
	if _, err := f.IngestPath(t.Context(), root, []string{root}); !errors.Is(err, ErrBadPath) || err.Error() != root+" is not a file" {
		t.Errorf("IngestPath(%s): %v, want %q", root, err, root+" is not a file")
	}
	missing := filepath.Join(root, "missing.glb")
	if _, err := f.IngestPath(t.Context(), missing, []string{root}); !errors.Is(err, fs.ErrNotExist) || !errors.Is(err, ErrBadPath) || errors.Is(err, ErrOutsideRoots) {
		t.Errorf("IngestPath(%s): %v, want fs.ErrNotExist", missing, err)
	}
	if _, err := f.IngestPath(t.Context(), "a.glb", []string{root}); !errors.Is(err, ErrBadPath) || err.Error() != "a.glb is not an absolute path" {
		t.Errorf("a relative path: %v, want %q", err, "a.glb is not an absolute path")
	}
	storesNothing(t, home)
}

func TestIngestMIME(t *testing.T) {
	f, _ := openTest(t)
	root := t.TempDir()
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR")
	for name, want := range map[string]string{
		"hero.glb":       "model/gltf-binary",
		"albedo.KTX2":    "image/ktx2",
		"plan.md":        "text/markdown",
		"clip.mov":       "video/quicktime",
		"clip.mkv":       "video/x-matroska",
		"clip.m4v":       "video/mp4",
		"voice.m4a":      "audio/mp4",
		"voice.aac":      "audio/aac",
		"front.jpg":      "image/jpeg",
		"look.js":        "text/javascript",
		"glue.mjs":       "text/javascript",
		"basis.wasm":     "application/wasm",
		"look.css":       "text/css",
		"no-extension":   "image/png",
		"unknown.xyz":    "image/png",
		"render.png.bak": "image/png",
	} {
		path := write(t, filepath.Join(root, name), png)
		if b, err := f.IngestPath(t.Context(), path, []string{root}); err != nil || b.MIME != want {
			t.Errorf("the MIME type of %s = %q, %v; want %q", name, b.MIME, err, want)
		}
	}
	if b, err := f.IngestReader(t.Context(), bytes.NewReader(png), "", 1<<20); err != nil || b.MIME != "image/png" {
		t.Errorf("the MIME type of PNG bytes from a reader = %q, %v; want image/png", b.MIME, err)
	}
	if b, err := f.IngestReader(t.Context(), bytes.NewReader(png), "upload.GLB", 1<<20); err != nil || b.MIME != "model/gltf-binary" {
		t.Errorf("the MIME type of upload.GLB from a reader = %q, %v; want model/gltf-binary", b.MIME, err)
	}
	if got := MIMEFor("Front.PNG"); got != "image/png" {
		t.Errorf("MIMEFor(Front.PNG) = %q, want image/png", got)
	}
}

func TestBlobsAreReadOnly(t *testing.T) {
	f, home := openTest(t)
	b, err := f.IngestReader(t.Context(), strings.NewReader("never changed"), "", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(home, "blobs", "sha256", b.Hash[:2], b.Hash[2:4], b.Hash))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode() != 0o444 {
		t.Fatalf("a blob's mode is %v, want -r--r--r--", info.Mode())
	}
}

func TestIngestReaderRefusesMoreThanMaxBytes(t *testing.T) {
	f, home := openTest(t)
	_, err := f.IngestReader(t.Context(), strings.NewReader("eleven byte"), "", 10)
	var tooLarge *http.MaxBytesError
	if !errors.As(err, &tooLarge) || tooLarge.Limit != 10 {
		t.Fatalf("11 bytes with maxBytes 10: %v, want an *http.MaxBytesError of 10", err)
	}
	storesNothing(t, home)
	if b, err := f.IngestReader(t.Context(), strings.NewReader("ten bytes!"), "", 10); err != nil || b.Size != 10 {
		t.Fatalf("10 bytes with maxBytes 10 = %+v, %v", b, err)
	}
}

// failingReader gives some bytes, then fails.
type failingReader struct{ sent bool }

func (r *failingReader) Read(p []byte) (int, error) {
	if r.sent {
		return 0, errors.New("the connection dropped")
	}
	r.sent = true
	return copy(p, "the first part"), nil
}

// cancelingReader gives some bytes and cancels the context after them.
type cancelingReader struct {
	cancel context.CancelFunc
	reads  int
}

func (r *cancelingReader) Read(p []byte) (int, error) {
	r.reads++
	if r.reads == 2 {
		r.cancel()
	}
	return copy(p, "more bytes "), nil
}

func TestFailedIngestLeavesNothing(t *testing.T) {
	f, home := openTest(t)
	if _, err := f.IngestReader(t.Context(), &failingReader{}, "", 1<<20); err == nil || !strings.Contains(err.Error(), "the connection dropped") {
		t.Errorf("a reader that fails: %v, want its error", err)
	}
	storesNothing(t, home)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := f.IngestReader(ctx, &cancelingReader{cancel: cancel}, "", 1<<20); !errors.Is(err, context.Canceled) {
		t.Errorf("a context canceled while reading: %v, want context.Canceled", err)
	}
	storesNothing(t, home)

	root := t.TempDir()
	path := write(t, filepath.Join(root, "a.glb"), []byte("x"))
	if _, err := f.IngestPath(ctx, path, []string{root}); !errors.Is(err, context.Canceled) {
		t.Errorf("IngestPath with a canceled context: %v, want context.Canceled", err)
	}
	storesNothing(t, home)
}

// serve asks ServeBlob for hash with the request headers given; an error
// is what ServeBlob returned without answering.
func serve(f *Files, hash, name string, header map[string]string) (*httptest.ResponseRecorder, error) {
	return serveTwin(f, hash, name, "", header)
}

// serveTwin is serve of a blob with the gzip twin gz.
func serveTwin(f *Files, hash, name, gz string, header map[string]string) (*httptest.ResponseRecorder, error) {
	r := httptest.NewRequest(http.MethodGet, "/api/blobs/"+hash, nil)
	for k, v := range header {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	return w, f.ServeBlob(w, r, hash, name, gz)
}

// served is serve for a blob that is stored.
func served(t *testing.T, f *Files, hash, name string, header map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	w, err := serve(f, hash, name, header)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// A blob's gzip twin goes, with its own ETag, to a request that takes
// gzip and asks for no range; any other gets the blob as it is.
func TestServeBlobGzipTwin(t *testing.T) {
	f, _ := openTest(t)
	text := strings.Repeat(`{"cap": "ochre"}`, 64)
	b, err := f.IngestReader(t.Context(), strings.NewReader(text), "cap.json", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	twin, err := f.Gzip(t.Context(), b.Hash)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := f.Gzip(t.Context(), b.Hash); err != nil || again != twin {
		t.Errorf("a second Gzip = %+v, %v, want the same twin %+v", again, err, twin)
	}
	gzipped := map[string]string{"Accept-Encoding": "gzip"}
	w, err := serveTwin(f, b.Hash, "cap.json", twin.Hash, gzipped)
	if err != nil {
		t.Fatal(err)
	}
	h := w.Header()
	if w.Code != http.StatusOK || h.Get("Content-Encoding") != "gzip" || h.Get("ETag") != `"`+b.Hash+`.gz"` || h.Get("Vary") != "Accept-Encoding" ||
		h.Get("Content-Type") != "application/json" || int64(w.Body.Len()) != twin.Size {
		t.Fatalf("the twin: %d %v", w.Code, h)
	}
	z, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(z); err != nil || string(got) != text {
		t.Errorf("the twin holds %.40q…, %v", got, err)
	}
	w, err = serveTwin(f, b.Hash, "cap.json", twin.Hash, map[string]string{"Accept-Encoding": "gzip", "If-None-Match": `"` + b.Hash + `.gz"`})
	if err != nil || w.Code != http.StatusNotModified {
		t.Errorf("If-None-Match with the twin's ETag: %d, %v, want 304", w.Code, err)
	}
	for what, header := range map[string]map[string]string{
		"without gzip": nil, "with a range": {"Accept-Encoding": "gzip", "Range": "bytes=0-9"}, "with gzip;q=0": {"Accept-Encoding": "gzip;q=0"},
	} {
		w, err := serveTwin(f, b.Hash, "cap.json", twin.Hash, header)
		if err != nil || w.Header().Get("Content-Encoding") != "" || w.Header().Get("ETag") != `"`+b.Hash+`"` || !strings.HasPrefix(text, w.Body.String()) {
			t.Errorf("a request %s: %d %v %.20q, %v; want the blob as it is", what, w.Code, w.Header(), w.Body.String(), err)
		}
	}
	// a twin that is not stored leaves the blob as it is
	missing := strings.Repeat("0", 64)
	if w, err := serveTwin(f, b.Hash, "cap.json", missing, gzipped); err != nil || w.Header().Get("Content-Encoding") != "" || w.Body.String() != text {
		t.Errorf("a twin that is not stored: %v %v", w.Header(), err)
	}
}

func TestAcceptsGzip(t *testing.T) {
	for header, want := range map[string]bool{
		"": false, "gzip": true, "gzip, deflate, br, zstd": true, "br;q=1.0, GZIP;q=0.5": true,
		"gzip;q=0": false, "gzip; q=0.000": false, "identity": false, "x-gzip": false, "gzip;q=nope": false,
	} {
		if got := AcceptsGzip(header); got != want {
			t.Errorf("AcceptsGzip(%q) = %v, want %v", header, got, want)
		}
	}
}

// hundredBytes ingests the bytes 0 to 99.
func hundredBytes(t *testing.T, f *Files) ([]byte, Blob) {
	t.Helper()
	data := make([]byte, 100)
	for i := range data {
		data[i] = byte(i)
	}
	b, err := f.IngestReader(t.Context(), bytes.NewReader(data), "", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	return data, b
}

func TestServeBlobRange(t *testing.T) {
	f, _ := openTest(t)
	data, b := hundredBytes(t, f)
	w := served(t, f, b.Hash, "data.bin", map[string]string{"Range": "bytes=10-19"})
	if w.Code != http.StatusPartialContent || !bytes.Equal(w.Body.Bytes(), data[10:20]) {
		t.Fatalf("Range bytes=10-19: %d %v, want 206 %v", w.Code, w.Body.Bytes(), data[10:20])
	}
	if got := w.Header().Get("ETag"); got != `"`+b.Hash+`"` {
		t.Errorf("ETag %s, want %q", got, b.Hash)
	}
	if got := w.Header().Get("Content-Range"); got != "bytes 10-19/100" {
		t.Errorf("Content-Range %s, want bytes 10-19/100", got)
	}
}

func TestServeBlobNotModified(t *testing.T) {
	f, _ := openTest(t)
	_, b := hundredBytes(t, f)
	w := served(t, f, b.Hash, "data.bin", map[string]string{"If-None-Match": `"` + b.Hash + `"`})
	if w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Fatalf("If-None-Match with the ETag: %d with %d bytes, want 304 and none", w.Code, w.Body.Len())
	}
}

func TestServeBlobHeaders(t *testing.T) {
	f, _ := openTest(t)
	data, b := hundredBytes(t, f)
	w := served(t, f, b.Hash, "Pää näkymä;1.glb", nil)
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), data) {
		t.Fatalf("GET: %d, %d bytes; want 200 and the blob", w.Code, w.Body.Len())
	}
	for name, want := range map[string]string{
		"Cache-Control":       "private, max-age=31536000, immutable",
		"Content-Disposition": "inline; filename*=UTF-8''P%C3%A4%C3%A4%20n%C3%A4kym%C3%A4%3B1.glb",
		"Content-Type":        "model/gltf-binary",
		"Accept-Ranges":       "bytes",
		// an SVG or HTML file runs no script and reaches nothing as a page
		"Content-Security-Policy": "sandbox",
	} {
		if got := w.Header().Get(name); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
	w = served(t, f, b.Hash, "", nil)
	if got := w.Header().Get("Content-Disposition"); got != "inline" {
		t.Errorf("Content-Disposition without a name: %s, want inline", got)
	}
}

// A profile build's scripts, and the data, WebAssembly and styles they load,
// go without the sandbox, so that a Worker the build starts from its own
// files runs with Spiffa's origin and fetches the files beside it; any other
// build file is sandboxed as a blob is.
func TestServeBuildFileSandbox(t *testing.T) {
	f, _ := openTest(t)
	_, b := hundredBytes(t, f)
	for name, sandboxed := range map[string]bool{
		"worker.js": false, "lib/m.mjs": false, "basis.WASM": false, "look.json": false, "ui.css": false,
		"page.html": true, "icon.svg": true, "hero.glb": true, "tex.png": true, "notes.txt": true, "LICENSE": true,
	} {
		r := httptest.NewRequest(http.MethodGet, "/x", nil)
		w := httptest.NewRecorder()
		if err := f.ServeBuildFile(w, r, b.Hash, name, ""); err != nil {
			t.Fatal(err)
		}
		if got := slices.Contains(w.Header().Values("Content-Security-Policy"), "sandbox"); got != sandboxed || w.Code != http.StatusOK {
			t.Errorf("%s: %d, sandboxed %v, want %v", name, w.Code, got, sandboxed)
		}
		// the blob itself stays sandboxed, a script too
		if w := served(t, f, b.Hash, name, nil); w.Header().Get("Content-Security-Policy") != "sandbox" {
			t.Errorf("the blob of %s: %v, want sandboxed", name, w.Header())
		}
	}
}

func TestServeBlobOfAnUnknownBlob(t *testing.T) {
	f, _ := openTest(t)
	for _, hash := range []string{hashOf([]byte("never stored")), "../../../etc/passwd", strings.ToUpper(hashOf(nil))} {
		w, err := serve(f, hash, "x.glb", nil)
		if !errors.Is(err, fs.ErrNotExist) || len(w.Header()) != 0 || w.Body.Len() != 0 {
			t.Errorf("GET %s: %v, %v; want fs.ErrNotExist and no answer", hash, err, w.Header())
		}
		if _, err := f.Open(hash); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Open(%s): %v, want fs.ErrNotExist", hash, err)
		}
	}
}

func TestOpenReadsTheBlob(t *testing.T) {
	f, _ := openTest(t)
	data, b := hundredBytes(t, f)
	file, err := f.Open(b.Hash)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if got, err := io.ReadAll(file); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("reading the blob = %v, %v", got, err)
	}
}

// mtime is when the file at path last changed.
func mtime(t *testing.T, path string) time.Time {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.ModTime()
}

// age sets the file at path's times an hour back, as a blob stored long ago.
func age(t *testing.T, path string) time.Time {
	t.Helper()
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	return old
}

// mode is the permissions of the file at path.
func mode(t *testing.T, path string) fs.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

// statNow is the file at path's info with its identity read at once, for an
// os.SameFile after a move: on Windows, os.Stat leaves a file's ID to be
// read by path when os.SameFile first asks, when the path is gone.
func statNow(t *testing.T, path string) fs.FileInfo {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	return info
}

// The same bytes stored again touch the stored file, so a sweep of files
// unused for a day never removes one that was just stored again.
func TestIngestDedupeTouchesFile(t *testing.T) {
	f, _ := openTest(t)
	data := []byte("glTF binary bytes")
	b, err := f.IngestReader(t.Context(), bytes.NewReader(data), "a.glb", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	old := age(t, f.Path(b.Hash))
	if _, err := f.IngestReader(t.Context(), bytes.NewReader(data), "b.glb", 1<<20); err != nil {
		t.Fatal(err)
	}
	if got := mtime(t, f.Path(b.Hash)); !got.After(old) {
		t.Errorf("the stored file's time %v after the same bytes came again, want after %v", got, old)
	}
}

// A file Spiffa wrote under its tmp folder is stored by a rename: the same
// file, never a copy. The same bytes again remove the new file and touch
// the stored one.
func TestIngestOwnedMovesWithoutCopy(t *testing.T) {
	f, home := openTest(t)
	dir := filepath.Join(home, "tmp", "derive-x")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	data := []byte(`{"spiffaStats":1}`)
	out := write(t, filepath.Join(dir, "out"), data)
	before := statNow(t, out)
	b, err := f.IngestOwned(t.Context(), out, "stats.json")
	if err != nil {
		t.Fatal(err)
	}
	if want := (Blob{Hash: hashOf(data), Size: int64(len(data)), MIME: "application/json"}); b != want {
		t.Fatalf("IngestOwned = %+v, want %+v", b, want)
	}
	after, err := os.Stat(f.Path(b.Hash))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Error("the stored blob is a copy, not the file that was written")
	}
	if after.Mode().Perm() != 0o444 {
		t.Errorf("the stored blob's mode %v, want read-only", after.Mode().Perm())
	}
	if _, err := os.Stat(out); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the file written is still there: %v", err)
	}

	old := age(t, f.Path(b.Hash))
	again := write(t, filepath.Join(dir, "again"), data)
	if got, err := f.IngestOwned(t.Context(), again, "stats.json"); err != nil || got != b {
		t.Fatalf("the same bytes again = %+v, %v; want %+v", got, err, b)
	}
	if _, err := os.Stat(again); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the same bytes written again are still there: %v", err)
	}
	if got := mtime(t, f.Path(b.Hash)); !got.After(old) {
		t.Errorf("the stored file's time %v after the same bytes came again, want after %v", got, old)
	}
	if still, err := os.Stat(f.Path(b.Hash)); err != nil || !os.SameFile(after, still) {
		t.Errorf("the stored blob was replaced: %v", err)
	}
}

// A file under home/tmp with another name too, a hard link, which may be
// someone else's (a build that hard-links a package's file), is copied
// into the store, not moved and made read-only: the other name keeps its
// file as it was, and the store's blob is not that file.
func TestIngestOwnedCopiesAHardLinkedFile(t *testing.T) {
	f, home := openTest(t)
	data := []byte("export const theirs = 1;\n")
	theirs := write(t, filepath.Join(t.TempDir(), "index.js"), data)
	if err := os.Chmod(theirs, 0o644); err != nil {
		t.Fatal(err)
	}
	perm := mode(t, theirs) // 0666 on Windows, where a file is read-only or not
	dir := filepath.Join(home, "tmp", "build-x")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ours := filepath.Join(dir, "entry.js")
	if err := os.Link(theirs, ours); err != nil {
		t.Skipf("no hard link from %s to %s: %v", theirs, ours, err)
	}
	b, err := f.IngestOwned(t.Context(), ours, "entry.js")
	if err != nil || b.Hash != hashOf(data) {
		t.Fatalf("IngestOwned = %+v, %v", b, err)
	}
	info, err := os.Stat(theirs)
	if err != nil || info.Mode().Perm() != perm {
		t.Errorf("their file after the ingest: %v, %v, want %v", info, err, perm)
	}
	if got, err := os.ReadFile(theirs); err != nil || !bytes.Equal(got, data) {
		t.Errorf("their file reads %q, %v", got, err)
	}
	stored, err := os.Stat(f.Path(b.Hash))
	if err != nil || os.SameFile(info, stored) || stored.Mode().Perm() != 0o444 {
		t.Errorf("the stored blob: %v, %v, want a read-only copy", stored, err)
	}
	if _, err := os.Lstat(ours); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the name under tmp is still there: %v", err)
	}
}

// The same bytes stored by many at once, while a sweep removes the blob as
// it finds it, are stored for each of them: one finds the blob there, one
// finds it just gone, and two may both put it there.
func TestIngestTheSameBytesAtOnce(t *testing.T) {
	f, _ := openTest(t)
	data := []byte("the same")
	hash := hashOf(data)
	sweeping, stop := context.WithCancel(t.Context())
	var sweep, wg sync.WaitGroup
	sweep.Go(func() {
		for sweeping.Err() == nil {
			release := f.Exclusive()
			if err := f.Remove(hash); err != nil {
				t.Errorf("the sweep: %v", err)
			}
			release()
		}
	})
	for range 8 {
		wg.Go(func() {
			for range 50 {
				if b, err := f.IngestReader(t.Context(), bytes.NewReader(data), "same.txt", 1<<10); err != nil || b.Hash != hash {
					t.Errorf("storing the same bytes: %+v, %v", b, err)
					return
				}
			}
		})
	}
	wg.Wait()
	stop()
	sweep.Wait()
	if t.Failed() {
		return
	}
	if _, err := f.IngestReader(t.Context(), bytes.NewReader(data), "same.txt", 1<<10); err != nil {
		t.Fatal(err)
	}
	if ok, err := f.Verify(t.Context(), hash); err != nil || !ok {
		t.Errorf("the blob at the end: whole %t, %v", ok, err)
	}
}

// IngestOwned moves only regular files from under home/tmp: anything else
// is left where it is.
func TestIngestOwnedRefusesOutsideTmp(t *testing.T) {
	f, home := openTest(t)
	outside := write(t, filepath.Join(t.TempDir(), "out.glb"), []byte("not Spiffa's"))
	beside := write(t, filepath.Join(home, "out.glb"), []byte("beside tmp"))
	for _, path := range []string{outside, beside, home + "/tmp/../out.glb"} {
		if _, err := f.IngestOwned(t.Context(), path, "out.glb"); !errors.Is(err, ErrOutsideRoots) {
			t.Errorf("IngestOwned(%s): %v, want ErrOutsideRoots", path, err)
		}
	}
	link := filepath.Join(home, "tmp", "link.glb")
	testenv.Symlink(t, outside, link)
	for _, path := range []string{link, "tmp/link.glb", filepath.Join(home, "tmp")} {
		if _, err := f.IngestOwned(t.Context(), path, "out.glb"); !errors.Is(err, ErrBadPath) {
			t.Errorf("IngestOwned(%s): %v, want ErrBadPath", path, err)
		}
	}
	for _, path := range []string{outside, beside, link} {
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("%s is gone: %v", path, err)
		}
	}
	if got := stored(t, home); !equal(got, []string{filepath.Join("tmp", "link.glb")}) {
		t.Errorf("stored %v, want only the link left in tmp", got)
	}
}

// IngestOwned takes no link under home/tmp for a file: a link to a folder
// (a junction on Windows, a symlink elsewhere) and a symlink to a file
// (which Windows makes only in Developer Mode) are bad paths, left as they
// are with what they lead to.
func TestIngestOwnedRefusesAJunctionOrLink(t *testing.T) {
	f, home := openTest(t)
	target := t.TempDir()
	keep := write(t, filepath.Join(target, "keep.glb"), []byte("theirs"))
	folder := filepath.Join(home, "tmp", "folder")
	if err := links.Dir(target, folder); err != nil {
		t.Fatal(err)
	}
	paths := []string{folder}
	file := filepath.Join(home, "tmp", "file.glb")
	switch err := os.Symlink(keep, file); {
	case err == nil:
		paths = append(paths, file)
	case runtime.GOOS == "windows":
		t.Logf("no symlink to a file here: %v", err)
	default:
		t.Fatal(err)
	}
	for _, path := range paths {
		if _, err := f.IngestOwned(t.Context(), path, "out.glb"); !errors.Is(err, ErrBadPath) {
			t.Errorf("IngestOwned(%s): %v, want ErrBadPath", path, err)
		}
		if info, err := os.Lstat(path); err != nil || !links.Is(info) {
			t.Errorf("%s after the ingest: %v, want the link as it was", path, err)
		}
	}
	if got, err := os.ReadFile(keep); err != nil || string(got) != "theirs" {
		t.Errorf("the file the links lead to reads %q, %v", got, err)
	}
	if info, err := os.Stat(keep); err != nil || info.Mode().Perm()&0o200 == 0 {
		t.Errorf("the file the links lead to: %v, %v, want it writable as it was", info, err)
	}
	var want []string
	for _, path := range paths {
		rel, _ := filepath.Rel(home, path)
		want = append(want, rel)
	}
	slices.Sort(want)
	if got := stored(t, home); !equal(got, want) {
		t.Errorf("stored %v, want only the links left in tmp, %v", got, want)
	}
}

// A read-only file under home/tmp is stored as a writable one is: moved
// when it has one name, copied when it has another, which keeps its mode.
// Windows opens no read-only file for writing, which the move's Sync needs.
func TestIngestOwnedTakesReadOnlyFiles(t *testing.T) {
	f, home := openTest(t)
	dir := filepath.Join(home, "tmp", "build-x")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ours := filepath.Join(dir, "ours.js")
	if err := os.WriteFile(ours, []byte("ours"), 0o444); err != nil {
		t.Fatal(err)
	}
	before := statNow(t, ours)
	b, err := f.IngestOwned(t.Context(), ours, "ours.js")
	if err != nil || b.Hash != hashOf([]byte("ours")) {
		t.Fatalf("IngestOwned(a read-only file) = %+v, %v", b, err)
	}
	if after, err := os.Stat(f.Path(b.Hash)); err != nil || !os.SameFile(before, after) || after.Mode().Perm() != 0o444 {
		t.Errorf("the stored blob: %v, %v, want the read-only file itself", after, err)
	}

	theirs := filepath.Join(t.TempDir(), "theirs.js")
	if err := os.WriteFile(theirs, []byte("theirs"), 0o444); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(dir, "theirs.js")
	if err := os.Link(theirs, linked); err != nil {
		t.Skipf("no hard link from %s to %s: %v", theirs, linked, err)
	}
	b, err = f.IngestOwned(t.Context(), linked, "theirs.js")
	if err != nil || b.Hash != hashOf([]byte("theirs")) {
		t.Fatalf("IngestOwned(a read-only file with another name) = %+v, %v", b, err)
	}
	info, err := os.Stat(theirs)
	if err != nil || info.Mode().Perm() != 0o444 {
		t.Errorf("their file after the ingest: %v, %v, want 0444", info, err)
	}
	if stored, err := os.Stat(f.Path(b.Hash)); err != nil || os.SameFile(info, stored) {
		t.Errorf("the stored blob: %v, %v, want a copy", stored, err)
	}
	if _, err := os.Lstat(linked); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the name under tmp is still there: %v", err)
	}
}

// A path longer than Windows' MAX_PATH of 260 is stored and counted as a
// short one is.
func TestIngestOwnedTakesALongPath(t *testing.T) {
	f, home := openTest(t)
	dir := filepath.Join(home, "tmp", strings.Repeat("a", 100), strings.Repeat("b", 100), strings.Repeat("c", 100))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	out := write(t, filepath.Join(dir, "out.json"), []byte(`{"long":1}`))
	if n, err := Links(out); err != nil || n != 1 {
		t.Errorf("Links(a long path) = %d, %v, want 1", n, err)
	}
	if b, err := f.IngestOwned(t.Context(), out, "out.json"); err != nil || b.Hash != hashOf([]byte(`{"long":1}`)) {
		t.Errorf("IngestOwned(a long path) = %+v, %v", b, err)
	}
	if _, err := os.Stat(out); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the file at the long path is still there: %v", err)
	}
}

// Links counts the names a file has: one, then two once it is hard-linked,
// by either name.
func TestLinksCountsNames(t *testing.T) {
	dir := t.TempDir()
	a := write(t, filepath.Join(dir, "a"), []byte("x"))
	if n, err := Links(a); err != nil || n != 1 {
		t.Errorf("Links(a) = %d, %v, want 1", n, err)
	}
	b := filepath.Join(dir, "b")
	if err := os.Link(a, b); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{a, b} {
		if n, err := Links(path); err != nil || n != 2 {
			t.Errorf("Links(%s) = %d, %v, want 2", path, n, err)
		}
	}
	if _, err := Links(filepath.Join(dir, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Links(missing): %v, want fs.ErrNotExist", err)
	}
}

// A sweep holds the store alone (Exclusive) once nothing holds it: it
// waits for holders, while new ones go on; and while it holds the store, a
// holder waits for it.
func TestExclusiveWaitsForHolders(t *testing.T) {
	f, _ := openTest(t)
	first := f.Hold()
	swept := make(chan func())
	go func() { swept <- f.Exclusive() }()
	select {
	case <-swept:
		t.Fatal("the sweep held the store while it was held")
	case <-time.After(100 * time.Millisecond):
	}
	held := make(chan func())
	go func() { held <- f.Hold() }()
	var second func()
	select {
	case second = <-held:
	case <-time.After(time.Second):
		t.Fatal("a holder waited for a sweep that waits")
	}
	first()
	second()
	release := <-swept
	go func() { held <- f.Hold() }()
	select {
	case <-held:
		t.Fatal("a holder held the store while a sweep held it")
	case <-time.After(100 * time.Millisecond):
	}
	release()
	(<-held)()
}

// Walk lists the store's blob files with their sizes, and nothing else
// under blobs/; Verify tells whether a blob still has its hash; Remove
// removes one, and one that is gone is no error.
func TestWalkVerifyRemove(t *testing.T) {
	f, home := openTest(t)
	ctx := t.Context()
	var blobs []Blob
	for _, data := range []string{"one", "three"} {
		b, err := f.IngestReader(ctx, strings.NewReader(data), "", 10)
		if err != nil {
			t.Fatal(err)
		}
		blobs = append(blobs, b)
	}
	write(t, filepath.Join(home, "blobs", "sha256", "stray.txt"), []byte("not a blob"))
	var walked []string
	err := f.Walk(func(hash string, info fs.FileInfo) error {
		walked = append(walked, fmt.Sprintf("%s %d", hash, info.Size()))
		return nil
	})
	slices.Sort(walked)
	want := []string{fmt.Sprintf("%s 3", blobs[0].Hash), fmt.Sprintf("%s 5", blobs[1].Hash)}
	slices.Sort(want)
	if err != nil || !slices.Equal(walked, want) {
		t.Errorf("walked %q, %v; want %q", walked, err, want)
	}

	if ok, err := f.Verify(ctx, blobs[0].Hash); !ok || err != nil {
		t.Errorf("a sound blob: %v, %v", ok, err)
	}
	path := f.Path(blobs[0].Hash)
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	write(t, path, []byte("onf"))
	if ok, err := f.Verify(ctx, blobs[0].Hash); ok || err != nil {
		t.Errorf("a blob with a byte changed: %v, %v; want it unsound", ok, err)
	}
	for range 2 {
		if err := f.Remove(blobs[0].Hash); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.Verify(ctx, blobs[0].Hash); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a removed blob: %v, want fs.ErrNotExist", err)
	}
}

// An agent that may rename the folder that holds an allowed folder swaps that
// folder with a link to Spiffa's home, again and again, while it asks for its
// database by the allowed folder's name: the checks by name pass at one moment
// and the open follows the link at the next. What was opened is looked at where
// the system says it is, so the home's database never comes out; the allowed
// folder's own file does.
func TestASwappedRootNeverGivesOutTheHome(t *testing.T) {
	f, home := openTest(t)
	write(t, filepath.Join(home, "spiffa.db"), []byte("the owner's database"))
	parent := t.TempDir() // the agent's
	root := filepath.Join(parent, "root")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "spiffa.db"), []byte("the agent's own"))
	aside, link := filepath.Join(parent, "aside"), filepath.Join(parent, "link")
	if err := links.Dir(home, link); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	swapped := make(chan error, 1)
	go func() {
		// each step once the one before it was done; Windows renames no folder
		// that is open, which then is tried again
		steps := [][2]string{{root, aside}, {link, root}, {root, link}, {aside, root}}
		for n := 0; ; {
			select {
			case <-stop:
				swapped <- nil
				return
			default:
			}
			err := os.Rename(steps[n%4][0], steps[n%4][1])
			switch {
			case err == nil:
				n++
			case !rename.InUse(err) && !errors.Is(err, fs.ErrPermission):
				swapped <- err
				return
			}
		}
	}()
	path := filepath.Join(root, "spiffa.db")
	own := 0
	for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
		file, err := f.OpenInRoots(path, []string{root})
		if err != nil {
			continue
		}
		data, _ := io.ReadAll(file)
		file.Close()
		switch string(data) {
		case "the owner's database":
			t.Fatal("the home's database came out through the swapped folder")
		case "the agent's own":
			own++
		}
	}
	close(stop)
	if err := <-swapped; err != nil {
		t.Fatalf("swapping: %v", err)
	}
	// once the folders are as they were, the allowed folder's own file comes
	// out, as it did meanwhile where the system let the swap pause
	if _, err := os.Lstat(aside); err == nil {
		if _, err := os.Lstat(root); err == nil {
			if err := os.Rename(root, link); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Rename(aside, root); err != nil {
			t.Fatal(err)
		}
	}
	file, err := f.OpenInRoots(path, []string{root})
	if err != nil {
		t.Fatalf("the allowed folder's own file after the swaps (%d came out during them): %v", own, err)
	}
	data, _ := io.ReadAll(file)
	file.Close()
	if string(data) != "the agent's own" {
		t.Errorf("the allowed folder's own file after the swaps: %q", data)
	}
}
