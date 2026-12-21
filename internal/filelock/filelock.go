// Package filelock locks files against other processes the same way on every
// OS, through github.com/gofrs/flock: flock on Unix, LockFileEx on Windows.
// Windows cannot lock a folder, so a folder's lock is a file in it.
package filelock

import (
	"context"
	"fmt"
	"time"

	"github.com/gofrs/flock"
)

// retry is how often Lock tries again while another holds the lock.
const retry = 10 * time.Millisecond

// Lock locks the file at path against other processes, and against other
// Locks of this one, until unlock is called; a second call of unlock does
// nothing. The file is made, readable by this user only, when it is
// missing; its folder must be there. Lock tries once before it looks at
// ctx, so an ended context tries exactly once, then every 10 ms until ctx
// ends, and then returns ctx.Err().
func Lock(ctx context.Context, path string) (unlock func(), err error) {
	l := flock.New(path) // os.O_CREATE|os.O_RDONLY, 0o600
	locked, err := l.TryLock()
	if err == nil && !locked {
		locked, err = l.TryLockContext(ctx, retry)
	}
	switch {
	case err != nil && err == ctx.Err():
		return nil, err
	case err != nil:
		return nil, fmt.Errorf("locking %s: %w", path, err)
	case !locked:
		// TryLockContext says false only with ctx's error
		return nil, fmt.Errorf("locking %s: not taken", path)
	}
	// Unlock also closes the file, and does nothing once it has
	return func() { _ = l.Unlock() }, nil
}
