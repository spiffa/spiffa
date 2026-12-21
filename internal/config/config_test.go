package config

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/layout"
	"github.com/spiffa/spiffa/internal/testenv"
)

// With SPIFFA_ROOTS unset no folder is every project's: a project publishes
// from its own folders only.
func TestNoRootsByDefault(t *testing.T) {
	t.Setenv("SPIFFA_HOME", t.TempDir())
	t.Setenv("SPIFFA_ROOTS", "")
	cfg, err := Load("test")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Roots != nil {
		t.Fatalf("the roots with SPIFFA_ROOTS unset = %v, want none", cfg.Roots)
	}
}

// The folders of SPIFFA_ROOTS are separated as a PATH's are: by a colon on
// Unix and a semicolon on Windows, whose folders have a colon of their own.
func TestRootsUseTheListSeparator(t *testing.T) {
	t.Setenv("SPIFFA_HOME", t.TempDir())
	const sep = string(os.PathListSeparator)
	art, repo := filepath.Join(t.TempDir(), "art"), filepath.Join(t.TempDir(), "my repo")
	t.Setenv("SPIFFA_ROOTS", art+string(filepath.Separator)+sep+repo+sep+sep)
	cfg, err := Load("test")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{art, repo}; !slices.Equal(cfg.Roots, want) {
		t.Fatalf("SPIFFA_ROOTS roots = %v, want %v", cfg.Roots, want)
	}

	for _, roots := range []string{sep, sep + sep + sep} {
		t.Setenv("SPIFFA_ROOTS", roots)
		if _, err := Load("test"); err == nil || err.Error() != "SPIFFA_ROOTS names no folders" {
			t.Fatalf("SPIFFA_ROOTS %q: %v, want SPIFFA_ROOTS names no folders", roots, err)
		}
	}

	t.Setenv("SPIFFA_ROOTS", art+sep+"art")
	if _, err := Load("test"); err == nil || err.Error() != "SPIFFA_ROOTS: art is not an absolute path" {
		t.Fatalf("a relative root: %v, want SPIFFA_ROOTS: art is not an absolute path", err)
	}
}

// A SPIFFA_ROOTS folder that is Spiffa's home, holds it or is inside it is
// left out with a warning: the home is never publishable.
func TestRootsHoldingHomeAreLeftOut(t *testing.T) {
	dir := t.TempDir()
	home, beside := filepath.Join(dir, "spiffa"), filepath.Join(dir, "art")
	t.Setenv("SPIFFA_HOME", home)
	clearSettings(t)
	t.Setenv("SPIFFA_ROOTS", strings.Join([]string{dir, home, filepath.Join(home, "blobs"), beside}, string(os.PathListSeparator)))
	cfg, err := Load("test")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Roots, []string{beside}) {
		t.Errorf("roots = %v, want %s alone", cfg.Roots, beside)
	}
	if len(cfg.Warnings) != 3 || !strings.Contains(cfg.Warnings[0], "SPIFFA_ROOTS: "+dir) || !strings.Contains(cfg.Warnings[0], "Spiffa's home") {
		t.Errorf("warnings = %q, want one per root left out, naming Spiffa's home", cfg.Warnings)
	}
}

// deriveSettings are the settings of the tools of derived files.
var deriveSettings = []string{"SPIFFA_NODE", "SPIFFA_CHROMIUM", "SPIFFA_DERIVE", "SPIFFA_BUILD_PATH", "SPIFFA_VIEWCOPY_MIN", "SPIFFA_CACHE",
	"SPIFFA_DERIVE_LANES", "SPIFFA_FFMPEG", "SPIFFA_FFPROBE", "SPIFFA_AUDIOCOPY_MIN"}

// noDeriveSettings is a new SPIFFA_HOME with none of them set.
func noDeriveSettings(t *testing.T) (home string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("SPIFFA_HOME", home)
	for _, name := range deriveSettings {
		t.Setenv(name, "")
	}
	return home
}

// tool puts a program at dir/name, .exe on Windows, and returns its path.
func tool(t *testing.T, dir, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// The tools are the ones on the PATH, the first of each name, in an
// absolute folder. A tool that is not there is no error: what needs it says
// so.
func TestLoadFindsToolsOnPath(t *testing.T) {
	noDeriveSettings(t)
	first, second := filepath.Join(t.TempDir(), "my tools"), t.TempDir()
	node, ffmpeg, ffprobe := tool(t, first, "node"), tool(t, second, "ffmpeg"), tool(t, second, "ffprobe")
	tool(t, second, "node")
	t.Setenv("PATH", strings.Join([]string{".", filepath.Join(first, "gone"), first, second}, string(os.PathListSeparator)))
	cfg, err := Load("test")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Node != node || cfg.FFmpeg != ffmpeg || cfg.FFprobe != ffprobe {
		t.Errorf("node %s, ffmpeg %s, ffprobe %s; want %s, %s, %s", cfg.Node, cfg.FFmpeg, cfg.FFprobe, node, ffmpeg, ffprobe)
	}

	t.Setenv("PATH", "")
	if cfg, err = Load("test"); err != nil || cfg.Node != "" || cfg.FFmpeg != "" || cfg.FFprobe != "" {
		t.Errorf("with an empty PATH: node %q, ffmpeg %q, ffprobe %q, %v; want none and no error", cfg.Node, cfg.FFmpeg, cfg.FFprobe, err)
	}
}

// ffprobe is the one beside ffmpeg, as the two go together, else the one on
// the PATH.
func TestFFprobeBesideFFmpegFirst(t *testing.T) {
	noDeriveSettings(t)
	a, b := t.TempDir(), t.TempDir()
	ffmpeg, beside, onPath := tool(t, a, "ffmpeg"), tool(t, a, "ffprobe"), tool(t, b, "ffprobe")
	t.Setenv("PATH", b)
	t.Setenv("SPIFFA_FFMPEG", ffmpeg)
	if cfg, err := Load("test"); err != nil || cfg.FFprobe != beside {
		t.Errorf("ffprobe is %s, %v; want %s, beside ffmpeg", cfg.FFprobe, err, beside)
	}
	if err := os.Remove(beside); err != nil {
		t.Fatal(err)
	}
	if cfg, err := Load("test"); err != nil || cfg.FFprobe != onPath {
		t.Errorf("with none beside ffmpeg, ffprobe is %s, %v; want %s, on the PATH", cfg.FFprobe, err, onPath)
	}
}

// The tools of derived files run on a PATH with node's folder first, then
// the user's and the system's programs; on Windows, which has no folder of
// every user's programs, then the server's own.
func TestDefaultBuildPath(t *testing.T) {
	noDeriveSettings(t)
	userHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	dir, local := t.TempDir(), filepath.Join(userHome, ".local", "bin")
	tool(t, dir, "node")
	for _, c := range []struct {
		path string
		want map[string][]string
	}{
		{dir, map[string][]string{
			"linux":   {dir, local, "/usr/local/bin", "/usr/bin", "/bin"},
			"darwin":  {dir, local, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin"},
			"windows": {dir, dir},
		}},
		{"", map[string][]string{ // no node
			"linux":   {local, "/usr/local/bin", "/usr/bin", "/bin"},
			"darwin":  {local, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin"},
			"windows": {},
		}},
	} {
		t.Setenv("PATH", c.path)
		cfg, err := Load("test")
		if want := strings.Join(c.want[runtime.GOOS], string(os.PathListSeparator)); err != nil || cfg.BuildPath != want {
			t.Errorf("with the PATH %q the build PATH is %s, %v; want %s", c.path, cfg.BuildPath, err, want)
		}
	}
}

// The headless shell is playwright-core's own, which it finds itself.
func TestChromiumDefaultIsPlaywrights(t *testing.T) {
	noDeriveSettings(t)
	if cfg, err := Load("test"); err != nil || cfg.Chromium != "" {
		t.Errorf("the browser without SPIFFA_CHROMIUM is %q, %v; want playwright-core's own, \"\"", cfg.Chromium, err)
	}
}

// An installed server, whose service's PATH has the folders of the programs
// it runs, has the tools of derived files where Spiffa 0.2.4 had them by
// default, and the same PATH for them.
func TestAnInstalledServersToolsStay(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("0.2.4 ran on Linux alone")
	}
	noDeriveSettings(t)
	for _, path := range []string{"/usr/local/bin/node", "/usr/bin/ffmpeg", "/usr/bin/ffprobe"} {
		if _, err := os.Stat(path); err != nil {
			t.Skip("not a machine with the tools where 0.2.4 looked:", err)
		}
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(userHome, ".local", "bin")
	if _, err := os.Stat("/usr/bin/node"); err == nil {
		t.Skip("another node comes first on this PATH")
	}
	for _, path := range []string{"/usr/bin:/usr/local/bin:" + local + ":/bin", "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"} {
		t.Setenv("PATH", path)
		cfg, err := Load("test")
		if err != nil || cfg.Node != "/usr/local/bin/node" || cfg.FFmpeg != "/usr/bin/ffmpeg" || cfg.FFprobe != "/usr/bin/ffprobe" ||
			cfg.BuildPath != "/usr/local/bin:"+local+":/usr/local/bin:/usr/bin:/bin" {
			t.Errorf("with the PATH %s: node %s, ffmpeg %s, ffprobe %s, build PATH %s, %v; want 0.2.4's", path, cfg.Node, cfg.FFmpeg, cfg.FFprobe, cfg.BuildPath, err)
		}
	}
}

func TestDeriveSettings(t *testing.T) {
	home := noDeriveSettings(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Load("test")
	if err != nil {
		t.Fatal(err)
	}
	// this test's program is in no checkout
	derive := filepath.Join(home, "tools", "derive")
	if cfg.DeriveDir != derive || cfg.Layout != (layout.Layout{Exe: exe, DeriveDir: derive, ToolsHome: filepath.Join(home, "tools")}) ||
		cfg.ViewCopyMin != 20<<20 || cfg.Cache != filepath.Join(home, "cache") || cfg.DeriveLanes != nil || cfg.AudioCopyMin != 16<<20 {
		t.Errorf("the default derive settings: %+v", cfg)
	}

	root := t.TempDir() // absolute on every system
	at := func(path string) string { return filepath.Join(root, filepath.FromSlash(path)) }
	for name, value := range map[string]string{
		"SPIFFA_NODE": at("node/bin/node"), "SPIFFA_CHROMIUM": at("chrome"), "SPIFFA_DERIVE": at("srv/derive") + string(filepath.Separator),
		"SPIFFA_VIEWCOPY_MIN": "1024", "SPIFFA_CACHE": at("cache"), "SPIFFA_DERIVE_LANES": "image, gltf,", "SPIFFA_FFMPEG": at("ffmpeg/8.0/ffmpeg"),
		"SPIFFA_FFPROBE": at("probe"), "SPIFFA_AUDIOCOPY_MIN": "2048",
	} {
		t.Setenv(name, value)
	}
	if cfg, err = Load("test"); err != nil {
		t.Fatal(err)
	}
	if cfg.Node != at("node/bin/node") || cfg.Chromium != at("chrome") || cfg.DeriveDir != at("srv/derive") || cfg.Layout.DeriveDir != cfg.DeriveDir ||
		cfg.ViewCopyMin != 1024 || cfg.Cache != at("cache") || !slices.Equal(cfg.DeriveLanes, []string{"image", "gltf"}) ||
		cfg.FFmpeg != at("ffmpeg/8.0/ffmpeg") || cfg.FFprobe != at("probe") || cfg.AudioCopyMin != 2048 {
		t.Errorf("the derive settings from the environment: %+v", cfg)
	}
	// the build PATH starts with node's folder, unless it is given
	if first, _, _ := strings.Cut(cfg.BuildPath, string(os.PathListSeparator)); first != at("node/bin") {
		t.Errorf("the build PATH with SPIFFA_NODE: %s", cfg.BuildPath)
	}
	t.Setenv("SPIFFA_BUILD_PATH", "/x/bin:/usr/bin")
	if cfg, err = Load("test"); err != nil || cfg.BuildPath != "/x/bin:/usr/bin" {
		t.Errorf("SPIFFA_BUILD_PATH: %s, %v", cfg.BuildPath, err)
	}

	for name, value := range map[string]string{
		"SPIFFA_VIEWCOPY_MIN": "20MB", "SPIFFA_NODE": "node", "SPIFFA_CHROMIUM": "chrome", "SPIFFA_DERIVE_LANES": ",",
		"SPIFFA_FFMPEG": "ffmpeg", "SPIFFA_FFPROBE": "ffprobe", "SPIFFA_AUDIOCOPY_MIN": "-1",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, value)
			if _, err := Load("test"); err == nil || !strings.HasPrefix(err.Error(), name+" ") {
				t.Errorf("%s=%s: %v, want an error that names it", name, value, err)
			}
		})
	}
}

func TestUploadMaxFromEnv(t *testing.T) {
	t.Setenv("SPIFFA_HOME", t.TempDir())
	t.Setenv("SPIFFA_UPLOAD_MAX", "")
	cfg, err := Load("test")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.UploadMax != 4000000000 {
		t.Errorf("the default UploadMax = %d, want 4000000000", cfg.UploadMax)
	}

	t.Setenv("SPIFFA_UPLOAD_MAX", "1048576")
	if cfg, err = Load("test"); err != nil || cfg.UploadMax != 1048576 {
		t.Errorf("SPIFFA_UPLOAD_MAX 1048576: %d, %v", cfg.UploadMax, err)
	}

	for _, bad := range []string{"0", "-1", "4GB"} {
		t.Setenv("SPIFFA_UPLOAD_MAX", bad)
		want := "SPIFFA_UPLOAD_MAX is not a positive number of bytes: " + bad
		if _, err := Load("test"); err == nil || err.Error() != want {
			t.Errorf("SPIFFA_UPLOAD_MAX %s: %v, want %s", bad, err, want)
		}
	}
}

func TestSettingsFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SPIFFA_HOME", home)
	t.Setenv("SPIFFA_ROOTS", "")
	t.Setenv("SPIFFA_PORT", "")
	t.Setenv("SPIFFA_CHROMIUM", "")
	// absolute on every system
	game, art, other, chrome := testenv.Abs("/srv/game"), testenv.Abs("/srv/art"), testenv.Abs("/srv/other"), testenv.Abs("/opt/chrome")
	file := "# this machine's folders\n\nSPIFFA_ROOTS=" + game + string(os.PathListSeparator) + art + "\n SPIFFA_PORT = 8531\nSPIFFA_CHROMIUM=" + chrome + "\n"
	if err := os.WriteFile(filepath.Join(home, SettingsFile), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load("test")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Roots, []string{game, art}) || cfg.Port != 8531 || cfg.Chromium != chrome {
		t.Fatalf("the settings file's roots %v, port %d, chromium %s", cfg.Roots, cfg.Port, cfg.Chromium)
	}

	// the environment wins over the file
	t.Setenv("SPIFFA_ROOTS", other)
	if cfg, err = Load("test"); err != nil || !slices.Equal(cfg.Roots, []string{other}) || cfg.Port != 8531 {
		t.Fatalf("SPIFFA_ROOTS over the file: %v, port %d, %v", cfg.Roots, cfg.Port, err)
	}

	for _, bad := range []string{"roots=/srv", "SPIFFA_HOME=/srv/home", "SPIFFA_ROOTS"} {
		if err := os.WriteFile(filepath.Join(home, SettingsFile), []byte(bad+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load("test"); err == nil || !strings.Contains(err.Error(), "line 1: give NAME=VALUE") {
			t.Errorf("a settings line %q: %v", bad, err)
		}
	}
}

// A SPIFFA_SCENE_STYLE left in spiffa.env or the environment, which 0.2.0
// no longer reads, is warned of as the server starts.
func TestRemovedSceneStyleIsWarnedOf(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SPIFFA_HOME", home)
	clearSettings(t)
	cfg, err := Load("test")
	if err != nil || len(cfg.Warnings) != 0 {
		t.Fatalf("Load with no scene style = %v, %v; want no warning", cfg.Warnings, err)
	}
	if err := os.WriteFile(filepath.Join(home, SettingsFile), []byte("SPIFFA_SCENE_STYLE=/srv/style.json\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load("test")
	if err != nil || len(cfg.Warnings) != 1 || !strings.Contains(cfg.Warnings[0], "SPIFFA_SCENE_STYLE") ||
		!strings.Contains(cfg.Warnings[0], "sceneStyles") {
		t.Fatalf("Load with SPIFFA_SCENE_STYLE in %s = %q, %v; want a warning that names sceneStyles", SettingsFile, cfg.Warnings, err)
	}
}
