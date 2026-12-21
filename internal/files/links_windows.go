package files

import (
	"io/fs"
	"os"

	"golang.org/x/sys/windows"
)

// Links is the number of names the file at path has, its hard links; a
// symlink or junction at path is followed. The file opens only to read its
// attributes, sharing everything, so no one's use of it is in the way.
func Links(path string) (uint32, error) {
	h, err := createFile(path, windows.FILE_READ_ATTRIBUTES, windows.FILE_FLAG_BACKUP_SEMANTICS)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(h)
	n, err := handleLinks(h)
	if err != nil {
		return 0, &fs.PathError{Op: "stat", Path: path, Err: err}
	}
	return n, nil
}

// linkCount is the number of names the open file f has.
func linkCount(f *os.File) (uint32, error) {
	n, err := handleLinks(windows.Handle(f.Fd()))
	if err != nil {
		return 0, &fs.PathError{Op: "stat", Path: f.Name(), Err: err}
	}
	return n, nil
}

func handleLinks(h windows.Handle) (uint32, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return 0, err
	}
	return info.NumberOfLinks, nil
}
