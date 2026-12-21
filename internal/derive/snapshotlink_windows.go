package derive

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spiffa/spiffa/internal/links"
)

// linkFolder makes path in the snapshot, whose folder is to, a junction to
// the folder target (links.Dir), as a symlink would need rights. The
// folders above it are ones the snapshot's walk made, never links.
func linkFolder(_ *os.Root, to, path, target string) error {
	return links.Dir(target, filepath.Join(to, filepath.FromSlash(path)))
}

// copyLink copies the link at path in the profile's folder, from, into the
// snapshot dst, whose folder is to, as Windows can without rights: a link
// to a folder as a junction, which leads where the link leads from its
// place in the snapshot (a relative link into the snapshot, as on Unix); a
// link to a file as a copy of the file. A link that leads nowhere, or
// nowhere Spiffa may look, and a folder link whose target names no place
// on its own (C:x), are left out: the build could not follow them either.
func copyLink(_, dst *os.Root, from, to, path string) error {
	name := filepath.FromSlash(path)
	original, link := filepath.Join(from, name), filepath.Join(to, name)
	info, err := os.Stat(original)
	if err != nil {
		return nil
	}
	if info.IsDir() {
		target, err := links.Target(original)
		if err != nil {
			return err
		}
		switch {
		case filepath.IsAbs(target):
		case filepath.VolumeName(target) == "" && target != "" && os.IsPathSeparator(target[0]):
			// rooted on the original's drive
			target = filepath.VolumeName(original) + target
		case filepath.VolumeName(target) == "":
			target = filepath.Join(filepath.Dir(link), target)
		default:
			return nil
		}
		return links.Dir(target, link)
	}
	in, err := os.Open(original)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer in.Close()
	return copyOpened(in, dst, path)
}
