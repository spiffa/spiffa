package files

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
)

// Walk calls fn with each blob file of the store, its hash and its file's
// info: its size, and when it was last changed (a dedupe hit touches it,
// place). A file whose name is no hash, or that is not where its hash puts
// it, is not the store's, and is left out; so is one removed meanwhile.
func (f *Files) Walk(fn func(hash string, info fs.FileInfo) error) error {
	return filepath.WalkDir(f.blobs, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || !ValidHash(d.Name()) || path != f.Path(d.Name()) {
			return err
		}
		info, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		return fn(d.Name(), info)
	})
}

// Remove removes the file of the blob hash, for a sweep that holds the
// store alone (Exclusive). One that is not there is no error.
func (f *Files) Remove(hash string) error {
	if !ValidHash(hash) {
		return fmt.Errorf("no blob %q: %w", hash, fs.ErrNotExist)
	}
	if err := removeFile(f.Path(hash)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing blob %s: %w", hash, err)
	}
	return nil
}

// Verify reads the blob of hash and tells whether its bytes still have that
// hash, as a scrub checks it. A blob that is not stored is an
// fs.ErrNotExist.
func (f *Files) Verify(ctx context.Context, hash string) (bool, error) {
	file, err := f.Open(hash)
	if err != nil {
		return false, err
	}
	defer file.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, ctxReader{ctx, file}); err != nil {
		return false, fmt.Errorf("reading blob %s: %w", hash, err)
	}
	return hex.EncodeToString(sum.Sum(nil)) == hash, nil
}
