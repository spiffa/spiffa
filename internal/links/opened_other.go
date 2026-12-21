//go:build !linux && !darwin && !windows

package links

import (
	"errors"
	"os"
)

// opened cannot ask this system.
func opened(f *os.File) (string, error) {
	return "", &os.PathError{Op: "opened", Path: f.Name(), Err: errors.ErrUnsupported}
}
