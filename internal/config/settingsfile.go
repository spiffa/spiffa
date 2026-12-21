package config

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/rename"
)

// SettingsFile is the file in Spiffa's home that holds this machine's
// settings: lines of NAME=VALUE naming the SPIFFA_ variables Load reads, such
// as SPIFFA_ROOTS=/srv/game:/srv/art, with blank lines and lines starting
// with # left out. A variable set in the environment wins over the file.
const SettingsFile = "spiffa.env"

// remoteComment is the line WriteSettings puts above SPIFFA_REMOTE when it
// first writes it, as the one setting install always writes.
const remoteComment = "# remote access: off, quick-tunnel, url or direct (docs/remote-access.md)"

// Settings is the lookup of a setting by its variable: getenv's value when it
// is not empty, else the one in the settings file in home.
func Settings(home string, getenv func(string) string) (func(string) string, error) {
	file, _, err := readSettings(filepath.Join(home, SettingsFile))
	if err != nil {
		return nil, err
	}
	return func(name string) string { return cmp.Or(getenv(name), file[name]) }, nil
}

// Readable is Settings as far as the settings file reads: with the settings of
// the lines that are one, and with what is wrong besides, nil for nothing. It
// is for what a mistake in the file is not to keep anyone from, such as
// turning remote access off.
func Readable(home string, getenv func(string) string) (get func(string) string, wrong error) {
	file, _, err := readSettings(filepath.Join(home, SettingsFile))
	return func(name string) string { return cmp.Or(getenv(name), file[name]) }, err
}

// badLine is a line of the settings file that is no setting.
type badLine struct {
	path string
	line int
}

func (e *badLine) Error() string {
	return fmt.Sprintf("%s line %d: give NAME=VALUE with a SPIFFA_ variable other than SPIFFA_HOME", e.path, e.line)
}

// OwnersInEnvironment are the settings only the owner is to give that getenv
// gives and the settings file in home does not hold so: those of remote
// access, its mode among them, as who sets one says how other devices reach
// Spiffa, and SPIFFA_ROOTS, the folders every agent may publish from. The
// other settings let nobody do more than who runs Spiffa can: they name this
// machine's programs and folders of its own, and limits.
func OwnersInEnvironment(home string, getenv func(string) string) ([]string, error) {
	file, _, err := readSettings(filepath.Join(home, SettingsFile))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, name := range append([]string{"SPIFFA_ROOTS", "SPIFFA_REMOTE"}, RemoteSettings...) {
		if value := getenv(name); value != "" && value != file[name] {
			names = append(names, name)
		}
	}
	return names, nil
}

// readSettings reads the settings file at path: its settings, and its lines,
// each with its line end; none when there is no file. With a line that is no
// setting the error is a *badLine, of the first one, and the rest is read.
func readSettings(path string) (file map[string]string, lines []string, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("reading Spiffa's settings: %w", err)
	}
	file = map[string]string{}
	var bad error
	for line := range strings.Lines(string(data)) {
		lines = append(lines, line)
		name, value, ok := settingOf(line)
		if name == "" && ok {
			continue
		}
		switch {
		case ok:
			file[name] = value
		case bad == nil:
			bad = &badLine{path, len(lines)}
		}
	}
	return file, lines, bad
}

// settingOf is the setting a line of the settings file gives; no name for a
// blank line or a comment, and not ok for any other line.
func settingOf(line string) (name, value string, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", true
	}
	name, value, ok = strings.Cut(line, "=")
	name = strings.TrimSpace(name)
	if !ok || !strings.HasPrefix(name, "SPIFFA_") || name == "SPIFFA_HOME" {
		return "", "", false
	}
	return name, strings.TrimSpace(value), true
}

// WriteSettings sets the variables set in the settings file in home, and
// tells whether that changed it: a setting that is there is rewritten in its
// line, and a second line of it goes; a new one is appended; every other line
// stays as it is. The file is this user's alone to read, and home, made when
// it is missing, to enter; the new file takes the old one's place in one
// step. before runs first when the file is to change, so that what has to
// follow the change can be noted before it: its error leaves the file.
func WriteSettings(home string, set map[string]string, before func() error) (changed bool, err error) {
	path := filepath.Join(home, SettingsFile)
	file, lines, err := readSettings(path)
	if err != nil {
		return false, err
	}
	return writeSettings(path, file, lines, set, before)
}

// WriteRemoteOff has the settings file in home say that remote access is off,
// as WriteSettings would. A line that is no setting does not keep it from
// that, and stays as it is.
func WriteRemoteOff(home string) error {
	path := filepath.Join(home, SettingsFile)
	file, lines, err := readSettings(path)
	if _, ok := errors.AsType[*badLine](err); err != nil && !ok {
		return err
	}
	_, err = writeSettings(path, file, lines, map[string]string{"SPIFFA_REMOTE": string(RemoteOff)}, nil)
	return err
}

func writeSettings(path string, file map[string]string, lines []string, set map[string]string, before func() error) (changed bool, err error) {
	names := slices.Sorted(maps.Keys(set))
	for _, name := range names {
		if value := set[name]; value != strings.TrimSpace(value) || strings.ContainsAny(value, "\r\n") {
			return false, fmt.Errorf("%s: %s cannot hold a value with a line break, or a space at an end: %q", path, name, value)
		}
	}
	if !slices.ContainsFunc(names, func(name string) bool {
		value, there := file[name]
		return !there || value != set[name]
	}) {
		return false, nil
	}
	var text strings.Builder
	written := map[string]bool{}
	for _, line := range lines {
		name, _, _ := settingOf(line)
		value, ours := set[name]
		if !ours {
			text.WriteString(line)
			continue
		}
		if !written[name] {
			written[name] = true
			text.WriteString(name + "=" + value + line[len(strings.TrimRight(line, "\r\n")):])
		}
	}
	for _, name := range names {
		if written[name] {
			continue
		}
		if text.Len() > 0 && !strings.HasSuffix(text.String(), "\n") {
			text.WriteByte('\n')
		}
		if name == "SPIFFA_REMOTE" {
			text.WriteString(remoteComment + "\n")
		}
		text.WriteString(name + "=" + set[name] + "\n")
	}
	if before != nil {
		if err := before(); err != nil {
			return false, err
		}
	}
	return true, writeSettingsFile(path, text.String())
}

// writeSettingsFile puts text in place of the settings file at path in one
// step; where a link is, the file it leads to is written.
func writeSettingsFile(path, text string) (err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("writing Spiffa's settings: %w", err)
		}
	}()
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+SettingsFile+"-*") // 0600
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(f.Name())
		}
	}()
	_, err = f.WriteString(text)
	if err == nil {
		err = f.Sync()
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return rename.Path(f.Name(), path, 5*time.Second)
}
