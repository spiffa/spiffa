// Package skills holds the agents' skill, spiffa, embedded in the binary:
// how an agent publishes to Spiffa, reads the owner's threads and answers
// them. Its one copy on disk is SPIFFA_HOME/skills/spiffa (Dir), which
// connecting an agent writes and every client's skill link names; spiffa
// serve brings that copy up to date when it starts (Refresh).
package skills

import (
	"bytes"
	"embed"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// FS holds the skill's folder, spiffa/: SKILL.md and its references/.
//
//go:embed spiffa
var FS embed.FS

// name is the skill's name, its folder's in FS and on disk.
const name = "spiffa"

// Dir is the skill's copy in a Spiffa home.
func Dir(home string) string {
	return filepath.Join(home, "skills", name)
}

// Write makes dir hold exactly FS's spiffa/ tree, and says whether it
// changed anything. Each file that differs is written at once, to a
// temporary file beside it renamed over it, so a client never reads half a
// file; files and folders FS does not have are removed. It never follows a
// link: a link where a file or folder of the skill goes, dir itself
// included, is replaced, and one the skill does not have is removed,
// leaving what it points at as it was.
func Write(dir string) (changed bool, err error) {
	want := map[string]bool{} // a path in the skill, slash-separated → whether it is a folder
	err = fs.WalkDir(FS, name, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == name {
			return err
		}
		want[p[len(name)+1:]] = d.IsDir()
		return nil
	})
	if err != nil {
		return false, err
	}
	changed, err = realDir(dir)
	if err != nil {
		return changed, err
	}
	// what is there and is not the skill's goes first, so a file of the
	// skill never lands in a linked folder
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		isDir, ok := want[filepath.ToSlash(rel)]
		if ok && d.IsDir() == isDir && (isDir || d.Type().IsRegular()) {
			return nil
		}
		if err := os.RemoveAll(p); err != nil {
			return err
		}
		changed = true
		if d.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
	if err != nil {
		return changed, err
	}
	// then the skill's folders and files, parents first
	err = fs.WalkDir(FS, name, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == name {
			return err
		}
		target := filepath.Join(dir, filepath.FromSlash(p[len(name)+1:]))
		if d.IsDir() {
			if _, err := os.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			changed = true
			return os.Mkdir(target, 0o755)
		}
		data, err := FS.ReadFile(p)
		if err != nil {
			return err
		}
		if old, err := os.ReadFile(target); err == nil && bytes.Equal(old, data) {
			return nil
		}
		changed = true
		return writeFile(target, data)
	})
	return changed, err
}

// realDir makes dir a folder of its own: it makes a missing one, and
// replaces a file or a link there, never touching what a link points at.
func realDir(dir string) (made bool, err error) {
	info, err := os.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return true, os.MkdirAll(dir, 0o755)
	case err != nil:
		return false, err
	case info.IsDir():
		return false, nil
	}
	if err := os.Remove(dir); err != nil {
		return false, err
	}
	return true, os.Mkdir(dir, 0o755)
}

// writeFile writes data to name at once: to a temporary file in its folder,
// renamed over name.
func writeFile(name string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(name), "."+filepath.Base(name)+"-*")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(f.Name(), 0o644)
	}
	if err == nil {
		err = os.Rename(f.Name(), name)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// Refresh brings the skill's copy in home up to date, only when there is
// one: connecting an agent makes it.
func Refresh(home string) error {
	if _, err := os.Lstat(Dir(home)); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	_, err := Write(Dir(home))
	return err
}
