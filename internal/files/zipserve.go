package files

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"sync"
	"time"

	"github.com/hashicorp/golang-lru/v2/simplelru"
)

// openZips is how many zip blobs ServeZipEntry keeps open (Files.zips), by
// their files' paths, so that each tile is not a fresh read of the zip's
// directory: a viewer reads the tiles of a picture or two at a time.
const openZips = 8

// ServeZipEntry answers a request for the entry named entry of the zip
// blob hash, such as a tile of a picture's zoom tiles: a stored entry is
// served from its place in the blob with http.ServeContent, so Range and
// conditional requests work; a compressed one is served whole. An entry
// never changes, so "<hash>/<entry>" is its ETag and it may be cached for a
// year; its Content-Type is its name's (MIMEFor), else ServeContent's. A
// blob that is not stored, an entry the zip lacks, or a name that is not a
// clean relative path is an fs.ErrNotExist, returned before anything is
// written, so the caller answers it; so is a blob that is no zip, as
// another error.
func (f *Files) ServeZipEntry(w http.ResponseWriter, r *http.Request, hash, entry string) error {
	if !fs.ValidPath(entry) || path.Clean(entry) != entry || entry == "." {
		return fmt.Errorf("no entry %q in zip %s: %w", entry, hash, fs.ErrNotExist)
	}
	if !ValidHash(hash) {
		return fmt.Errorf("no blob %q: %w", hash, fs.ErrNotExist)
	}
	z, err := f.zips.acquire(f.Path(hash))
	if err != nil {
		return fmt.Errorf("zip %s: %w", hash, err)
	}
	defer f.zips.release(z)
	e, ok := z.entries[entry]
	if !ok {
		return fmt.Errorf("no entry %s in zip %s: %w", entry, hash, fs.ErrNotExist)
	}
	content, err := z.content(e)
	if err != nil {
		return fmt.Errorf("entry %s of zip %s: %w", entry, hash, err)
	}
	h := w.Header()
	h.Set("ETag", `"`+hash+"/"+entry+`"`)
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	h.Add("Content-Security-Policy", "sandbox")
	if t := MIMEFor(entry); t != "" {
		h.Set("Content-Type", t)
	}
	http.ServeContent(w, r, path.Base(entry), time.Time{}, content)
	return nil
}

// openZip is an open zip blob, its entries by name; users counts the
// requests reading it, and it is closed once it has left the cache and
// none does.
type openZip struct {
	file    *os.File
	entries map[string]*zip.File
	users   int
	evicted bool
}

// content is a reader of entry e's bytes: its place in the blob when it is
// stored as it is, else its bytes read whole.
func (z *openZip) content(e *zip.File) (io.ReadSeeker, error) {
	if e.Method == zip.Store {
		offset, err := e.DataOffset()
		if err != nil {
			return nil, err
		}
		return io.NewSectionReader(z.file, offset, int64(e.UncompressedSize64)), nil
	}
	rc, err := e.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	return bytes.NewReader(data), err
}

// zipCache keeps the most recently read zips open (openZip).
type zipCache struct {
	mu   sync.Mutex
	open *simplelru.LRU[string, *openZip]
}

func newZipCache(size int) *zipCache {
	c := &zipCache{}
	// evicted with mu held: a zip nobody reads is closed at once
	c.open, _ = simplelru.NewLRU(size, func(_ string, z *openZip) {
		z.evicted = true
		if z.users == 0 {
			z.file.Close()
		}
	})
	return c
}

// acquire is the zip at path, opened unless it is open; release lets go of
// it.
func (c *zipCache) acquire(path string) (*openZip, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if z, ok := c.open.Get(path); ok {
		z.users++
		return z, nil
	}
	file, err := openBlob(path)
	if err != nil {
		return nil, err
	}
	z, err := readZip(file)
	if err != nil {
		file.Close()
		return nil, err
	}
	c.open.Add(path, z)
	return z, nil
}

// readZip reads the directory of the zip file, for one user.
func readZip(file *os.File) (*openZip, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	r, err := zip.NewReader(file, info.Size())
	if err != nil {
		return nil, err
	}
	z := &openZip{file: file, entries: make(map[string]*zip.File, len(r.File)), users: 1}
	for _, e := range r.File {
		z.entries[e.Name] = e
	}
	return z, nil
}

// release lets go of z, closing it when it has left the cache and nobody
// else reads it.
func (c *zipCache) release(z *openZip) {
	c.mu.Lock()
	defer c.mu.Unlock()
	z.users--
	if z.evicted && z.users == 0 {
		z.file.Close()
	}
}
