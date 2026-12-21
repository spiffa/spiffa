package cloudflared

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The pin names, for every target Spiffa is built for and no other, the
// release's file for it, and has the form GitHub and Cloudflare give one.
// Whether it is true, make cloudflared-pin asks them.
func TestPin(t *testing.T) {
	if !regexp.MustCompile(`^20\d\d\.([1-9]|1[0-2])\.\d+$`).MatchString(Version) {
		t.Errorf("version %q", Version)
	}
	targets := slices.Sorted(maps.Keys(Assets()))
	if want := []string{"darwin/amd64", "darwin/arm64", "linux/amd64", "linux/arm64", "windows/amd64"}; !slices.Equal(targets, want) {
		t.Fatalf("assets for %v, want %v", targets, want)
	}
	seen := map[string]string{} // by SHA-256
	for _, target := range targets {
		a := assets[target]
		name := "cloudflared-" + strings.ReplaceAll(target, "/", "-")
		files := map[string]File{"file": a.File}
		switch {
		case strings.HasPrefix(target, "windows/"):
			name += ".exe"
		case strings.HasPrefix(target, "darwin/"):
			name += ".tgz"
			if a.Program == nil {
				t.Errorf("%s: an archive without its program", target)
				continue
			}
			files["program"] = *a.Program
		}
		if a.Name != name || (a.Program != nil) != strings.HasSuffix(name, ".tgz") {
			t.Errorf("%s: %+v, want the file %s", target, a, name)
		}
		for what, f := range files {
			if f.Size < 10<<20 || f.Size > 100<<20 {
				t.Errorf("%s: a %s of %d bytes", target, what, f.Size)
			}
			if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(f.SHA256) {
				t.Errorf("%s: the SHA-256 of its %s is %q", target, what, f.SHA256)
			}
			if other, ok := seen[f.SHA256]; ok {
				t.Errorf("%s: its %s has the SHA-256 of the %s", target, what, other)
			}
			seen[f.SHA256] = what + " for " + target
		}
	}
}
