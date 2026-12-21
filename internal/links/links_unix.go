//go:build unix

package links

import (
	"io/fs"
	"os"
	"path/filepath"
)

func dir(target, link string) error {
	return os.Symlink(target, link)
}

func resolve(path string) (string, error) { return filepath.EvalSymlinks(path) }

// isJunction is false: Unix has no junctions.
func isJunction(fs.FileInfo) bool { return false }
