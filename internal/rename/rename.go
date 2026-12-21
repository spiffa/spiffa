// Package rename renames files and folders that another program may have
// open for a moment.
package rename

import "time"

// Path is os.Rename, tried again for at most wait while Windows says that
// old, new or a file in them is in use (InUse), 10 ms after the first try
// and twice as long after each: Windows replaces no file that is open, and
// renames no folder while any file in it is, even one opened with
// FILE_SHARE_DELETE; and the virus scanner and the search indexer open files
// just written for a moment. Unix systems rename whatever is open, so there
// is nothing to wait out there.
func Path(old, new string, wait time.Duration) error {
	return path(old, new, wait)
}

// Exchange swaps the files or folders a and b in one step, so that each has
// the other's name at once: renameat2's RENAME_EXCHANGE on Linux,
// renamex_np's RENAME_SWAP on macOS. A b that is not there is an error that
// errors.Is(fs.ErrNotExist). Where the system has no such step the error
// errors.Is(errors.ErrUnsupported); a file system that lacks it, such as
// Windows' drives in WSL, says EINVAL.
func Exchange(a, b string) error {
	return exchange(a, b)
}

// InUse tells whether err is Windows saying a file is in use; false on any
// other system.
func InUse(err error) bool {
	return inUse(err)
}
