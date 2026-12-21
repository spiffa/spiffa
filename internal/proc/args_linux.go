package proc

import (
	"os"
	"strconv"
	"strings"
)

// arguments are the process's, as /proc has them.
func arguments(pid int) (string, error) {
	line, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	return string(line), err
}

// holds tells whether args are in line one after another.
func holds(line string, args []string) bool {
	return strings.Contains("\x00"+line, "\x00"+strings.Join(args, "\x00")+"\x00")
}

func processes() ([]process, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var all []process
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if line, err := arguments(pid); err == nil { // else it has ended
			all = append(all, process{pid, line})
		}
	}
	return all, nil
}
