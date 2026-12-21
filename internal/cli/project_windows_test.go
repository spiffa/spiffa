package cli

import (
	"strings"
	"testing"
)

// A folder on the network becomes a project in the owner's own terminal, or
// by a script of his that says so, and not as an agent: whoever names it has
// Windows log this user in there. One on a drive is added as before.
func TestProjectAddOfANetworkFolderIsTheOwners(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	folder := `\\?\` + t.TempDir() // Windows opens it as it would a share's
	if got := e.fails("project", "add", folder); !strings.HasPrefix(got, "spiffa: project add is the owner's, and spiffa runs without a terminal here") {
		t.Errorf("without a terminal: %q", got)
	}
	if h := e.startingHealth(); h != nil {
		t.Errorf("it started the server to say so: %+v", h)
	}
	if got := e.with("SPIFFA_AGENT=me").fails("project", "add", folder); !strings.Contains(got, "only the owner can make a folder on the network a project") {
		t.Errorf("as an agent: %q", got)
	}
	e.ok("project", "add", folder, "--owner")
	e.with("SPIFFA_AGENT=me").ok("project", "add", t.TempDir())
}
