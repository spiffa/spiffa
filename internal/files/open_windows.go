package files

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ownedAccess is what IngestOwned does with its file: reads it, makes it
// read-only and syncs it (which needs write access), and removes its name.
const ownedAccess = windows.GENERIC_READ | windows.GENERIC_WRITE | windows.DELETE

// openOwned opens path, a file Spiffa wrote under home/tmp, for IngestOwned
// to read, make read-only, sync and rename into the store while it is open:
// so it shares deleting too, which the rename needs and os.Open does not
// share. It opens a link itself, not where the link leads, and refuses it,
// as a rename would store the link. A folder, a junction among them, does
// not open (no FILE_FLAG_BACKUP_SEMANTICS).
//
// A read-only file does not open for writing. One with no other name,
// Spiffa's own, is made writable first, as IngestOwned makes it read-only
// again; one with another name, which may be someone else's, opens with no
// right to write its bytes, which IngestOwned's copy of it does not need.
func openOwned(path string) (*os.File, error) {
	f, err := openFile(path, ownedAccess)
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return f, err
	}
	r, rerr := openFile(path, windows.GENERIC_READ|windows.FILE_WRITE_ATTRIBUTES|windows.DELETE)
	if rerr != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	switch {
	case windows.GetFileInformationByHandle(windows.Handle(r.Fd()), &info) != nil,
		info.FileAttributes&windows.FILE_ATTRIBUTE_READONLY == 0:
		r.Close()
		return nil, err // denied for another reason than being read-only
	case info.NumberOfLinks > 1:
		return r, nil
	}
	rerr = r.Chmod(0o644)
	r.Close()
	if rerr != nil {
		return nil, err
	}
	return openFile(path, ownedAccess)
}

// openBlob opens the blob at path for reading, sharing its deletion, which
// os.Open does not: a blob is removed at once while a request reads it or the
// zip cache keeps it open, and whoever has it open reads on.
func openBlob(path string) (*os.File, error) {
	h, err := createFile(path, windows.GENERIC_READ, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

// errLink refuses a link where a file is wanted.
var errLink = errors.New("is a link, not a file")

// openFile opens the file at path with access, sharing reading, writing and
// deleting, and refuses a link (a reparse point): it opens the link itself.
func openFile(path string, access uint32) (*os.File, error) {
	h, err := createFile(path, access, windows.FILE_FLAG_OPEN_REPARSE_POINT)
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		windows.CloseHandle(h)
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		windows.CloseHandle(h)
		return nil, &fs.PathError{Op: "open", Path: path, Err: errLink}
	}
	return os.NewFile(uintptr(h), path), nil
}

// createFile opens what is at path, which must be there, with access and
// the file flags given, sharing reading, writing and deleting with every
// other handle.
func createFile(path string, access, flags uint32) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(extended(path))
	if err == nil {
		var h windows.Handle
		const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
		h, err = windows.CreateFile(name, access, share, nil, windows.OPEN_EXISTING, flags, 0)
		if err == nil {
			return h, nil
		}
	}
	return windows.InvalidHandle, &fs.PathError{Op: "open", Path: path, Err: err}
}

// extended is path as os gives a long one to Windows: an absolute path of
// 248 or more bytes in the \\?\ form, which MAX_PATH does not limit.
func extended(path string) string {
	switch {
	case len(path) < 248 || !filepath.IsAbs(path) || strings.HasPrefix(path, `\\?\`):
		return path
	case strings.HasPrefix(path, `\\`):
		return `\\?\UNC\` + filepath.Clean(path)[2:]
	default:
		return `\\?\` + filepath.Clean(path)
	}
}

// removeOwned removes path, the name file was opened by, through file's
// handle, which may delete: a read-only file goes as well, and its other
// names keep it as it was, read-only too (os.Remove would clear the
// attribute, which all its names share). The name goes when file closes,
// or at once where the volume deletes with POSIX semantics. A Windows or a
// volume without this way (before Windows 10 1809, FAT) gets os.Remove.
func removeOwned(file *os.File, path string) error {
	disposition := struct{ Flags uint32 }{windows.FILE_DISPOSITION_DELETE |
		windows.FILE_DISPOSITION_POSIX_SEMANTICS | windows.FILE_DISPOSITION_IGNORE_READONLY_ATTRIBUTE}
	err := windows.SetFileInformationByHandle(windows.Handle(file.Fd()), windows.FileDispositionInfoEx,
		(*byte)(unsafe.Pointer(&disposition)), uint32(unsafe.Sizeof(disposition)))
	if err != nil {
		return os.Remove(path)
	}
	return nil
}

// removeFile removes the name path of a read-only file, as removeOwned does;
// one that cannot be removed, as another program has it open, stays
// read-only (os.Remove would have cleared that before it failed).
func removeFile(path string) error {
	h, err := createFile(path, windows.DELETE, windows.FILE_FLAG_OPEN_REPARSE_POINT)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(h), path)
	defer file.Close()
	return removeOwned(file, path)
}

// syncDir flushes a folder, which makes the names in it durable: Windows
// flushes one only through a handle that may write to it.
func syncDir(dir string) error {
	h, err := createFile(dir, windows.GENERIC_WRITE, windows.FILE_FLAG_BACKUP_SEMANTICS)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if err := windows.FlushFileBuffers(h); err != nil {
		return &fs.PathError{Op: "sync", Path: dir, Err: err}
	}
	return nil
}
