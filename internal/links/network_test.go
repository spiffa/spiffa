package links

import "testing"

// A path through the network or a device is told from one on a drive by its
// name alone, however its slashes lean; no system but Windows has any.
func TestOnNetwork(t *testing.T) {
	for path, want := range map[string]bool{
		`\\host\share\repo`: true, `//host/share/repo`: true, `\/host\share`: true, `\\192.0.2.7\c$`: true, `\\host@80\dav`: true,
		`\\wsl.localhost\Ubuntu\home\u\repo`: true, `\\wsl$\Ubuntu\home`: true,
		`\\?\UNC\host\share`: true, `\\?\C:\repo`: true, `\\.\pipe\x`: true, `\??\C:\repo`: true, `//?/C:/repo`: true,
		`C:\repo`: false, `c:/repo`: false, `Z:\repo`: false, `\repo`: false, `repo`: false, "": false,
	} {
		if got := onNetwork("windows", path); got != want {
			t.Errorf("onNetwork(windows, %s) = %t, want %t", path, got, want)
		}
		if onNetwork("linux", path) || onNetwork("darwin", path) {
			t.Errorf("%s is on the network on a system that has no such paths", path)
		}
	}
	for path, want := range map[string]string{
		`\\?\UNC\host\share\a`: `\\host\share\a`, `//?/unc/host/share`: `\\host\share`, `\\host\share`: `\\host\share`, `//host/share`: `\\host\share`,
		`\\?\C:\a`: `C:\a`, `\??\C:\a`: `C:\a`, `C:/a`: `C:\a`,
	} {
		if got := plainName(path); got != want {
			t.Errorf("plainName(%s) = %s, want %s", path, got, want)
		}
	}
}
