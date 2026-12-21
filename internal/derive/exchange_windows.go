package derive

import (
	"crypto/rand"
	"errors"
)

// exchange swaps the folders a and b in three renames, as Windows swaps
// none in one: b aside, a to b's name, then b's old folder to a's. The
// build lane's lock, which the caller holds, keeps the lane from either
// name meanwhile. Each rename waits out a file in use (renameFolder); one
// that fails puts back what those before it moved. A b that is not there
// is an error that errors.Is(fs.ErrNotExist), from the first rename. A
// server killed between the renames leaves b's folder aside, under a name
// that is no build's, which the lane's next start removes; the build whose
// folder it was fails as one whose snapshot is gone.
func exchange(a, b string) error {
	aside := b + ".old-" + rand.Text()
	if err := renameFolder(b, aside); err != nil {
		return err
	}
	if err := renameFolder(a, b); err != nil {
		return errors.Join(err, renameFolder(aside, b))
	}
	if err := renameFolder(aside, a); err != nil {
		return errors.Join(err, renameFolder(b, a), renameFolder(aside, b))
	}
	return nil
}
