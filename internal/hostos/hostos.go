// Package hostos tells what kind of machine Spiffa runs on, where the
// operating system alone does not: Linux in WSL, which has a Windows beside
// it, and where that Windows, or the one Spiffa runs on, keeps its programs.
package hostos

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strings"
	"time"
)

// WSL tells whether this is Linux in WSL.
func WSL() bool {
	return runtime.GOOS == "linux" && wslFrom(os.Getenv, exists)
}

// wslFrom is WSL by its signs: the distribution's name, which WSL gives its
// shells but not systemd's services, or the registration of Windows programs
// with the kernel, under the name a distribution with systemd gives it too.
func wslFrom(getenv func(string) string, exists func(string) bool) bool {
	const interop = "/proc/sys/fs/binfmt_misc/WSLInterop"
	return getenv("WSL_DISTRO_NAME") != "" || exists(interop) || exists(interop+"-late")
}

// WSLNAT tells whether this is WSL without Windows' own network addresses
// (its mirrored networking), where other devices reach no listener in it.
// Spiffa never changes WSL's networking.
func WSLNAT(ctx context.Context) bool {
	if os.Getenv("WSL_DISTRO_NAME") == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "wslinfo", "--networking-mode").Output()
	return err != nil || strings.TrimSpace(string(out)) != "mirrored"
}

// errNoWindows is System32's on a machine with no Windows.
var errNoWindows = errors.New("there is no Windows here")

// system32From is Windows' System32 folder as WSL reaches it: where cmd.exe
// is on the PATH, else its usual place.
func system32From(lookPath func(string) (string, error), exists func(string) bool) (string, error) {
	if cmd, err := lookPath("cmd.exe"); err == nil {
		return path.Dir(cmd), nil
	}
	const usual = "/mnt/c/Windows/System32"
	if exists(usual + "/cmd.exe") {
		return usual, nil
	}
	return "", errors.New("no cmd.exe on the PATH or in " + usual + ", so Windows' programs are out of reach")
}

// WindowsDrives are the folders where Windows' drives are mounted in WSL,
// such as /mnt/c; none elsewhere.
func WindowsDrives() []string {
	if !WSL() {
		return nil
	}
	mounts, _ := os.ReadFile("/proc/mounts") // without it none is known
	return drivesFrom(string(mounts))
}

// drivesFrom are the mount points of Windows' drives and shares in the text
// of /proc/mounts (fstab(5)): a mount whose source is a drive, such as C:\,
// or that drvfs made, WSL's file system for Windows' files.
func drivesFrom(mounts string) []string {
	var drives []string
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	for line := range strings.Lines(mounts) {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		source := fields[0]
		if len(source) >= 2 && source[1] == ':' || strings.Contains(line, "drvfs") {
			drives = append(drives, unescape.Replace(fields[1]))
		}
	}
	return drives
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
