package opener

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/testenv"
)

// TestMain lets the test binary stand in for an opener.
func TestMain(m *testing.M) {
	testenv.Dispatch(map[string]func(args []string) int{
		// opens notes the address it is given, and fails notes nothing
		"opens": func(args []string) int {
			if os.WriteFile(args[0], []byte(args[1]), 0o644) != nil {
				return 1
			}
			return 0
		},
		"fails": func([]string) int { return 3 },
		// stays is an opener that is the browser itself: it runs on, and
		// notes the address only once the caller has stopped waiting
		"stays": func(args []string) int {
			time.Sleep(time.Second)
			return map[bool]int{true: 0, false: 1}[os.WriteFile(args[0], []byte(args[1]), 0o644) == nil]
		},
	})
	os.Exit(m.Run())
}

func TestOpenCommandPerOS(t *testing.T) {
	const url = "http://127.0.0.1:7531/p/repo/a/x/v/2?from=ab&to=cd#1"
	has := func(programs ...string) func(string) (string, error) {
		return func(name string) (string, error) {
			if slices.Contains(programs, name) {
				return "/usr/bin/" + name, nil
			}
			return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
		}
	}
	for _, c := range []struct {
		what, goos string
		wsl        bool
		lookPath   func(string) (string, error)
		system32   string
		want       []string
	}{
		{"Linux", "linux", false, has("xdg-open", "wslview"), "", []string{"xdg-open", url}},
		{"WSL with wslview", "linux", true, has("xdg-open", "wslview"), "/mnt/c/Windows/System32", []string{"wslview", url}},
		{"WSL", "linux", true, has("xdg-open"), "/mnt/c/Windows/System32", []string{"/mnt/c/Windows/System32/rundll32.exe", "url.dll,FileProtocolHandler", url}},
		{"WSL that cannot reach Windows", "linux", true, has("xdg-open"), "", []string{"xdg-open", url}},
		{"macOS", "darwin", false, has("open"), "", []string{"open", url}},
		{"Windows", "windows", false, has(), `C:\Windows\System32`, []string{`C:\Windows\System32\rundll32.exe`, "url.dll,FileProtocolHandler", url}},
		{"Linux without an opener", "linux", false, has(), "", nil},
		{"Windows without its folder", "windows", false, has(), "", nil},
	} {
		name, args, err := command(c.goos, c.wsl, c.lookPath, c.system32, url)
		if c.want == nil {
			if err == nil {
				t.Errorf("%s: %s %q, want an error", c.what, name, args)
			}
			continue
		}
		if got := append([]string{name}, args...); err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, %v; want %q", c.what, got, err, c.want)
		}
	}
}

// wslview hands the address to a PowerShell, in quotes, and rundll32 to
// whatever Windows has registered for it: only a web address of the
// characters that are nothing to either is opened, on any system.
func TestOpenRefusesOtherAddresses(t *testing.T) {
	found := func(name string) (string, error) { return "/usr/bin/" + name, nil }
	const base = "http://127.0.0.1:7531/"
	for _, system := range []struct {
		goos string
		wsl  bool
	}{{"linux", false}, {"linux", true}, {"darwin", false}, {"windows", false}} {
		for _, url := range []string{
			base + "a/x';calc;'", base + `a/x"`, base + "a/$(calc)", base + "a/`calc`", base + "a/x y", base + "a/x\ny", base + "a/|calc", base + "a/ä",
			base + `a\x`, base + "a/<x>", base + "a/{x}", base + "a/^x", "file:///etc/passwd", "spiffa://a/x", "javascript:alert(1)", "calc.exe",
			"-a Calculator", " " + base, base + "\n", "http://", "",
		} {
			if name, args, err := command(system.goos, system.wsl, found, "/mnt/c/Windows/System32", url); err == nil || name != "" {
				t.Errorf("%s (WSL %v) opens %q with %s %q, want it refused", system.goos, system.wsl, url, name, args)
			}
		}
		for _, url := range []string{base, base + "p/-/a/tools/feat-x/v/2?from=0123abc&to=f00#1", base + "a/char-06/v/3#t-1a2b3c4d", base + "a/x%20y?view=a,b;c~d+e[1]@2",
			"https://reviews.example.com/devices"} {
			if _, args, err := command(system.goos, system.wsl, found, "/mnt/c/Windows/System32", url); err != nil || args[len(args)-1] != url {
				t.Errorf("%s (WSL %v) given %q: %q, %v; want it opened", system.goos, system.wsl, url, args, err)
			}
		}
	}
}

// The opener's failure is told; one that runs on is left running, as it may
// be the browser itself.
func TestRunTellsTheOpenersFailure(t *testing.T) {
	dir := t.TempDir()
	start := func(ctx context.Context, wait time.Duration, fake, note string) error {
		return run(ctx, wait, testenv.FakeProgram(t, dir, fake), filepath.Join(dir, note), "http://x/")
	}
	noted := func(note string) bool {
		got, _ := os.ReadFile(filepath.Join(dir, note))
		return string(got) == "http://x/"
	}
	if err := start(t.Context(), time.Minute, "opens", "opened"); err != nil || !noted("opened") {
		t.Errorf("an opener that opens: %v, given the address %v", err, noted("opened"))
	}
	if err := start(t.Context(), time.Minute, "fails", "failed"); err == nil || !strings.Contains(err.Error(), "fails") || !strings.Contains(err.Error(), "exit status 3") {
		t.Errorf("an opener that fails: %v, want its name and status", err)
	}

	if err := start(t.Context(), 10*time.Millisecond, "stays", "late"); err != nil {
		t.Errorf("an opener that runs on: %v, want it taken as opened", err)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if err := start(ended, time.Minute, "stays", "later"); !errors.Is(err, context.Canceled) {
		t.Errorf("a canceled wait: %v", err)
	}
	for _, note := range []string{"late", "later"} {
		for until := time.Now().Add(15 * time.Second); !noted(note); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(until) {
				t.Fatalf("the opener that was to note %s was stopped", note)
			}
		}
	}
}
