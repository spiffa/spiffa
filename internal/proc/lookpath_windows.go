package proc

import (
	"os"
	"path/filepath"
	"strings"
)

// pathSeparators are what makes a name a path on Windows: a folder or a
// drive in it.
const pathSeparators = `:\/`

// findExecutable is path when it names a file and has an extension, else
// the first path plus an extension of PATHEXT that is a file.
func findExecutable(path string) (string, bool) {
	if filepath.Ext(path) != "" && isFile(path) {
		return path, true
	}
	for _, ext := range pathExts() {
		if isFile(path + ext) {
			return path + ext, true
		}
	}
	return "", false
}

// pathExts are the extensions PATHEXT names, lower case and with their
// dots, .COM;.EXE;.BAT;.CMD when it is unset.
func pathExts() []string {
	list := os.Getenv("PATHEXT")
	if list == "" {
		list = ".COM;.EXE;.BAT;.CMD"
	}
	var exts []string
	for _, ext := range strings.Split(strings.ToLower(list), ";") {
		if ext == "" {
			continue
		}
		if ext[0] != '.' {
			ext = "." + ext
		}
		exts = append(exts, ext)
	}
	return exts
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
