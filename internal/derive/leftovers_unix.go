//go:build unix

package derive

import (
	"errors"
	"log"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// stopLeftovers stops what an earlier run of build id left running, before
// the build runs again in the same folder. A killed server's build command
// dies with it (Pdeathsig on Linux), but not what the command started, such
// as npm's sh, node and vite, which would go on writing into the rerun's
// output; on macOS the command itself lives on too. Everything the command
// started has the build's own TMPDIR, which no other build has: the
// processes of Spiffa's own user whose environment has exactly that TMPDIR
// (processesWithTmpDir) are stopped, with SIGTERM, then SIGKILL for those
// left after leftoverWait, and each is logged. Where it cannot look, it
// logs that.
func (b *Builds) stopLeftovers(id string) {
	tmp := filepath.Join(b.folder(id), buildTmpDir)
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		pids, err := processesWithTmpDir(tmp)
		if err != nil {
			log.Printf("looking for what build %s left running: %v", id, err)
			return
		}
		if len(pids) == 0 {
			return
		}
		for _, pid := range pids {
			log.Printf("stopping process %d (%s), which an earlier run of build %s left running", pid, unix.SignalName(sig), id)
			if err := syscall.Kill(pid, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
				log.Printf("stopping process %d: %v", pid, err)
			}
		}
		for until := time.Now().Add(b.leftoverWait); time.Now().Before(until); time.Sleep(50 * time.Millisecond) {
			if pids, err := processesWithTmpDir(tmp); err != nil || len(pids) == 0 {
				return
			}
		}
	}
	if pids, err := processesWithTmpDir(tmp); err == nil && len(pids) > 0 {
		log.Printf("processes %v, which an earlier run of build %s left, still run after SIGKILL", pids, id)
	}
}
