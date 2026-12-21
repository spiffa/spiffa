package testenv

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"github.com/spiffa/spiffa/internal/links"
)

// Symlink makes link a symbolic link to target. Windows lets only an
// administrator, or a user in Developer Mode, make one: without that right
// the test is skipped there. A link to a folder needs no right as a junction
// (links.Dir), so a test of one of those makes it that way.
func Symlink(t testing.TB, target, link string) {
	t.Helper()
	const privilegeNotHeld = syscall.Errno(1314)
	err := os.Symlink(target, link)
	if runtime.GOOS == "windows" && errors.Is(err, privilegeNotHeld) {
		t.Skip("windows: this user may not make symbolic links (Developer Mode is off)")
	}
	if err != nil {
		t.Fatal(err)
	}
}

// TempDir is t.TempDir by the name that the system itself has for it, for a
// test that compares it with what the system or a program answers: a Mac's
// folder for temporary files is behind a link.
func TempDir(t testing.TB) string {
	t.Helper()
	dir, err := links.Resolve(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// SystemFile is a file of the system's that every user may read and that is
// in no test's folder, for a test of a path outside the folders Spiffa may
// read.
func SystemFile() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(os.Getenv("SystemRoot"), "win.ini")
	}
	return "/etc/hosts"
}

// Abs is path, written from the root with slashes, as an absolute path of
// this system's: on Windows, on the drive of the temp folder.
func Abs(path string) string {
	return filepath.FromSlash(filepath.VolumeName(os.TempDir()) + path)
}

// SetHome makes dir the user's home folder (os.UserHomeDir) for the test.
func SetHome(t testing.TB, dir string) {
	t.Helper()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir) // Windows'
}
