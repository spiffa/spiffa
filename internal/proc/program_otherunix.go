//go:build unix && !linux

package proc

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// runs asks lsof, which macOS has in /usr/sbin, for the files that the process
// runs code from, its program among them, by their inodes.
func runs(pid int, info os.FileInfo) (same, known bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/lsof", "-w", "-a", "-p", strconv.Itoa(pid), "-d", "txt", "-F", "i").Output()
	if err != nil {
		return false, false
	}
	own := "i" + strconv.FormatUint(uint64(stat.Ino), 10)
	return slices.Contains(strings.Fields(string(out)), own), true
}

// program asks ps, whose comm on macOS is what the process was started by: the
// program's whole path, unless who started it gave it another name.
func program(pid int) (string, error) {
	out, err := ps("-ww", "-o", "comm=", "-p", strconv.Itoa(pid))
	if err != nil {
		return "", err
	}
	path := strings.TrimSpace(out)
	if path == "" {
		return "", errors.New("ps names no program")
	}
	return path, nil
}
