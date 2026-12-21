//go:build unix

package files

import (
	"os"
	"syscall"
)

// openOwned opens path, a file Spiffa wrote under home/tmp, for IngestOwned
// to read, make read-only, sync and rename into the store. O_NOFOLLOW
// refuses a symlink, which a rename would store as a link; O_NONBLOCK keeps
// the open of a FIFO from waiting for a writer, so IngestOwned can find it
// is no file.
func openOwned(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

// openBlob opens the blob at path for reading; it may be removed meanwhile.
func openBlob(path string) (*os.File, error) { return os.Open(path) }

// removeOwned removes path, the name file was opened by; the file's other
// names keep it as it was.
func removeOwned(_ *os.File, path string) error {
	return os.Remove(path)
}

// removeFile removes the name path of a read-only file.
func removeFile(path string) error { return os.Remove(path) }

// syncDir fsyncs a directory, which makes the names in it durable.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
