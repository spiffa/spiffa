package hostos

import (
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestWSLFrom(t *testing.T) {
	for _, c := range []struct {
		name, distro, file string
		want               bool
	}{
		{"the distribution's name", "Ubuntu", "", true},
		{"the interop's registration", "", "/proc/sys/fs/binfmt_misc/WSLInterop", true},
		{"its registration under systemd", "", "/proc/sys/fs/binfmt_misc/WSLInterop-late", true},
		{"neither", "", "/proc/sys/fs/binfmt_misc/python3.14", false},
	} {
		getenv := func(name string) string {
			if name == "WSL_DISTRO_NAME" {
				return c.distro
			}
			return ""
		}
		if got := wslFrom(getenv, func(path string) bool { return path == c.file }); got != c.want {
			t.Errorf("with %s: %v, want %v", c.name, got, c.want)
		}
	}
}

// In WSL, System32 is the folder of the cmd.exe on the PATH, where Windows'
// own PATH is appended, else its usual place, when Windows' drive is mounted
// there.
func TestSystem32FromWSL(t *testing.T) {
	onPath := func(string) (string, error) { return "/mnt/d/WINDOWS/system32/cmd.exe", nil }
	notOnPath := func(string) (string, error) { return "", exec.ErrNotFound }
	usual := func(path string) bool { return path == "/mnt/c/Windows/System32/cmd.exe" }
	nowhere := func(string) bool { return false }
	for _, c := range []struct {
		name     string
		lookPath func(string) (string, error)
		exists   func(string) bool
		want     string
	}{
		{"cmd.exe on the PATH", onPath, usual, "/mnt/d/WINDOWS/system32"},
		{"Windows' drive mounted", notOnPath, usual, "/mnt/c/Windows/System32"},
		{"no Windows to find", notOnPath, nowhere, ""},
	} {
		got, err := system32From(c.lookPath, c.exists)
		if got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("with %s: %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}

// System32 is Windows' folder on Windows and in WSL, and an error anywhere
// else.
func TestSystem32(t *testing.T) {
	dir, err := System32()
	if runtime.GOOS != "windows" && !WSL() {
		if err == nil || !errors.Is(err, errNoWindows) {
			t.Errorf("System32 without a Windows = %q, %v; want %v", dir, err, errNoWindows)
		}
		return
	}
	if err != nil {
		t.Skipf("no Windows folder here: %v", err) // a WSL with no Windows drive
	}
	if !exists(filepath.Join(dir, "cmd.exe")) {
		t.Errorf("System32 = %s, which has no cmd.exe", dir)
	}
}

// Windows' drives are the mounts of a drive or of drvfs, whatever the file
// system that carries them, not WSL's other shares with Windows.
func TestDrivesFrom(t *testing.T) {
	const mounts = `/dev/sdc / ext4 rw,relatime 0 0
drivers /usr/lib/wsl/drivers 9p ro,aname=drivers;fmask=222,trans=fd 0 0
C:\134 /mnt/c 9p rw,aname=drvfs;path=C:\;uid=1000,trans=fd 0 0
\134\134nas\134art /mnt/my\040art 9p rw,aname=drvfs;path=UNC,trans=fd 0 0
drvfsD /mnt/d virtiofs rw,relatime 0 0
tmpfs /run tmpfs rw 0 0
`
	if got, want := drivesFrom(mounts), []string{"/mnt/c", "/mnt/my art", "/mnt/d"}; !slices.Equal(got, want) {
		t.Errorf("drivesFrom = %q, want %q", got, want)
	}
	if runtime.GOOS != "linux" && WindowsDrives() != nil {
		t.Errorf("WindowsDrives outside WSL = %q", WindowsDrives())
	}
}
