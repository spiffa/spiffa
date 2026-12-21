package files

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tus/lockfile"
)

// UploadsDir is a home's folder of partial uploads: tus keeps an upload
// <id> there as <id> (the bytes so far) and <id>.info (its record), with
// <id>.lock while a request writes it and <id>.stop when another request
// asks that one to stop (tusd's filestore and filelocker).
func UploadsDir(home string) string {
	return filepath.Join(TmpDir(home), "uploads")
}

// uploadSuffixes are the suffixes of an upload's files after its id.
var uploadSuffixes = []string{".info", ".lock", ".stop"}

// uploadID is the id of the upload whose file is called name, and whether
// name is an upload's file at all: tus's ids have no dot.
func uploadID(name string) (string, bool) {
	for _, suffix := range uploadSuffixes {
		if id, ok := strings.CutSuffix(name, suffix); ok {
			name = id
			break
		}
	}
	return name, name != "" && !strings.Contains(name, ".")
}

// SweepUploads removes the partial uploads nothing has changed for age
// before now, for a collection that holds the store alone (Exclusive),
// and tells how many it removed; a dry run only counts them. An upload is
// stale when the newest of its files is, and it goes with all of them,
// whichever it has: a record without its bytes, as a server killed after
// storing the file leaves it, or a lock or stop file alone. One whose lock
// a live process holds, this server's request writing it included, is
// kept: the sweep takes the lock without waiting and never asks a holder
// to stop. A lock a dead process left is taken over.
func (f *Files) SweepUploads(ctx context.Context, now time.Time, age time.Duration, dryRun bool) (int, error) {
	// a lock file is named by its absolute path
	dir, err := filepath.Abs(f.uploads)
	if err != nil {
		return 0, err
	}
	list, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("listing the partial uploads: %w", err)
	}
	newest := map[string]time.Time{}
	for _, e := range list {
		id, ok := uploadID(e.Name())
		if !ok || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if info.ModTime().After(newest[id]) {
			newest[id] = info.ModTime()
		}
	}
	cutoff := now.Add(-age)
	removed := 0
	for _, id := range slices.Sorted(maps.Keys(newest)) {
		if err := ctx.Err(); err != nil {
			return removed, err
		}
		if !newest[id].Before(cutoff) {
			continue
		}
		swept, err := sweepUpload(filepath.Join(dir, id), dryRun)
		if err != nil {
			return removed, fmt.Errorf("removing the partial upload %s: %w", id, err)
		}
		if swept {
			removed++
		}
	}
	return removed, nil
}

// sweepUpload removes the files of the upload at path (its bytes' path)
// if it can take the upload's lock at once, and tells whether it did; a
// dry run only tells whether the lock is free.
func sweepUpload(path string, dryRun bool) (bool, error) {
	lock := lockfile.Lockfile(path + ".lock")
	if dryRun {
		_, err := lock.GetOwner()
		return err != nil, nil
	}
	err := lock.TryLock()
	// a live holder, or a lock changing hands as we look
	if errors.Is(err, lockfile.ErrBusy) || errors.Is(err, lockfile.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var errs []error
	for _, file := range []string{path, path + ".info", path + ".stop"} {
		if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	errs = append(errs, lock.Unlock())
	if err := errors.Join(errs...); err != nil {
		return false, err
	}
	return true, nil
}
