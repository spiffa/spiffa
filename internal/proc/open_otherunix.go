//go:build unix && !linux

package proc

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// hasOpen asks lsof, which macOS has in /usr/sbin, for who has the file at
// path open.
func hasOpen(pid int, _ os.FileInfo, path string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// its status says nothing: it fails too when it could not look at a disk
	out, _ := exec.CommandContext(ctx, "/usr/sbin/lsof", "-w", "-a", "-p", strconv.Itoa(pid), "-t", "--", path).Output()
	return strings.TrimSpace(string(out)) == strconv.Itoa(pid)
}
