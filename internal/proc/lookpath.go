package proc

import (
	"os/exec"
	"path/filepath"
	"strings"
)

// LookPathIn finds the program name in the folders of pathList (a PATH,
// split by filepath.SplitList) and only there, not on the server's own
// PATH: on Unix a file with an executable bit, on Windows name or name with
// an extension of PATHEXT (.COM;.EXE;.BAT;.CMD when unset). A folder that
// is not absolute is passed over: the program would be found from the
// server's working folder and run from the tool's. A name with a path
// separator is checked as it is. A program not found is an *exec.Error
// wrapping exec.ErrNotFound.
func LookPathIn(name, pathList string) (string, error) {
	if strings.ContainsAny(name, pathSeparators) {
		if path, ok := findExecutable(name); ok {
			return path, nil
		}
		return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
	}
	for _, dir := range filepath.SplitList(pathList) {
		if !filepath.IsAbs(dir) {
			continue
		}
		if path, ok := findExecutable(filepath.Join(dir, name)); ok {
			return path, nil
		}
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}
