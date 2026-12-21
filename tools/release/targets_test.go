package main

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// recipe returns the Makefile's recipe for target, a line each without its tab.
func recipe(t *testing.T, makefile, target string) []string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(target) + `:.*\n((?:\t.*\n)+)`).FindStringSubmatch(makefile)
	if m == nil {
		t.Fatalf("the Makefile has no recipe for %s", target)
	}
	return strings.Split(strings.ReplaceAll(strings.Trim(m[1], "\t\n"), "\n\t", "\n"), "\n")
}

func readMakefile(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// make dist builds exactly the binaries that the .dmg and the .exe carry and
// verify looks for: there is none for Linux, which has no release file.
func TestReleaseTargets(t *testing.T) {
	makefile := readMakefile(t)
	m := regexp.MustCompile(`(?m)^TARGETS\s*:=\s*(.*)$`).FindStringSubmatch(makefile)
	if m == nil {
		t.Fatal("the Makefile has no TARGETS line")
	}
	got := strings.Fields(m[1])
	if want := []string{"darwin/amd64", "darwin/arm64", "windows/amd64"}; !slices.Equal(got, want) {
		t.Errorf("make dist builds %v, want %v", got, want)
	}
	var checked []string
	for _, target := range cliTargets {
		checked = append(checked, target.os+"/"+target.arch)
	}
	if !slices.Equal(got, checked) {
		t.Errorf("make dist builds %v, and verify looks for %v", got, checked)
	}
}

// make release-check takes the release workflow's steps in their order.
func TestReleaseCheckRehearsesTheRelease(t *testing.T) {
	makefile := readMakefile(t)
	lines := recipe(t, makefile, "release-check")
	last := -1
	for _, step := range []string{
		"go run ./tools/release preflight --version $(VERSION)",
		"go run ./tools/release notes $(VERSION)",
		"go test ./tools/release/",
		" dist",
		"go run ./tools/release verify --version $(VERSION) --cli dist",
	} {
		at := slices.IndexFunc(lines, func(line string) bool { return strings.HasSuffix(line, step) })
		if at <= last {
			t.Errorf("release-check runs %q at line %d of its recipe, want it after line %d:\n%s", step, at, last, strings.Join(lines, "\n"))
		}
		last = at
	}
	if !regexp.MustCompile(`(?m)^release-check: page$`).MatchString(makefile) {
		t.Error("release-check does not build the page first")
	}
}
