package testenv

import (
	"cmp"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Tool is the path of a program the test runs, such as ffmpeg: the one
// SPIFFA_FFMPEG names, the setting Spiffa itself reads, else the one on the
// PATH. Without it the test is skipped; with SPIFFA_REQUIRE_TOOLS=1, which
// make check sets, it fails, so that a check never passes by skipping.
func Tool(t testing.TB, name string) string {
	t.Helper()
	path, err := exec.LookPath(cmp.Or(os.Getenv("SPIFFA_"+strings.ToUpper(name)), name))
	if err == nil {
		return path
	}
	if os.Getenv("SPIFFA_REQUIRE_TOOLS") == "1" {
		t.Fatalf("no %s, which SPIFFA_REQUIRE_TOOLS=1 requires: %v", name, err)
	}
	t.Skipf("no %s: %v", name, err)
	return ""
}
