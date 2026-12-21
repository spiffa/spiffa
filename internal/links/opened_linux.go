package links

import (
	"os"
	"strconv"
)

// opened asks the kernel for the name of the file it opened (/proc/self/fd).
func opened(f *os.File) (string, error) {
	return os.Readlink("/proc/self/fd/" + strconv.Itoa(int(f.Fd())))
}
