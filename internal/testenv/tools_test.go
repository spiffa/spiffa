package testenv

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// ended is a test that notes how Skipf or Fatalf ended it.
type ended struct {
	testing.TB
	skip, fatal string
}

func (e *ended) Helper() {}

func (e *ended) Skipf(format string, args ...any) {
	e.skip = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

func (e *ended) Fatalf(format string, args ...any) {
	e.fatal = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

// tool is Tool(name) for a test of its own, and how that test ended.
func tool(t *testing.T, name string) (path string, e *ended) {
	t.Helper()
	e = &ended{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		path = Tool(e, name)
	}()
	<-done
	return path, e
}

// Tool finds a program by its SPIFFA_ setting, else on the PATH. A missing
// one skips the test, and fails it where every tool is required; so does a
// setting that names no program, which the PATH does not stand in for.
func TestTool(t *testing.T) {
	dir := t.TempDir()
	onPath := FakeProgram(t, dir, "fancytool")
	set := FakeProgram(t, t.TempDir(), "another")
	t.Setenv("PATH", dir)
	t.Setenv("SPIFFA_FANCYTOOL", "")
	t.Setenv("SPIFFA_REQUIRE_TOOLS", "")
	if path, e := tool(t, "fancytool"); path != onPath || e.skip+e.fatal != "" {
		t.Errorf("a tool on the PATH = %q (skip %q, fatal %q), want %s", path, e.skip, e.fatal, onPath)
	}
	t.Setenv("SPIFFA_FANCYTOOL", set)
	if path, e := tool(t, "fancytool"); path != set || e.skip+e.fatal != "" {
		t.Errorf("a tool SPIFFA_FANCYTOOL names = %q (skip %q, fatal %q), want %s", path, e.skip, e.fatal, set)
	}

	for _, missing := range []struct{ what, setting, path string }{
		{"on no PATH", "", t.TempDir()},
		{"its setting does not find", filepath.Join(dir, "gone"), dir},
	} {
		t.Setenv("SPIFFA_FANCYTOOL", missing.setting)
		t.Setenv("PATH", missing.path)
		t.Setenv("SPIFFA_REQUIRE_TOOLS", "")
		if path, e := tool(t, "fancytool"); path != "" || !strings.HasPrefix(e.skip, "no fancytool: ") || e.fatal != "" {
			t.Errorf("a tool %s = %q (skip %q, fatal %q), want the test skipped", missing.what, path, e.skip, e.fatal)
		}
		t.Setenv("SPIFFA_REQUIRE_TOOLS", "1")
		if path, e := tool(t, "fancytool"); path != "" || !strings.HasPrefix(e.fatal, "no fancytool, ") || e.skip != "" {
			t.Errorf("a required tool %s = %q (skip %q, fatal %q), want the test failed", missing.what, path, e.skip, e.fatal)
		}
	}
}
