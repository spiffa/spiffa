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

// ps is the output of ps with args, which gives a process's arguments as one
// text, with a space between two. A service has no language of its own, where
// ps writes every letter outside ASCII in codes, and a path with one would not
// be found.
func ps(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// by its path: a service's PATH, or one a user narrowed, may lack its folder
	cmd := exec.CommandContext(ctx, "/bin/ps", args...)
	cmd.Env = append(os.Environ(), "LC_ALL=en_US.UTF-8")
	out, err := cmd.Output()
	return string(out), err
}

func arguments(pid int) (string, error) {
	line, err := ps("-ww", "-o", "command=", "-p", strconv.Itoa(pid))
	return strings.TrimSpace(line), err
}

// holds tells whether args are in line one after another.
func holds(line string, args []string) bool {
	return strings.Contains(" "+line+" ", " "+strings.Join(args, " ")+" ")
}

func processes() ([]process, error) {
	out, err := ps("-axww", "-o", "pid=,command=")
	if err != nil {
		return nil, err
	}
	var all []process
	for line := range strings.Lines(out) {
		id, command, _ := strings.Cut(strings.TrimSpace(line), " ")
		if pid, err := strconv.Atoi(id); err == nil {
			all = append(all, process{pid, command})
		}
	}
	return all, nil
}
