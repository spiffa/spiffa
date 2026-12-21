package derive

import (
	"time"

	"github.com/spiffa/spiffa/internal/rename"
)

// renameWait is how long renameFolder tries a folder in use again.
// exchange, and takeOver's rename, run within Queue's store write, the
// server's only writer, so every other write waits as long as they do: up
// to renameWait for each rename, which is at most five times renameWait,
// when each of exchange's three renames waits and the two put-backs after
// the last one wait too.
var renameWait = 2 * time.Second

// renameFolder renames a folder, and on Windows waits out a file in it that
// is in use (rename.Path), as a snapshot's may be.
func renameFolder(old, new string) error {
	return rename.Path(old, new, renameWait)
}
