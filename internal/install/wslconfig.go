package install

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// wslSettings keep WSL up while spiffa's units run: neither the distribution
// nor its VM shuts down when idle (-1).
var wslSettings = []struct{ section, key string }{
	{"general", "instanceIdleTimeout"},
	{"wsl2", "vmIdleTimeout"},
}

// wslconfig adds wslSettings to .wslconfig, each to its section, after a
// backup, keeping every other line. A setting there already stays as it
// is. It never restarts WSL: the settings apply at its next start.
func (in *installer) wslconfig() error {
	path, err := in.wslconfigPath()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	exists := err == nil
	text := string(data)
	var items []Item
	for _, s := range wslSettings {
		item := Item{Kind: kindWSLConfig, Path: path, Section: s.section}
		updated, added, current := addWSLSetting(text, s.section, s.key+"=-1")
		switch earlier, ok := in.earlier(item); {
		case added != "":
			text, item.Content = updated, added
			in.firstState(&item, data, exists)
			items = append(items, item)
		case current == "-1" && ok:
			items = append(items, earlier)
		case current != "-1":
			in.say("Left %s=%s in [%s] of %s as it is; WSL's keep-alive setting is -1.", s.key, current, s.section, path)
		}
	}
	if text != string(data) {
		backup, err := backUp(path)
		if err != nil {
			return err
		}
		if err := writeAtomic(path, []byte(text), 0o644); err != nil {
			return err
		}
		for i := range items {
			items[i].Backup = backup
		}
		in.say("Added WSL's keep-alive settings to %s. They apply at the next WSL restart (wsl --shutdown, or restarting Windows); spiffa never restarts WSL.", path)
	}
	for _, item := range items {
		if err := in.keep(item); err != nil {
			return err
		}
	}
	return nil
}

// wslconfigPath is env.WSLConfig, else .wslconfig in the folder of the
// Windows user cmd.exe names.
func (in *installer) wslconfigPath() (string, error) {
	if in.env.WSLConfig != "" {
		return in.env.WSLConfig, nil
	}
	name, err := in.windows().userVar("USERNAME")
	if err == nil && strings.ContainsAny(name, `/\`) {
		err = fmt.Errorf("cmd.exe says %q for %%USERNAME%%", name)
	}
	if err != nil {
		return "", fmt.Errorf("finding the Windows user for .wslconfig: %w", err)
	}
	folder := filepath.Join(filepath.Dir(filepath.Dir(in.env.System32)), "Users", name)
	if _, err := os.Stat(folder); err != nil {
		return "", fmt.Errorf("finding the Windows user's folder for .wslconfig: %w", err)
	}
	return filepath.Join(folder, ".wslconfig"), nil
}

// addWSLSetting adds line to section in text, after the section's last
// setting, or as a new section at the end. It returns the text and what
// was added, or, when the section sets the key already, its value.
func addWSLSetting(text, section, line string) (updated, added, current string) {
	nl := newline(text)
	key, _, _ := strings.Cut(line, "=")
	lines := strings.SplitAfter(text, "\n")
	start, end := sectionLines(lines, section)
	if start < 0 {
		added = "[" + section + "]" + nl + line + nl
		return text + blankLineBefore(text, nl) + added, added, ""
	}
	at := start
	for i := start + 1; i < end; i++ {
		if k, v, ok := setting(lines[i]); ok {
			if strings.EqualFold(k, key) {
				return text, "", v
			}
			at = i
		}
	}
	if !strings.HasSuffix(lines[at], "\n") {
		lines[at] += nl
	}
	lines = slices.Insert(lines, at+1, line+nl)
	return strings.Join(lines, ""), line, ""
}

// removeWSLSetting takes a setting install added out of .wslconfig while it
// is as written: a section install added goes whole while nothing else is
// in it.
func (in *installer) removeWSLSetting(it Item) error {
	data, err := os.ReadFile(it.Path)
	if errors.Is(err, fs.ErrNotExist) {
		in.say("%s is gone already.", it.Path)
		return nil
	}
	if err != nil {
		return err
	}
	text := string(data)
	line := it.Content
	if header, rest, ok := strings.Cut(it.Content, "\n"); ok && strings.HasPrefix(header, "[") {
		line = strings.TrimSpace(rest)
		if i := strings.Index(text, it.Content); i >= 0 && (i == 0 || text[i-1] == '\n') && sectionEnds(text[i+len(it.Content):]) {
			before := text[:i]
			if nl := newline(text); strings.HasSuffix(before, nl+nl) {
				before = before[:len(before)-len(nl)]
			}
			return in.writeWSLConfig(it, line, before+text[i+len(it.Content):])
		}
	}
	lines := strings.SplitAfter(text, "\n")
	start, end := sectionLines(lines, it.Section)
	for i := start + 1; start >= 0 && i < end; i++ {
		if strings.TrimSpace(lines[i]) == line {
			return in.writeWSLConfig(it, line, strings.Join(slices.Delete(lines, i, i+1), ""))
		}
	}
	in.say("Kept [%s] of %s as it is: it has no %s as spiffa added it.", it.Section, it.Path, line)
	return nil
}

func (in *installer) writeWSLConfig(it Item, line, text string) error {
	return in.putBack(it, []byte(text), blank, fmt.Sprintf("Took %s out of [%s] of %s; that applies at the next WSL restart.", line, it.Section, it.Path))
}

// newline is the line ending text uses.
func newline(text string) string {
	if strings.Contains(text, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

// sectionLines are the index of section's header in lines, or -1, and of
// the line after the section.
func sectionLines(lines []string, section string) (start, end int) {
	start = -1
	for i, l := range lines {
		name, ok := header(l)
		switch {
		case !ok:
		case start >= 0:
			return start, i
		case strings.EqualFold(name, section):
			start = i
		}
	}
	return start, len(lines)
}

// sectionEnds tells whether rest, what follows a section, starts with
// another section or holds nothing but blank lines.
func sectionEnds(rest string) bool {
	for l := range strings.Lines(rest) {
		if strings.TrimSpace(l) == "" {
			continue
		}
		_, ok := header(l)
		return ok
	}
	return true
}

// header is the name of the section a line starts.
func header(line string) (string, bool) {
	t := strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
	if len(t) < 2 || t[0] != '[' || t[len(t)-1] != ']' {
		return "", false
	}
	return strings.TrimSpace(t[1 : len(t)-1]), true
}

// setting is the key and value a line sets.
func setting(line string) (key, value string, ok bool) {
	t := strings.TrimSpace(line)
	if t == "" || strings.ContainsRune("#;[", rune(t[0])) {
		return "", "", false
	}
	key, value, ok = strings.Cut(t, "=")
	return strings.TrimSpace(key), strings.TrimSpace(value), ok
}
