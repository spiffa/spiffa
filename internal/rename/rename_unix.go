//go:build unix

package rename

import (
	"os"
	"time"
)

func path(old, new string, _ time.Duration) error { return os.Rename(old, new) }

func inUse(error) bool { return false }
