package links

import "testing"

// Where a path is, is told by its name alone, whichever way it is written.
func TestInsideByName(t *testing.T) {
	for _, c := range []struct {
		dir, path          string
		inside, sameVolume bool
	}{
		{`\\host\share\repo`, `\\host\share\repo\a`, true, true},
		{`\\host\share\repo`, `//HOST/share/repo/a`, true, true},
		{`\\host\share\repo`, `\\?\UNC\host\share\repo`, true, true},
		{`\\host\share\repo`, `\\host\share\repo\..\other`, false, true},
		{`\\host\share\repo`, `\\host\share\repository`, false, true},
		{`\\host\share`, `\\host\share2\a`, false, false},
		{`\\host\share`, `\\evil\share\a`, false, false},
		{`C:\repo`, `\\?\C:\repo\a`, true, true},
		{`\\?\C:\repo`, `c:\REPO\a`, true, true},
		{`C:\repo`, `\\.\pipe\x`, false, false},
		{`\\.\pipe`, `\\.\pipe\x`, true, false},
		{`C:\repo`, `\\localhost\C$\repo\a`, false, false},
		{`C:\`, `D:\a`, false, false},
		{``, `C:\a`, false, false},
	} {
		if got := Inside(c.dir, c.path); got != c.inside {
			t.Errorf("Inside(%s, %s) = %t", c.dir, c.path, got)
		}
		if got := SameVolume(c.dir, c.path); got != c.sameVolume {
			t.Errorf("SameVolume(%s, %s) = %t", c.dir, c.path, got)
		}
	}
}
