package rename

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

func path(old, new string, wait time.Duration) error {
	until, next := time.Now().Add(wait), 10*time.Millisecond
	for {
		err := os.Rename(old, new)
		left := time.Until(until)
		if err == nil || !inUse(err) || left <= 0 {
			return err
		}
		time.Sleep(min(next, left))
		next *= 2
	}
}

func inUse(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_SHARING_VIOLATION)
}
