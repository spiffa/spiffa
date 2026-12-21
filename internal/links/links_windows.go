package links

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// dir makes link a junction to target: an empty folder, then its reparse
// point (a mount point, which go-winio encodes), set through a handle that
// opens the folder itself. Never through cmd's mklink, whose quoting cannot
// carry every folder name. A folder that could not become a junction is
// removed.
func dir(target, link string) error {
	fail := func(err error) error { return &os.LinkError{Op: "junction", Old: target, New: link, Err: err} }
	if !filepath.IsAbs(target) {
		return fail(errors.New("a junction leads to an absolute path"))
	}
	data := winio.EncodeReparsePoint(&winio.ReparsePoint{Target: filepath.Clean(target), IsMountPoint: true})
	if err := os.Mkdir(link, 0o700); err != nil {
		return err
	}
	// os.OpenFile carries the file flags and takes long paths
	f, err := os.OpenFile(link, os.O_WRONLY|windows.O_FILE_FLAG_OPEN_REPARSE_POINT|windows.O_FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err == nil {
		var n uint32
		err = windows.DeviceIoControl(windows.Handle(f.Fd()), windows.FSCTL_SET_REPARSE_POINT,
			&data[0], uint32(len(data)), nil, 0, &n, nil)
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		return fail(errors.Join(err, os.Remove(link)))
	}
	return nil
}

// resolve asks Windows for the name of what it opens at path, which is
// where every link in path leads. Opening it with no access asked for needs
// no right to read it, and works while another program has it open.
func resolve(path string) (string, error) {
	fail := func(err error) (string, error) { return "", &fs.PathError{Op: "resolve", Path: path, Err: err} }
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	at, err := windows.UTF16PtrFromString(abs)
	if err != nil {
		return fail(err)
	}
	const shared = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	h, err := windows.CreateFile(at, 0, shared, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return fail(err)
	}
	defer windows.CloseHandle(h)
	return finalName(h, path)
}

// opened asks Windows for the name of the file it opened, as resolve does.
func opened(f *os.File) (string, error) {
	return finalName(windows.Handle(f.Fd()), f.Name())
}

// finalName is the name of what the handle h, opened at path, is.
func finalName(h windows.Handle, path string) (string, error) {
	fail := func(err error) (string, error) { return "", &fs.PathError{Op: "resolve", Path: path, Err: err} }
	name := make([]uint16, windows.MAX_PATH)
	for {
		const longWithDrive = 0 // FILE_NAME_NORMALIZED | VOLUME_NAME_DOS
		n, err := windows.GetFinalPathNameByHandle(h, &name[0], uint32(len(name)), longWithDrive)
		if err != nil {
			return fail(err)
		}
		if int(n) < len(name) {
			break
		}
		name = make([]uint16, n) // the length it needs, its end included
	}
	resolved := windows.UTF16ToString(name)
	if share, ok := strings.CutPrefix(resolved, `\\?\UNC\`); ok {
		return `\\` + share, nil
	}
	return strings.TrimPrefix(resolved, `\\?\`), nil
}

// isJunction is info of a junction, or another reparse point that names
// another place: Go gives it ModeIrregular and no ModeDir, while Windows
// still calls it a folder.
func isJunction(info fs.FileInfo) bool {
	if info.Mode()&fs.ModeIrregular == 0 || info.IsDir() {
		return false
	}
	attrs, ok := info.Sys().(*syscall.Win32FileAttributeData)
	const folderReparse = windows.FILE_ATTRIBUTE_DIRECTORY | windows.FILE_ATTRIBUTE_REPARSE_POINT
	return ok && attrs.FileAttributes&folderReparse == folderReparse
}
