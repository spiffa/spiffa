package links

import (
	"path/filepath"
	"runtime"
	"strings"
)

// OnNetwork tells whether path names something through the network or a
// device rather than on a drive: \\host\share, the folders of a WSL
// distribution (\\wsl.localhost) among them, and whatever begins with \\?\,
// \\.\ or \??\. Windows asks the machine such a path names as soon as it is
// looked at, by Resolve too, and may log this user in to it. So a path that
// came from anyone but the user is judged by its name before anything opens
// it: by this, and by Inside for the folders that may be opened. No other
// system has such paths: a share there is a folder the user mounted.
func OnNetwork(path string) bool { return onNetwork(runtime.GOOS, path) }

func onNetwork(goos, path string) bool {
	if goos != "windows" {
		return false
	}
	path = strings.ReplaceAll(path, "/", `\`)
	return strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, `\??\`)
}

// plainName is the Windows path without the prefix that only says how to
// read it, so that \\?\UNC\host\share and \\host\share are one name, and
// \\?\C:\a and C:\a.
func plainName(path string) string {
	path = strings.ReplaceAll(path, "/", `\`)
	for _, prefix := range []string{`\\?\`, `\\.\`, `\??\`} {
		if rest, ok := strings.CutPrefix(path, prefix); ok {
			if len(rest) > 4 && strings.EqualFold(rest[:4], `UNC\`) {
				return `\\` + rest[4:]
			}
			return rest
		}
	}
	return path
}

// Inside tells whether path is dir or in it, by their names alone, whichever
// way either says where it is; nothing is in "".
func Inside(dir, path string) bool {
	if OnNetwork(dir) || OnNetwork(path) {
		dir, path = plainName(dir), plainName(path)
	}
	rel, err := filepath.Rel(dir, path)
	return dir != "" && err == nil && filepath.IsLocal(rel)
}

// SameVolume tells whether a and b are on one drive or one share, by their
// names alone.
func SameVolume(a, b string) bool {
	volume := filepath.VolumeName(plainName(a))
	return volume != "" && strings.EqualFold(volume, filepath.VolumeName(plainName(b)))
}
