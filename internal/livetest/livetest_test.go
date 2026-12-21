package livetest

import (
	"os/user"
	"path/filepath"
	"testing"
)

func TestRefuseTheLiveHomeAndPorts(t *testing.T) {
	u, err := user.Current()
	if err != nil {
		t.Skip("no user to tell the real home by:", err)
	}
	scratch := t.TempDir()
	for _, c := range []struct {
		home  string
		ports []int
		bad   bool
	}{
		{filepath.Join(u.HomeDir, ".spiffa"), nil, true},
		// an older install's home, a folder of the user's home all the same
		{filepath.Join(u.HomeDir, ".app"), nil, true},
		{filepath.Join(u.HomeDir, ".spiffa") + "/", nil, true},
		{u.HomeDir, nil, true},
		{scratch, []int{7531}, true},
		{scratch, []int{8170, 7532}, true},
		{filepath.Join(scratch, "home", ".spiffa"), []int{8170, 8171}, false},
		{scratch, []int{0}, false},
	} {
		if err := Refuse(c.home, c.ports...); (err != nil) != c.bad {
			t.Errorf("Refuse(%q, %v) = %v, want refused %v", c.home, c.ports, err, c.bad)
		}
	}
}
