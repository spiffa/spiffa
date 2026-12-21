package install

import "io/fs"

// groupOf is -1: a file's rights on Windows are its folder's, or lists of its
// own, not a group's.
func groupOf(fs.FileInfo) int { return -1 }

func keepGroup(string, fs.FileInfo) {}
