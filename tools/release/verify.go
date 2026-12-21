package main

import (
	"bytes"
	"crypto/sha256"
	"debug/buildinfo"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
)

// cliTargets are the systems whose CLI the two bundles carry, each in the
// file make dist writes for it.
var cliTargets = []struct{ os, arch, file string }{
	{"darwin", "amd64", "spiffa-darwin-amd64"},
	{"darwin", "arm64", "spiffa-darwin-arm64"},
	{"windows", "amd64", "spiffa-windows-amd64.exe"},
}

type verifyOptions struct {
	Dir     string // a release's files, when not ""
	CLIDir  string // the binaries make dist built, when not ""
	Version string
	MacOS   bool // the release has the .dmg

	// what each binary must hold: the page that was built, and the lock
	// file of the thumbnail tools
	Page, Lock string

	BuildInfo func(path string) (*debug.BuildInfo, error) // buildinfo.ReadFile unless set
}

// verify tells everything that is wrong with the files of a release. It
// cannot see the CLI inside the .dmg and the .exe, which are compressed, nor
// a binary's version, which -trimpath keeps out of Go's build info: those
// are for a run of the CLI, on its own system.
func verify(o verifyOptions) []error {
	var wrong []error
	if o.CLIDir != "" {
		wrong = append(wrong, verifyCLI(o)...)
	}
	if o.Dir != "" {
		wrong = append(wrong, verifyRelease(o.Dir, o.Version, o.MacOS)...)
	}
	return wrong
}

// verifyCLI checks the binaries of cliTargets and leaves every other file
// there alone: make binary writes this machine's own beside them.
func verifyCLI(o verifyOptions) []error {
	var wrong []error
	page, err := content(o.Page)
	if err != nil {
		return []error{fmt.Errorf("the page to look for: %w (make page builds it)", err)}
	}
	lock, err := content(o.Lock)
	if err != nil {
		return []error{fmt.Errorf("the tools' lock file to look for: %w", err)}
	}
	read := o.BuildInfo
	if read == nil {
		read = buildinfo.ReadFile
	}
	for _, target := range cliTargets {
		path := filepath.Join(o.CLIDir, target.file)
		program, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			wrong = append(wrong, fmt.Errorf("%s is missing", target.file))
			continue
		}
		if err != nil {
			wrong = append(wrong, err)
			continue
		}
		if info, err := read(path); err != nil {
			wrong = append(wrong, fmt.Errorf("%s: no Go build info: %w", target.file, err))
		} else {
			b := builtAs(info)
			if b.os != target.os || b.arch != target.arch {
				wrong = append(wrong, fmt.Errorf("%s is built for %s/%s", target.file, b.os, b.arch))
			}
			if b.cgo != "0" {
				wrong = append(wrong, fmt.Errorf("%s was built with CGO_ENABLED=%s", target.file, b.cgo))
			}
		}
		if !bytes.Contains(program, page) {
			wrong = append(wrong, fmt.Errorf("%s does not embed web/dist/index.html", target.file))
		}
		if !bytes.Contains(program, lock) {
			wrong = append(wrong, fmt.Errorf("%s does not embed derive/package-lock.json", target.file))
		}
	}
	return wrong
}

// build is what a binary was built for, and its CGO_ENABLED.
type build struct{ os, arch, cgo string }

func builtAs(info *debug.BuildInfo) build {
	var b build
	for _, s := range info.Settings {
		switch s.Key {
		case "GOOS":
			b.os = s.Value
		case "GOARCH":
			b.arch = s.Value
		case "CGO_ENABLED":
			b.cgo = s.Value
		}
	}
	return b
}

// content reads a file that must hold something: every file holds nothing.
func content(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err == nil && len(b) == 0 {
		err = fmt.Errorf("%s is empty", path)
	}
	return b, err
}

// verifyRelease checks that dir holds the files of a release of version and
// nothing else, each of them whole.
func verifyRelease(dir, version string, macos bool) []error {
	names, err := namesIn(dir)
	if err != nil {
		return []error{err}
	}
	wrong := checkNames(version, macos, names)
	files := map[string][]byte{}
	for _, name := range releaseFiles(version, macos) {
		if !slices.Contains(names, name) {
			continue // told above
		}
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			wrong = append(wrong, err)
			continue
		}
		files[name] = b
		switch ext := filepath.Ext(name); {
		case len(b) == 0:
			wrong = append(wrong, fmt.Errorf("%s is empty", name))
		case ext == ".exe" && !bytes.HasPrefix(b, []byte("MZ")):
			wrong = append(wrong, fmt.Errorf("%s is not a Windows program", name))
		case ext == ".dmg" && (len(b) < 512 || !bytes.HasPrefix(b[len(b)-512:], []byte("koly"))):
			// a disk image ends in a trailer of 512 bytes, which starts so
			wrong = append(wrong, fmt.Errorf("%s is not a whole disk image", name))
		}
	}
	if sums, ok := files[sumsFile]; ok {
		delete(files, sumsFile)
		wrong = append(wrong, verifySums(string(sums), files)...)
	}
	return wrong
}

var sumsLine = regexp.MustCompile(`^([0-9a-f]{64})  (\S+)$`)

// verifySums checks SHA256SUMS, as sha256sum writes it, against the files it
// is to list.
func verifySums(sums string, files map[string][]byte) []error {
	var wrong []error
	listed := map[string]bool{}
	for line := range strings.Lines(sums) {
		line = strings.TrimSuffix(line, "\n")
		m := sumsLine.FindStringSubmatch(line)
		if m == nil {
			wrong = append(wrong, fmt.Errorf("SHA256SUMS: %q is not a line of sha256sum's", line))
			continue
		}
		sum, name := m[1], m[2]
		file, ok := files[name]
		switch {
		case listed[name]:
			wrong = append(wrong, fmt.Errorf("SHA256SUMS lists %s twice", name))
		case !ok:
			wrong = append(wrong, fmt.Errorf("SHA256SUMS lists %s, which is not there", name))
		case fmt.Sprintf("%x", sha256.Sum256(file)) != sum:
			wrong = append(wrong, fmt.Errorf("SHA256SUMS: %s does not match", name))
		}
		listed[name] = true
	}
	for name := range files {
		if !listed[name] {
			wrong = append(wrong, fmt.Errorf("SHA256SUMS does not list %s", name))
		}
	}
	return wrong
}
