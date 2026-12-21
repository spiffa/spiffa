package hostos

import "golang.org/x/sys/windows"

// System32 is Windows' folder of its own programs, such as cmd.exe and
// rundll32.exe.
func System32() (string, error) {
	return windows.GetSystemDirectory()
}
