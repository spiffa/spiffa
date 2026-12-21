//go:build unix

package derive

import "github.com/spiffa/spiffa/internal/rename"

// exchange swaps the folders a and b in one step (rename.Exchange): each
// has the other's name at once. A b that is not there is an error that
// errors.Is(fs.ErrNotExist). On a Unix system with no such step, neither
// Linux nor macOS, it is an error, and a joined build keeps the snapshot it
// had.
func exchange(a, b string) error { return rename.Exchange(a, b) }
