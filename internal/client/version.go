package client

import (
	"fmt"

	"golang.org/x/mod/semver"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/proc"
)

// Newer tells whether the version a is newer than b, as semantic versions
// are: 0.3.0-dev comes before 0.3.0. It is the one rule of who replaces whose
// server: only a newer Spiffa does. An older one's command goes on with the
// server there is, or two that are installed beside each other, such as the
// one an agent's client still runs, would take the port from each other for
// ever. A build with no such version replaces none, and nothing replaces it.
func Newer(a, b string) bool {
	a, b = "v"+a, "v"+b
	return semver.IsValid(a) && semver.IsValid(b) && semver.Compare(a, b) > 0
}

// OfNewer words the server h of a newer Spiffa than version: which one runs,
// and by which program, for who has to use that one instead.
func OfNewer(h *api.Health, version string) string {
	words := fmt.Sprintf("a newer Spiffa runs, %s, and this one is %s", h.Version, version)
	if program, err := proc.Program(h.PID); err == nil {
		return words + ": use " + program
	}
	return words
}

// NewerRuns tells, in words, of the newer Spiffa whose server this client
// goes on with, "" for none.
func (c *Client) NewerRuns() string {
	if c.newer == nil {
		return ""
	}
	return OfNewer(c.newer, c.cfg.Version)
}
