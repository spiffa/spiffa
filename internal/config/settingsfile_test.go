package config

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// WriteSettings rewrites a setting in its line, drops a second line of it,
// appends a new one, SPIFFA_REMOTE under its comment, and keeps every other
// line byte for byte; what is set already it leaves.
func TestWriteSettingsKeepsOtherLines(t *testing.T) {
	const others = "# note\n\nSPIFFA_ROOTS=/srv/a \r\n"
	for name, c := range map[string]struct {
		before, after string
		set           map[string]string
	}{
		"in its line": {others + "  SPIFFA_REMOTE = off\r\n# end", others + "SPIFFA_REMOTE=quick-tunnel\r\n# end",
			map[string]string{"SPIFFA_REMOTE": "quick-tunnel"}},
		"its second line goes": {"SPIFFA_REMOTE=off\n" + others + "SPIFFA_REMOTE=url\n", "SPIFFA_REMOTE=direct\n" + others,
			map[string]string{"SPIFFA_REMOTE": "direct"}},
		"appended": {others + "SPIFFA_REMOTE=url", others + "SPIFFA_REMOTE=url\nSPIFFA_REMOTE_LISTEN=127.0.0.1:1\nSPIFFA_REMOTE_URL=https://a.example.com\n",
			map[string]string{"SPIFFA_REMOTE": "url", "SPIFFA_REMOTE_URL": "https://a.example.com", "SPIFFA_REMOTE_LISTEN": "127.0.0.1:1"}},
		"a new file": {"", "# remote access: off, quick-tunnel, url or direct (docs/remote-access.md)\nSPIFFA_REMOTE=off\n",
			map[string]string{"SPIFFA_REMOTE": "off"}},
	} {
		t.Run(name, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), "home")
			path := filepath.Join(home, SettingsFile)
			if c.before != "" {
				if err := os.Mkdir(home, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(c.before), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			noted := 0
			note := func() error {
				noted++
				if data, _ := os.ReadFile(path); string(data) != c.before {
					t.Errorf("before runs with the file changed already: %q", data)
				}
				return nil
			}
			for i, want := range []bool{true, false} {
				if changed, err := WriteSettings(home, c.set, note); err != nil || changed != want || noted != 1 {
					t.Errorf("write %d: changed %v, %v, want %v; before ran %d times", i+1, changed, err, want, noted)
				}
				if data, err := os.ReadFile(path); err != nil || string(data) != c.after {
					t.Errorf("the file holds %q (%v), want %q", data, err, c.after)
				}
			}
			for path, want := range map[string]os.FileMode{home: 0o700, path: 0o600} {
				if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != want {
					t.Errorf("%s: %v %v, want %v", path, info.Mode(), err, want)
				}
			}
			if entries, err := os.ReadDir(home); err != nil || len(entries) != 1 {
				t.Errorf("the home holds %v, %v", entries, err)
			}
			get, err := Settings(home, func(name string) string { return map[string]string{"SPIFFA_REMOTE": "here"}[name] })
			if err != nil || get("SPIFFA_REMOTE") != "here" {
				t.Errorf("the environment does not win: %q, %v", get("SPIFFA_REMOTE"), err)
			}
			for setting, value := range c.set {
				if got := get(setting); setting != "SPIFFA_REMOTE" && got != value {
					t.Errorf("%s reads %q, want %q", setting, got, value)
				}
			}
		})
	}
}

// A value a line cannot hold, a file that is not of settings and a before
// that fails leave the file as it is.
func TestWriteSettingsRefuses(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, SettingsFile)
	failed := errors.New("no")
	for _, c := range []struct {
		file, value string
		before      func() error
	}{
		{"SPIFFA_ROOTS=/a\n", "a\nSPIFFA_ROOTS=/b", nil},
		{"SPIFFA_ROOTS=/a\n", "a\r", nil},
		{"SPIFFA_ROOTS=/a\n", " a", nil},
		{"what is this\n", "a", nil},
		{"SPIFFA_ROOTS=/a\n", "a", func() error { return failed }},
	} {
		if err := os.WriteFile(path, []byte(c.file), 0o600); err != nil {
			t.Fatal(err)
		}
		if changed, err := WriteSettings(home, map[string]string{"SPIFFA_REMOTE": c.value}, c.before); err == nil || changed {
			t.Errorf("SPIFFA_REMOTE=%q over %q: changed %v, %v", c.value, c.file, changed, err)
		}
		if data, _ := os.ReadFile(path); string(data) != c.file {
			t.Errorf("SPIFFA_REMOTE=%q over %q leaves %q", c.value, c.file, data)
		}
	}
}

// The file a link leads to is written, and the link stays.
func TestWriteSettingsThroughALink(t *testing.T) {
	home, real := t.TempDir(), filepath.Join(t.TempDir(), "settings")
	if err := os.WriteFile(real, []byte("SPIFFA_REMOTE=off\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(home, SettingsFile)); err != nil {
		t.Skip(err)
	}
	if changed, err := WriteSettings(home, map[string]string{"SPIFFA_REMOTE": "url"}, nil); err != nil || !changed {
		t.Fatalf("changed %v, %v", changed, err)
	}
	if data, err := os.ReadFile(real); err != nil || string(data) != "SPIFFA_REMOTE=url\n" {
		t.Errorf("the link's file holds %q, %v", data, err)
	}
}

// A line that is no setting keeps Load from the settings, and neither the
// commands that end things nor turning remote access off: the others are read,
// and all of them stay as they are.
func TestALineThatDoesNotRead(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, SettingsFile)
	lines := "\ufeffSPIFFA_PORT=1\nSPIFFA_PORT=7600\r\nROOTS=/srv\nSPIFFA_TUNNEL_METRICS=http://127.0.0.1:20300\nSPIFFA_REMOTE=quick-tunnel\nSPIFFA_REMOTE=url\nhello"
	if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SPIFFA_HOME", home)
	for _, name := range append([]string{"SPIFFA_PORT", "SPIFFA_REMOTE", "SPIFFA_ROOTS"}, RemoteSettings...) {
		t.Setenv(name, "")
	}
	want := path + " line 1: give NAME=VALUE with a SPIFFA_ variable other than SPIFFA_HOME"
	if _, err := Load("1"); err == nil || err.Error() != want {
		t.Errorf("Load: %v, want %q", err, want)
	}
	cfg, wrong, err := LoadToEnd("1")
	if err != nil || wrong == nil || wrong.Error() != want || cfg.Home != home || cfg.Port != 7600 {
		t.Errorf("LoadToEnd = %+v, %v, %v", cfg, wrong, err)
	}
	// url has no address here, so what reads is where the tunnel's metrics are
	if cfg.Remote != (Remote{Mode: RemoteOff, Metrics: "http://127.0.0.1:20300"}) {
		t.Errorf("LoadToEnd has remote access %+v", cfg.Remote)
	}
	if err := WriteRemoteOff(home); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if want := strings.Replace(lines, "SPIFFA_REMOTE=quick-tunnel\nSPIFFA_REMOTE=url\n", "SPIFFA_REMOTE=off\n", 1); err != nil || string(after) != want {
		t.Errorf("after WriteRemoteOff the file holds %q, %v; want %q", after, err, want)
	}
	if _, err := WriteSettings(home, map[string]string{"SPIFFA_REMOTE": "quick-tunnel"}, nil); err == nil || err.Error() != want {
		t.Errorf("WriteSettings: %v, want %q", err, want)
	}

	// a port that does not read names no server, which tells its own
	if err := os.WriteFile(path, []byte("SPIFFA_PORT=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg, wrong, err := LoadToEnd("1"); err != nil || wrong == nil || wrong.Error() != "SPIFFA_PORT is not a port number: x" || cfg.Home != home || cfg.Port != 0 {
		t.Errorf("LoadToEnd with no port = %+v, %v, %v", cfg, wrong, err)
	}
	// other settings that do not go together stand in no way either
	if err := os.WriteFile(path, []byte("SPIFFA_ROOTS=art\nSPIFFA_REMOTE_LISTEN=here\nSPIFFA_REMOTE=quick-tunnel\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg, wrong, err := LoadToEnd("1"); err != nil || wrong == nil || cfg.Port != DefaultPort || cfg.Remote.Metrics != DefaultTunnelMetrics {
		t.Errorf("LoadToEnd = %+v, %v, %v", cfg, wrong, err)
	}
	if err := WriteRemoteOff(t.TempDir()); err != nil {
		t.Errorf("WriteRemoteOff with no file: %v", err)
	}
}
