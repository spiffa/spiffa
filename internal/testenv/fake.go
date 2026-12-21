// Package testenv holds what tests need on every OS: fake programs made of
// the test binary itself, in place of shell scripts that only a POSIX shell
// runs, and the skips of tests that cannot run on Windows.
package testenv

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Dispatch runs a fake program in place of the tests: when this program's
// file name, without .exe, is a key of fakes, it runs that fake with the
// program's arguments and exits with its status. Otherwise it returns, and
// the tests run. Call it first in TestMain, before m.Run.
//
// A fake is this test binary under the fake's name, made by FakeProgram.
// Built with -race, a program waits a second before it exits, for the race
// detector's reports to be written; so that the fakes the tests start end
// at once, Dispatch adds atexit_sleep_ms=0 to GORACE when it does not name
// that option.
func Dispatch(fakes map[string]func(args []string) int) {
	name := filepath.Base(os.Args[0])
	if ext := filepath.Ext(name); strings.EqualFold(ext, ".exe") {
		name = strings.TrimSuffix(name, ext)
	}
	if fake, ok := fakes[name]; ok {
		os.Exit(fake(os.Args[1:]))
	}
	if race := os.Getenv("GORACE"); !strings.Contains(race, "atexit_sleep_ms") {
		_ = os.Setenv("GORACE", strings.TrimSpace(race+" atexit_sleep_ms=0"))
	}
}

// FakeProgram puts this test binary at dir/name (name.exe on Windows), for
// Dispatch to run as the fake of that name, and returns its path. It is a
// hard link, or a copy where dir cannot hold one. A program an earlier call
// put there is taken as it is.
func FakeProgram(t testing.TB, dir, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("the test binary: %v", err)
	}
	err = os.Link(self, path)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return path
	}
	if err := copyProgram(self, path); err != nil {
		t.Fatalf("fake program %s: %v", name, err)
	}
	return path
}

// copyProgram copies the program src to dst, through a file beside dst, so
// that no one runs a half-written program.
func copyProgram(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), filepath.Base(dst)+".*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), dst); err != nil {
		if _, statErr := os.Stat(dst); statErr == nil {
			// another test put it there first, and may be running it
			_ = os.Remove(tmp.Name())
			return nil
		}
		return err
	}
	return nil
}

// SkipOnWindows skips the test on Windows, saying why; elsewhere it does
// nothing.
func SkipOnWindows(t testing.TB, why string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("windows: " + why)
	}
}
