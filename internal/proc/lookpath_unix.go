//go:build unix

package proc

import "os"

// pathSeparators are what makes a name a path on Unix.
const pathSeparators = "/"

// findExecutable is path when it is a file with an executable bit.
func findExecutable(path string) (string, bool) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Mode().Perm()&0o111 == 0 {
		return "", false
	}
	return path, true
}
