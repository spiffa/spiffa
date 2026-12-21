// Package files is Spiffa's content-addressed file store: every file is kept
// once, named by its SHA-256, under SPIFFA_HOME/blobs/sha256/ab/cd/<hex> (the
// Git LFS layout), read-only and never changed. The database's blobs and
// version_files rows say which version uses which blob.
package files

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

// Files is the file store in a SPIFFA_HOME.
type Files struct {
	home  string
	blobs string // home/blobs/sha256
	// tmp is where ingests write before a blob is complete. It is under home
	// like blobs, so a finished file is moved into blobs by renaming it.
	tmp string
	// uploads is the folder of partial uploads (UploadsDir), which the
	// server makes.
	uploads string
	// lock keeps a sweep from removing a blob between its store and the
	// write that records it (Hold, Exclusive).
	lock sync.RWMutex
	// zips are the zip blobs ServeZipEntry keeps open.
	zips *zipCache
}

// Hold holds the store for a write that stores files and records them, from
// the first file stored until the write that records them commits, and
// returns its release: meanwhile no sweep (Exclusive) removes a blob, such
// as one an ingest found stored already, with no row or a row the sweep
// would delete. Holders do not wait for each other.
func (f *Files) Hold() (release func()) {
	f.lock.RLock()
	return f.lock.RUnlock
}

// exclusiveRetry is how often Exclusive looks whether the store is held.
const exclusiveRetry = 50 * time.Millisecond

// Exclusive waits until nothing holds the store (Hold), then holds it alone
// until release, for a sweep that deletes blobs' rows and removes their
// files. It waits without keeping new holders out, so that a slow ingest,
// such as a big file read from /mnt/c, never holds up the publishes after
// it: the sweep runs at a moment when nothing is being stored.
func (f *Files) Exclusive() (release func()) {
	for !f.lock.TryLock() {
		time.Sleep(exclusiveRetry)
	}
	return f.lock.Unlock
}

// Blob is a stored file: its SHA-256 as 64 lowercase hex digits, its size
// in bytes and its MIME type.
type Blob struct {
	Hash string
	Size int64
	MIME string
}

// TmpDir is a home's tmp folder: the file store's unfinished ingests
// (ingest-*) and the scratch folders of the jobs that make files (derive-*,
// build-*), so that what they write is stored by a rename.
func TmpDir(home string) string {
	return filepath.Join(home, "tmp")
}

// Open creates home/blobs/sha256 and home/tmp when they are missing.
func Open(home string) (*Files, error) {
	f := &Files{home: home, blobs: filepath.Join(home, "blobs", "sha256"), tmp: TmpDir(home), uploads: UploadsDir(home), zips: newZipCache(openZips)}
	for _, dir := range []string{f.blobs, f.tmp} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("creating %s: %w", dir, err)
		}
	}
	return f, nil
}

var hashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ValidHash reports whether hash is a blob's name: a SHA-256 in 64
// lowercase hex digits.
func ValidHash(hash string) bool {
	return hashPattern.MatchString(hash)
}

// Path is where the blob of a valid hash lives, such as for a tool that
// reads it.
func (f *Files) Path(hash string) string {
	return filepath.Join(f.blobs, hash[:2], hash[2:4], hash)
}

// Open opens a blob for reading. A blob that is not stored, or a hash that
// is not one, is an fs.ErrNotExist.
func (f *Files) Open(hash string) (*os.File, error) {
	if !ValidHash(hash) {
		return nil, fmt.Errorf("no blob %q: %w", hash, fs.ErrNotExist)
	}
	file, err := openBlob(f.Path(hash))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no blob %s: %w", hash, fs.ErrNotExist)
	}
	if err != nil {
		return nil, fmt.Errorf("opening blob %s: %w", hash, err)
	}
	return file, nil
}
