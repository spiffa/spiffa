package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

// fakeDist is what a release and make dist leave, by file name, for a test
// to break.
type fakeDist struct {
	release map[string]string
	cli     map[string]string
	built   map[string]*debug.BuildInfo // of the files in cli; nil for one that is no Go program
	page    string
	lock    string
}

// dmg ends as a disk image does, in a trailer of 512 bytes that starts with koly.
func dmg(content string) string { return content + "koly" + strings.Repeat("\x00", 508) }

func builtFor(os, arch string) *debug.BuildInfo {
	return &debug.BuildInfo{Settings: []debug.BuildSetting{
		{Key: "-trimpath", Value: "true"}, {Key: "CGO_ENABLED", Value: "0"}, {Key: "GOARCH", Value: arch}, {Key: "GOOS", Value: os},
	}}
}

func sumLine(content, name string) string {
	return fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(content)), name)
}

// writeDist writes a release folder of version and the CLI builds, which
// verify finds nothing wrong with but for what edit does to them, and returns
// what to verify.
func writeDist(t *testing.T, version string, edit func(*fakeDist)) verifyOptions {
	t.Helper()
	page, lock := "<!doctype html><title>the page</title>", `{"name":"the tools' packages"}`
	image, setup := "Spiffa_"+version+"_universal.dmg", "Spiffa_"+version+"_x64-setup.exe"
	d := &fakeDist{
		release: map[string]string{image: dmg("the app"), setup: "MZ the installer"},
		cli:     map[string]string{},
		built:   map[string]*debug.BuildInfo{},
		page:    page,
		lock:    lock,
	}
	d.release["SHA256SUMS"] = sumLine(d.release[image], image) + sumLine(d.release[setup], setup)
	for name, target := range map[string][2]string{
		"spiffa-darwin-amd64":      {"darwin", "amd64"},
		"spiffa-darwin-arm64":      {"darwin", "arm64"},
		"spiffa-windows-amd64.exe": {"windows", "amd64"},
	} {
		d.cli[name] = "code " + page + " more " + lock + " end"
		d.built[name] = builtFor(target[0], target[1])
	}
	if edit != nil {
		edit(d)
	}

	dir := t.TempDir()
	write := func(path, content string) string {
		path = filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for name, content := range d.release {
		write("release/"+name, content)
	}
	for name, content := range d.cli {
		write("cli/"+name, content)
	}
	return verifyOptions{
		Dir: filepath.Join(dir, "release"), CLIDir: filepath.Join(dir, "cli"), Version: version, MacOS: true,
		Page: write("index.html", d.page), Lock: write("package-lock.json", d.lock),
		BuildInfo: func(path string) (*debug.BuildInfo, error) {
			if info := d.built[filepath.Base(path)]; info != nil {
				return info, nil
			}
			return nil, errors.New("not a Go executable")
		},
	}
}
