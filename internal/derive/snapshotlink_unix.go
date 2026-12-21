//go:build unix

package derive

import "os"

// linkFolder makes path in the snapshot dst a symlink to the folder
// target, through dst, so that it lands inside the snapshot.
func linkFolder(dst *os.Root, _, path, target string) error {
	return dst.Symlink(target, path)
}

// copyLink copies the link at path in the profile's folder src into the
// snapshot dst as a link: it leads where the original says, a relative
// one from its place in the snapshot.
func copyLink(src, dst *os.Root, _, _, path string) error {
	target, err := src.Readlink(path)
	if err != nil {
		return err
	}
	return dst.Symlink(target, path)
}
