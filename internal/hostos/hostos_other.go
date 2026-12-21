//go:build !windows

package hostos

import "os/exec"

// System32 is Windows' folder of its own programs, such as cmd.exe and
// rundll32.exe, in WSL; an error elsewhere.
func System32() (string, error) {
	if !WSL() {
		return "", errNoWindows
	}
	return system32From(exec.LookPath, exists)
}
