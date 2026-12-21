package proc

import "os"

// hasOpen cannot tell: only Spiffa's services ask, of which Windows has none.
func hasOpen(int, os.FileInfo, string) bool { return false }
