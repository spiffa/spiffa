package derive

import (
	"fmt"
	"os"
	"slices"

	"golang.org/x/sys/unix"
)

// processesWithTmpDir lists the processes of this one's user, but this
// one, whose environment has TMPDIR=tmp, exactly: sysctl kern.proc.uid
// lists them, and kern.procargs2 gives each one's environment
// (parseProcArgs2). A process that ended meanwhile, or whose environment
// it may not read, is not listed: so are macOS' own programs, such as sh,
// whose environment the kernel keeps to itself (System Integrity
// Protection). Node's, and what else a build brought along, it tells.
func processesWithTmpDir(tmp string) ([]int, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.uid", os.Geteuid())
	if err != nil {
		return nil, fmt.Errorf("listing the user's processes: %w", err)
	}
	want, self := "TMPDIR="+tmp, os.Getpid()
	var pids []int
	for _, p := range procs {
		pid := int(p.Proc.P_pid)
		if pid <= 0 || pid == self {
			continue
		}
		buf, err := unix.SysctlRaw("kern.procargs2", pid)
		if err != nil {
			continue
		}
		if env, err := parseProcArgs2(buf); err == nil && slices.Contains(env, want) {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}
