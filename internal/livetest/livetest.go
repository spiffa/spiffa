// Package livetest keeps the tests off the live install: a test that would
// run a server or a command on the user's own home or on the live ports is
// refused before it starts.
package livetest

import (
	"fmt"
	"os/user"
	"path/filepath"
	"slices"
)

// livePorts are the live server's default ports, local and remote.
var livePorts = []int{7531, 7532}

// Refuse is an error when home is the real user's home folder or a folder
// right in it, such as the default home ~/.spiffa or an older install's,
// or when one of ports is a live port. The real user is the one the system
// names, whatever HOME says, so a test whose own home was not taken up
// (an unread variable, a default) is refused too.
func Refuse(home string, ports ...int) error {
	for _, port := range ports {
		if slices.Contains(livePorts, port) {
			return fmt.Errorf("refusing to test on port %d, the live server's: give the test a port of its own", port)
		}
	}
	u, err := user.Current()
	if err != nil {
		return fmt.Errorf("finding the real user's home, to keep the test off it: %w", err)
	}
	abs, err := filepath.Abs(home)
	if err != nil {
		return fmt.Errorf("resolving the test's home %s: %w", home, err)
	}
	real := filepath.Clean(u.HomeDir)
	if abs == real || filepath.Dir(abs) == real {
		return fmt.Errorf("refusing to test on %s, a home of the real user's: give the test a home of its own", abs)
	}
	return nil
}
