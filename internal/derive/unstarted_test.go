package derive

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/testenv"
)

// lacksLibrary is a program of this system, by the name name, that the
// system's loader does not start for want of a library: one of its own whose
// C library is named as none is.
func lacksLibrary(t *testing.T, name string) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("it takes a library from a Linux program")
	}
	program, err := exec.LookPath("true")
	if err != nil {
		t.Skip(err)
	}
	data, err := os.ReadFile(program)
	if err != nil {
		t.Fatal(err)
	}
	library := []byte("libc.so.6\x00")
	if !bytes.Contains(data, library) {
		t.Skipf("%s needs no C library", program)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, bytes.ReplaceAll(data, library, []byte("gone.so.6\x00")), 0o755); err != nil {
		t.Fatal(err)
	}
	if said, err := exec.Command(path).CombinedOutput(); err == nil || !bytes.Contains(said, []byte("gone.so.6")) {
		t.Fatalf("the program starts all the same: %v, %s", err, said)
	}
	return path
}

// without is a folder of the derive tools like the checkout's, but for what
// left tells of their packages, by its path in node_modules.
func without(t *testing.T, left func(path string) bool) string {
	t.Helper()
	dir := t.TempDir()
	tools, err := filepath.Glob(filepath.Join(derivetest.Dir(), "*.*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range tools {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(path)), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	modules := filepath.Join(derivetest.Dir(), "node_modules")
	if modules, err = links.Resolve(modules); err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(modules, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(modules, path)
		if err != nil {
			return err
		}
		to := filepath.Join(dir, "node_modules", rel)
		switch {
		case left(filepath.ToSlash(rel)):
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case d.IsDir():
			return os.MkdirAll(to, 0o755)
		case !d.Type().IsRegular():
			return nil
		}
		if err := os.Link(path, to); err == nil {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(to, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	// installed after its lock file, as npm leaves it
	now := time.Now()
	if err := os.Chtimes(filepath.Join(dir, "node_modules", ".package-lock.json"), now, now); err != nil {
		t.Fatal(err)
	}
	return dir
}

// glbOf is a GLB with the JSON text and nothing else.
func glbOf(text string) string {
	text += strings.Repeat(" ", (4-len(text)%4)%4)
	b := []byte("glTF")
	for _, n := range []int{2, 20 + len(text), len(text), 0x4e4f534a} {
		b = binary.LittleEndian.AppendUint32(b, uint32(n))
	}
	return string(b) + text
}

// A tool that cannot start is what failed, not the file, however it failed:
// here each is taken away for real, the browser as another program's update
// takes it from the cache it shares. What failed for it is recorded under the
// stamp of no tools, and the next server, whose tools have the same stamp as
// before, makes it. What a tool that runs says of a file stays the file's
// failure, also when the file's own words read like those of a tool that is
// missing.
func TestAToolThatCannotStartIsTheToolsFailure(t *testing.T) {
	picture, err := json.Marshal(Picture{Slug: "hero", N: 1, Role: "model", Size: "64x64"})
	if err != nil {
		t.Fatal(err)
	}
	gone := func(t *testing.T) string { return filepath.Join(t.TempDir(), "gone") }
	const lacks = "the headless Chromium needs system libraries that are not installed, such as gone.so.6: run sudo "
	words := "Cannot find module 'x': ERR_MODULE_NOT_FOUND, Could not load the \\\"sharp\\\" module, browserType.launch: the headless Chromium is not installed"
	for name, c := range map[string]struct {
		recipe string
		params json.RawMessage
		source string
		broken func(t *testing.T, tools *Tools)
		// tools tells that it is the tools' failure, and says what its error
		// has in it.
		tools bool
		says  string
	}{
		"Node.js gone": {StatsRecipe, nil, "glTF", func(t *testing.T, tools *Tools) { tools.Node = gone(t) }, true, "executable file not found"},
		"Node.js without a library": {StatsRecipe, nil, "glTF", func(t *testing.T, tools *Tools) { tools.Node = lacksLibrary(t, "node") }, true,
			"gone.so.6"},
		"sharp without its program": {ThumbRecipe, nil, "no picture", func(t *testing.T, tools *Tools) {
			tools.DeriveDir = without(t, func(path string) bool { return strings.HasPrefix(path, "@img/sharp-") })
		}, true, "sharp"},
		"a package gone": {StatsRecipe, nil, "glTF", func(t *testing.T, tools *Tools) {
			tools.DeriveDir = without(t, func(path string) bool { return path == "meshoptimizer" })
		}, true, "meshoptimizer"},
		"a browser gone from Playwright's cache": {ModelThumbRecipe, picture, "glTF", func(t *testing.T, tools *Tools) {
			tools.Chromium = ""
			t.Setenv("PLAYWRIGHT_BROWSERS_PATH", t.TempDir())
		}, true, "the headless Chromium is not installed"},
		"a browser gone from its place": {ModelThumbRecipe, picture, "glTF", func(t *testing.T, tools *Tools) { tools.Chromium = gone(t) }, true, "gone"},
		"a browser without a library": {ModelThumbRecipe, picture, "glTF", func(t *testing.T, tools *Tools) {
			tools.Chromium = lacksLibrary(t, "chrome-headless-shell")
		}, true, lacks},
		"ffprobe without a library": {MediaStatsRecipe, nil, "no video", func(t *testing.T, tools *Tools) { tools.FFprobe = lacksLibrary(t, "ffprobe") }, true,
			"gone.so.6"},
		"ffmpeg without a library": {AudioPeaksRecipe, nil, sound(t), func(t *testing.T, tools *Tools) { tools.FFmpeg = lacksLibrary(t, "ffmpeg") }, true,
			"gone.so.6"},

		"no GLB":                {StatsRecipe, nil, "glTF", nil, false, "not a GLB"},
		"a GLB with such words": {StatsRecipe, nil, glbOf(`{"asset": {"version": "2.0"}, "extensionsUsed": ["` + words + `"], "extensionsRequired": ["` + words + `"]}`), nil, false, "Cannot find module 'x'"},
		"no picture":            {ThumbRecipe, nil, "no picture", nil, false, "unsupported image format"},
		"no video":              {MediaStatsRecipe, nil, "no video", nil, false, "Invalid data"},
		"a page that the browser cannot open": {ModelThumbRecipe, picture, "glTF", func(t *testing.T, tools *Tools) {
			tools.Chromium, tools.Port = derivetest.HeadlessShell(t), 1
		}, false, "ERR_UNSAFE_PORT"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			tools := checkoutTools(t)
			recipe := recipeNamed(t, c.recipe)
			tools.TmpDir = files.TmpDir(h.dir)
			if strings.HasPrefix(c.recipe, "media") || strings.HasPrefix(c.recipe, "audio") {
				derivetest.MediaFixtures(t) // ffmpeg's are there, or the test is skipped
			}
			before := tools.StampOf(recipe.Lane)
			if c.broken != nil {
				c.broken(t, &tools)
			}
			q := New(h.st, h.fs, tools, recipe)
			d := request(t, q, Request{Source: h.source(t, c.source), Recipe: c.recipe, Params: c.params})
			stop := start(t, q)
			derivetest.EventuallyIn(t, time.Minute, "it to fail", func() bool { return h.stateOf(d.DerivativeKey) == "failed" })
			if now, err := q.Making(t.Context()); err != nil || !now.Begun || now.Queued != 0 || (now.Wanting == 1) != c.tools {
				t.Errorf("the queue says %+v, %v", now, err)
			}
			stop()
			want := before
			if c.tools {
				want = "none"
			}
			got := h.derivative(t, d.DerivativeKey)
			if got.ToolVersion != want || got.Attempts != 1 || !strings.Contains(got.Error, c.says) {
				t.Errorf("it is recorded under %q after %d attempts, want %q after one, with %q in: %s", got.ToolVersion, got.Attempts, want, c.says, got.Error)
			}

			next := New(h.st, h.fs, tools, Recipe{Name: recipe.Name, Rev: recipe.Rev, Lane: recipe.Lane, Timeout: time.Minute,
				Run: func(_ context.Context, j Job) (Result, error) { return output(j, "made") }})
			start(t, next)
			derivetest.Eventually(t, "the queue to begin", func() bool { now, _ := next.Making(t.Context()); return now.Begun })
			if !c.tools {
				if now, err := next.Making(t.Context()); err != nil || now.Again != 0 || h.stateOf(d.DerivativeKey) != "failed" {
					t.Errorf("a file that a tool refused is tried again by each server: %+v, %v", now, err)
				}
				return
			}
			derivetest.Eventually(t, "it to be made", func() bool { return h.stateOf(d.DerivativeKey) == "done" })
			if now, err := next.Making(t.Context()); err != nil || now.Again != 1 || now.Queued != 0 || now.Wanting != 0 {
				t.Errorf("the next queue says %+v, %v; want one queued again", now, err)
			}
		})
	}
}

// Spiffa capture says which library the browser lacks, and what installs it,
// as spiffa doctor does.
func TestCaptureNamesTheLibraryTheBrowserLacks(t *testing.T) {
	tools := checkoutTools(t)
	plan, err := json.Marshal(map[string]any{"url": "http://127.0.0.1:1/p/-/a/hero/v/1?capture=1&size=64x64", "slug": "hero", "n": 1, "timeoutMs": 20000,
		"shots": []map[string]string{{"name": "a", "out": filepath.Join(t.TempDir(), "a.png")}}, "chromium": lacksLibrary(t, "chrome-headless-shell")})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), tools.Node, filepath.Join(tools.DeriveDir, "capture.mjs"))
	cmd.Stdin = bytes.NewReader(plan)
	said, err := cmd.CombinedOutput()
	if want := "capture: the headless Chromium needs system libraries that are not installed, such as gone.so.6: run sudo "; err == nil || !strings.HasPrefix(string(said), want) {
		t.Errorf("capture: %v, and says %q, want %q", err, said, want)
	}
}

// What kept the browser from its work is told, and not what its end then failed
// at: its folder cannot be removed here, as on Windows while something in it is
// still open.
func TestCaptureTellsTheFirstFailure(t *testing.T) {
	testenv.SkipOnWindows(t, "the browser is a shell script")
	tools := checkoutTools(t)
	browser := filepath.Join(t.TempDir(), "browser")
	folder := filepath.Join(t.TempDir(), "its folder")
	script := `#!/bin/sh
for arg; do case "$arg" in --user-data-dir=*) folder=${arg#--user-data-dir=};; esac; done
echo "$folder" > "` + folder + `"
mkdir "$folder/kept" && echo > "$folder/kept/file" && chmod 555 "$folder/kept"
echo "$0: error while loading shared libraries: gone.so.6: cannot open shared object file" >&2
exit 127
`
	if err := os.WriteFile(browser, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if at, err := os.ReadFile(folder); err == nil {
			_ = RemoveAll(strings.TrimSpace(string(at)))
		}
	})
	plan, err := json.Marshal(map[string]any{"url": "http://127.0.0.1:1/p/-/a/hero/v/1?capture=1&size=64x64", "slug": "hero", "n": 1, "timeoutMs": 20000,
		"shots": []map[string]string{{"name": "a", "out": filepath.Join(t.TempDir(), "a.png")}}, "chromium": browser})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), tools.Node, filepath.Join(tools.DeriveDir, "capture.mjs"))
	cmd.Stdin = bytes.NewReader(plan)
	said, err := cmd.CombinedOutput()
	if err == nil || !strings.HasPrefix(string(said), "capture: the headless Chromium needs system libraries") || strings.Count(string(said), "\n") != 1 {
		t.Errorf("capture: %v, and says %q, want what kept the browser from starting, alone", err, said)
	}
}

// sound is a second of silence as a WAV file.
func sound(t *testing.T) string {
	t.Helper()
	const rate = 8000
	b := []byte("RIFF")
	b = binary.LittleEndian.AppendUint32(b, 36+2*rate)
	b = append(b, "WAVEfmt "...)
	b = binary.LittleEndian.AppendUint32(b, 16)
	for _, n := range []uint16{1, 1} {
		b = binary.LittleEndian.AppendUint16(b, n)
	}
	b = binary.LittleEndian.AppendUint32(b, rate)
	b = binary.LittleEndian.AppendUint32(b, 2*rate)
	b = binary.LittleEndian.AppendUint16(b, 2)
	b = binary.LittleEndian.AppendUint16(b, 16)
	b = append(b, "data"...)
	b = binary.LittleEndian.AppendUint32(b, 2*rate)
	return string(append(b, make([]byte, 2*rate)...))
}
