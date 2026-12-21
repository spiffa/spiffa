package files

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// storeZip stores a zip of entries, each stored as it is but those named
// in deflated, and returns its blob.
func storeZip(t *testing.T, f *Files, entries map[string][]byte, deflated ...string) Blob {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range entries {
		method := zip.Store
		for _, d := range deflated {
			if d == name {
				method = zip.Deflate
			}
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := f.IngestReader(t.Context(), bytes.NewReader(buf.Bytes()), "tiles.zip", int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// An entry of a zip blob is served by itself: a stored one with Range and
// conditional requests, a deflated one whole; its ETag names the blob and
// the entry, and it may be cached for a year. An entry the zip lacks, or a
// path that is not a clean one, is an fs.ErrNotExist before anything is
// written.
func TestZipEntryRangeAndETag(t *testing.T) {
	f, _ := openTest(t)
	tile := bytes.Repeat([]byte("0123456789abcdef"), 64)
	dzi := []byte(`<?xml version="1.0"?><Image TileSize="510" Overlap="1" Format="webp"/>`)
	b := storeZip(t, f, map[string][]byte{"image_files/12/0_0.webp": tile, "image.dzi": dzi}, "image.dzi")
	serve := func(entry string, header http.Header) (*httptest.ResponseRecorder, error) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/tiles/"+b.Hash+"/"+entry, nil)
		for k, v := range header {
			r.Header[k] = v
		}
		w := httptest.NewRecorder()
		return w, f.ServeZipEntry(w, r, b.Hash, entry)
	}

	w, err := serve("image_files/12/0_0.webp", http.Header{"Range": {"bytes=0-99"}})
	if err != nil {
		t.Fatal(err)
	}
	etag := `"` + b.Hash + `/image_files/12/0_0.webp"`
	if w.Code != http.StatusPartialContent || !bytes.Equal(w.Body.Bytes(), tile[:100]) {
		t.Errorf("bytes 0-99: %d, %q; want 206 with the entry's first 100 bytes", w.Code, w.Body.Bytes())
	}
	if got := w.Header().Get("ETag"); got != etag {
		t.Errorf("ETag %s, want %s", got, etag)
	}
	if got := w.Header().Get("Cache-Control"); got != "private, max-age=31536000, immutable" {
		t.Errorf("Cache-Control %q", got)
	}
	if got := w.Header().Get("Content-Type"); got != "image/webp" {
		t.Errorf("Content-Type %q, want image/webp", got)
	}
	if w, err = serve("image_files/12/0_0.webp", http.Header{"If-None-Match": {etag}}); err != nil || w.Code != http.StatusNotModified {
		t.Errorf("If-None-Match its ETag: %d, %v; want 304", w.Code, err)
	}
	if w, err = serve("image_files/12/0_0.webp", nil); err != nil || !bytes.Equal(w.Body.Bytes(), tile) {
		t.Errorf("the whole entry: %v, %d bytes; want %d", err, w.Body.Len(), len(tile))
	}

	// a deflated entry comes whole
	if w, err = serve("image.dzi", nil); err != nil || w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), dzi) ||
		w.Header().Get("ETag") != `"`+b.Hash+`/image.dzi"` {
		t.Errorf("the deflated image.dzi: %d %q %v, %v", w.Code, w.Body.String(), w.Header(), err)
	}

	for _, entry := range []string{"../x", "image_files/../image.dzi", "/image.dzi", "image_files/12/9_9.webp", ""} {
		w, err := serve(entry, nil)
		if !errors.Is(err, fs.ErrNotExist) || w.Body.Len() != 0 || len(w.Header()) != 0 {
			t.Errorf("%q: %v, %d %q; want fs.ErrNotExist, nothing written", entry, err, w.Code, w.Body.String())
		}
	}
	if _, err := serve(strings.Repeat("0", 64), nil); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing entry: %v", err)
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	if err := f.ServeZipEntry(httptest.NewRecorder(), r, strings.Repeat("0", 64), "image.dzi"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a blob that is not stored: %v, want fs.ErrNotExist", err)
	}
}

// A blob is removed at once while it is read: a request has it open, or the
// cache of open zips does. Whoever has it open reads on.
func TestRemoveABlobInUse(t *testing.T) {
	f, _ := openTest(t)
	tile := bytes.Repeat([]byte("tile"), 64)
	b := storeZip(t, f, map[string][]byte{"0_0.webp": tile})
	if err := f.ServeZipEntry(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), b.Hash, "0_0.webp"); err != nil {
		t.Fatal(err)
	}
	reading, err := f.Open(b.Hash)
	if err != nil {
		t.Fatal(err)
	}
	defer reading.Close()
	if err := f.Remove(b.Hash); err != nil {
		t.Fatalf("removing a blob in use: %v", err)
	}
	if again, err := f.Open(b.Hash); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the blob once removed: %v, want fs.ErrNotExist", err)
		if err == nil {
			again.Close()
		}
	}
	if data, err := io.ReadAll(reading); err != nil || int64(len(data)) != b.Size {
		t.Errorf("who had it open reads %d bytes, %v; want all %d", len(data), err, b.Size)
	}
}

// More zips than are kept open are served side by side, again and again:
// one that leaves the cache while a request reads it is closed only once
// the request is done.
func TestZipEntriesOfMoreZipsThanKeptOpen(t *testing.T) {
	f, _ := openTest(t)
	var blobs []Blob
	for i := range openZips + 3 {
		blobs = append(blobs, storeZip(t, f, map[string][]byte{"image.dzi": []byte(strings.Repeat("x", i+1))}))
	}
	var wg sync.WaitGroup
	for round := range 3 {
		for i, b := range blobs {
			wg.Go(func() {
				w := httptest.NewRecorder()
				err := f.ServeZipEntry(w, httptest.NewRequest(http.MethodGet, "/", nil), b.Hash, "image.dzi")
				if err != nil || w.Body.String() != strings.Repeat("x", i+1) {
					t.Errorf("round %d, zip %d: %v, %q", round, i, err, w.Body.String())
				}
			})
		}
	}
	wg.Wait()
}
