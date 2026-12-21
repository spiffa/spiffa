//go:build unix && !linux && !darwin

package derive

import (
	"fmt"
	"runtime"
)

// processesWithTmpDir cannot look on this system: Spiffa reads processes'
// environments on Linux and macOS only.
func processesWithTmpDir(string) ([]int, error) {
	return nil, fmt.Errorf("listing processes by their environment on %s: not supported", runtime.GOOS)
}
