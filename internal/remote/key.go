package remote

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

// OpenKey tells whether everybody on this machine can read the key file at
// path: by its own bits, and those of each folder on the way to it. Who has the
// key can stand in for Spiffa before the owner's devices. On Windows, where a
// file's bits say nothing of who may read it, it is false.
func OpenKey(path string) bool {
	if runtime.GOOS == "windows" {
		return false
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	everybody := func(path string, may fs.FileMode) bool {
		info, err := os.Stat(path)
		return err == nil && info.Mode().Perm()&may != 0
	}
	if !everybody(real, 0o004) {
		return false
	}
	for dir := filepath.Dir(real); ; dir = filepath.Dir(dir) {
		if !everybody(dir, 0o001) {
			return false
		}
		if dir == filepath.Dir(dir) {
			return true
		}
	}
}
