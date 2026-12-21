// Package links makes and reads the links to folders Spiffa makes, such as
// a build's node_modules leading to the user's own, on every OS: symlinks
// on Unix; junctions on Windows, which need neither administrator rights nor
// Developer Mode, as a symlink there does.
package links

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// Dir makes link a link to the folder target: a symlink on Unix, whose
// target may be relative to link's folder; a junction on Windows, whose
// target must be an absolute path on a local disk. Neither is checked to
// lead anywhere.
func Dir(target, link string) error {
	return dir(target, link)
}

// Is tells whether info, as os.Lstat or a folder's listing gives it, is a
// link: a symlink, or on Windows a junction, which Go reports as an
// irregular file and never as a folder, so that a walk does not go through
// it either.
func Is(info fs.FileInfo) bool {
	return info.Mode()&fs.ModeSymlink != 0 || isJunction(info)
}

// Resolve is where path leads once every link in it is followed, by the
// names the system itself has for it. On Windows those are the long names
// with the case they were given, and junctions are followed, the mount points
// of other disks and the drives subst makes too, as git names a folder:
// filepath.EvalSymlinks leaves a junction as it is, so a check of where a
// path is cannot rest on it. A path to nothing is an fs.ErrNotExist.
func Resolve(path string) (string, error) {
	return resolve(path)
}

// Opened is the name the system has for the file f is open on, whatever path
// it was opened by: a link on that path changed since does not change it.
func Opened(f *os.File) (string, error) {
	return opened(f)
}

// Same tells whether two paths name one file or folder, also where one leads
// there through a link. Two to what is not there are one when they name the
// same in one folder: so a folder that was moved away still has its name by
// either way to it.
func Same(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if a == b {
		return true
	}
	one, errA := os.Stat(a)
	other, errB := os.Stat(b)
	if errA == nil && errB == nil {
		return os.SameFile(one, other)
	}
	return errors.Is(errA, fs.ErrNotExist) && errors.Is(errB, fs.ErrNotExist) &&
		filepath.Base(a) == filepath.Base(b) && Same(filepath.Dir(a), filepath.Dir(b))
}

// Holds tells whether path is dir or in it: by their names (Inside), or by
// where both lead (Holder).
func Holds(dir, path string) bool {
	if Inside(dir, path) {
		return true
	}
	holder, _, err := Holder(path, dir)
	return err == nil && holder != ""
}

// Holder is the first of dirs that has what path leads to once every link is
// followed, and that one's path from there, "." for the folder itself; "" when
// none has it, as when a link in one of them leads out. The folders on the way
// are compared as files, not by their names: a folder has more than one where
// a link leads to it, and where the file system takes a name in another case,
// or with its accents written another way, for the same. An error is of a path
// that leads nowhere. It looks at path, so one on the network (OnNetwork) that
// came from anyone but the user is judged by its name before.
func Holder(path string, dirs ...string) (dir, rel string, err error) {
	if path == "" {
		return "", "", fs.ErrNotExist
	}
	if path, err = filepath.Abs(path); err != nil {
		return "", "", err
	}
	if path, err = Resolve(path); err != nil {
		return "", "", err
	}
	// what path is in, from itself up
	var way []fs.FileInfo
	var rels []string
	for at, rel := path, "."; ; {
		if info, err := os.Stat(at); err == nil {
			way, rels = append(way, info), append(rels, rel)
		}
		parent := filepath.Dir(at)
		if parent == at {
			break
		}
		at, rel = parent, filepath.Join(filepath.Base(at), rel)
	}
	for _, dir := range dirs {
		is, err := os.Stat(dir)
		if err != nil {
			continue // it is not there, and has nothing
		}
		if i := slices.IndexFunc(way, func(on fs.FileInfo) bool { return os.SameFile(is, on) }); i >= 0 {
			return dir, rels[i], nil
		}
	}
	return "", "", nil
}

// Target is where the link at path leads, as the link says it: for a
// junction an absolute path.
func Target(path string) (string, error) {
	return os.Readlink(path)
}
