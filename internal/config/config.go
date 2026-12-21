// Package config holds the settings the CLI and the server share: where the
// reviews live, which port the server answers on, how other devices reach
// it (Remote), which folders agents may publish files from, and where the
// tools are that make derived files.
package config

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/spiffa/spiffa/internal/layout"
	"github.com/spiffa/spiffa/internal/links"
)

// Name is the app's display name.
const Name = "Spiffa"

// AppID is the desktop app's identifier, which its tauri.conf.json gives too,
// and the start of the labels of Spiffa's launchd agents on macOS.
const AppID = "com.timokorkalainen.spiffa"

// DefaultPort is the local listener's port without SPIFFA_PORT.
const DefaultPort = 7531

// DefaultUploadMax is the most bytes a file uploaded through tus may have
// without SPIFFA_UPLOAD_MAX: 4 GB in the decimal units the page prints.
const DefaultUploadMax = 4000000000

// Config is where Spiffa keeps its reviews and where its server listens.
type Config struct {
	Version string
	// Home holds the reviews and the server log, SPIFFA_HOME or ~/.spiffa.
	Home string
	Host string
	// Port is SPIFFA_PORT or 7531.
	Port int
	// Remote is remote access, which has a listener of its own: off unless
	// SPIFFA_REMOTE turns it on (ParseRemote).
	Remote Remote
	// UploadMax is the most bytes a file uploaded through tus may have:
	// SPIFFA_UPLOAD_MAX or DefaultUploadMax.
	UploadMax int64
	// Roots are the folders every project's agents may publish files from,
	// besides each project's own (service.AllowedFolders): SPIFFA_ROOTS,
	// absolute paths separated as a PATH's are; nil when it is not set. One that
	// is Spiffa's home, holds it or is inside it is left out, with a
	// warning (Warnings).
	Roots []string

	// The tools that make derived files and build render profiles.
	// Programs are the ones Spiffa never installs: Node is SPIFFA_NODE,
	// FFmpeg SPIFFA_FFMPEG and FFprobe SPIFFA_FFPROBE, else the one spiffa
	// setup found to work (RecordPrograms), while it is there, else the one on
	// the PATH; ffprobe is looked for in FFmpeg's folder first.
	Programs
	// Here are the Programs this program's own settings and PATH give,
	// whatever spiffa setup noted.
	Here Programs
	// Chromium is SPIFFA_CHROMIUM, or "" for the headless shell that
	// playwright-core installed for its own version, which it finds itself.
	Chromium string
	// Layout is where this program's parts are: the checkout it was built
	// in, if it runs from one, and the derive tools (layout.Resolve).
	Layout layout.Layout
	// DeriveDir holds the pinned derive tools and their node_modules:
	// Layout's, so SPIFFA_DERIVE, else the checkout's derive/, else
	// Home/tools/derive.
	DeriveDir string
	// BuildPath is the PATH tools run with: SPIFFA_BUILD_PATH, or Node's
	// folder, then the user's ~/.local/bin and the system's
	// (SystemFolders); on Windows Node's folder, then this program's PATH.
	BuildPath string
	// buildFolders are BuildPath's after Node's; nil when a setting gives it.
	buildFolders []string
	// ViewCopyMin is the size in bytes over which a model gets a light
	// copy, which remote access loads: SPIFFA_VIEWCOPY_MIN or 20 MiB.
	ViewCopyMin int64
	// Cache holds the tools' caches: SPIFFA_CACHE or Home/cache.
	Cache string
	// DeriveLanes are the lanes of derived files this server works:
	// SPIFFA_DERIVE_LANES, separated by commas; nil is every lane.
	DeriveLanes []string
	// AudioCopyMin is the size in bytes over which a sound gets a light
	// copy, its proxy, which remote access loads: SPIFFA_AUDIOCOPY_MIN or
	// 16 MiB.
	AudioCopyMin int64
	// Warnings are what the server logs as it starts about the settings
	// read: a setting Spiffa no longer reads (removedSettings).
	Warnings []string
}

// removedSettings are the SPIFFA_ variables Spiffa no longer reads, each
// with the version that stopped reading it and what does its work now: Load
// warns of one still set.
var removedSettings = []struct{ name, since, instead string }{
	{"SPIFFA_SCENE_STYLE", "0.2.0", "give each project's scene styles in sceneStyles of its spiffa.json"},
	{"SPIFFA_TUNNEL_PORT", "0.3.0", "give SPIFFA_REMOTE_LISTEN=127.0.0.1:<port> for the remote listener"},
}

// The derive tools' defaults.
const (
	// defaultViewCopyMin is 20 MiB.
	defaultViewCopyMin = 20 << 20
	// defaultAudioCopyMin is 16 MiB.
	defaultAudioCopyMin = 16 << 20
)

// Load reads SPIFFA_HOME, then SPIFFA_PORT, SPIFFA_UPLOAD_MAX, SPIFFA_ROOTS,
// the remote settings (ParseRemote) and the derive tools' settings
// (loadDerive), each from the environment or else from the settings file in
// Spiffa's home (SettingsFile). A setting Spiffa no longer reads that is
// still set is a warning (Warnings), and so is a remote setting the mode
// does not read.
func Load(version string) (Config, error) {
	cfg, user, err := atHome(version)
	if err != nil {
		return Config{}, err
	}
	abs := cfg.Home
	getenv, err := Settings(abs, os.Getenv)
	if err != nil {
		return Config{}, err
	}
	if r := getenv("SPIFFA_ROOTS"); r != "" {
		for _, root := range filepath.SplitList(r) {
			if root == "" {
				continue
			}
			if !filepath.IsAbs(root) {
				return Config{}, fmt.Errorf("SPIFFA_ROOTS: %s is not an absolute path", root)
			}
			root = filepath.Clean(root)
			if Overlaps(root, abs) {
				cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("SPIFFA_ROOTS: %s is Spiffa's home %s, holds it or is inside it, "+
					"and is left out: Spiffa's home is never publishable", root, abs))
				continue
			}
			cfg.Roots = append(cfg.Roots, root)
		}
		if len(cfg.Roots) == 0 && len(cfg.Warnings) == 0 {
			return Config{}, errors.New("SPIFFA_ROOTS names no folders")
		}
	}
	if cfg.Port, err = parsePort(getenv("SPIFFA_PORT")); err != nil {
		return Config{}, err
	}
	if m := getenv("SPIFFA_UPLOAD_MAX"); m != "" {
		n, err := strconv.ParseInt(m, 10, 64)
		if err != nil || n < 1 {
			return Config{}, fmt.Errorf("SPIFFA_UPLOAD_MAX is not a positive number of bytes: %s", m)
		}
		cfg.UploadMax = n
	}
	remote, warnings, err := ParseRemote(getenv)
	if err != nil {
		return Config{}, err
	}
	cfg.Remote = remote
	cfg.Warnings = append(cfg.Warnings, warnings...)
	exe, err := os.Executable()
	if err != nil {
		return Config{}, fmt.Errorf("finding Spiffa's executable: %w", err)
	}
	if err := cfg.loadDerive(getenv, os.Getenv("PATH"), user, exe); err != nil {
		return Config{}, err
	}
	for _, r := range removedSettings {
		if getenv(r.name) != "" {
			cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("%s is set, in the environment or %s, but Spiffa no longer reads it (%s): %s",
				r.name, filepath.Join(abs, SettingsFile), r.since, r.instead))
		}
	}
	return cfg, nil
}

// As is the Config with the tools that the program exe finds where env reads
// its variables, as a service's server does, which has none of this
// program's.
func (cfg Config) As(exe string, env func(string) string) (Config, error) {
	getenv, err := Settings(cfg.Home, env)
	if err != nil {
		return Config{}, err
	}
	user, _ := os.UserHomeDir()
	here := cfg.Here
	cfg.DeriveLanes = nil
	if err := cfg.loadDerive(getenv, env("PATH"), user, exe); err != nil {
		return Config{}, err
	}
	cfg.Here = here
	return cfg, nil
}

// LoadToEnd is Load for the commands that end things, spiffa stop and spiffa
// remote off: wrong is why Load refuses the settings, and does not keep them
// from it. The configuration has what those commands need, the home, the port
// and remote access as far as the settings read; it is for nothing else. The
// port is 0 when it does not read: the server that runs noted its own
// (client.Where).
func LoadToEnd(version string) (cfg Config, wrong, err error) {
	if cfg, wrong = Load(version); wrong == nil {
		return cfg, nil, nil
	}
	if cfg, _, err = atHome(version); err != nil {
		return Config{}, nil, err
	}
	getenv, _ := Readable(cfg.Home, os.Getenv)
	cfg.Port, _ = parsePort(getenv("SPIFFA_PORT"))
	cfg.Remote = ReadableRemote(getenv)
	return cfg, wrong, nil
}

// atHome is the configuration before any setting is read but SPIFFA_HOME, and
// the user's home folder, "" when there is none.
func atHome(version string) (cfg Config, user string, err error) {
	user, userErr := os.UserHomeDir()
	home := os.Getenv("SPIFFA_HOME")
	if home == "" {
		if userErr != nil {
			return Config{}, "", fmt.Errorf("finding the home directory: %w", userErr)
		}
		home = DefaultHome(user)
	}
	abs, err := filepath.Abs(home)
	if err != nil {
		return Config{}, "", fmt.Errorf("resolving SPIFFA_HOME %s: %w", home, err)
	}
	return Config{Version: version, Home: abs, Host: "127.0.0.1", Port: DefaultPort, UploadMax: DefaultUploadMax}, user, nil
}

// parsePort is SPIFFA_PORT's value as a port, DefaultPort without one.
func parsePort(p string) (int, error) {
	if p == "" {
		return DefaultPort, nil
	}
	n, err := strconv.Atoi(p)
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("SPIFFA_PORT is not a port number: %s", p)
	}
	return n, nil
}

// loadDerive reads SPIFFA_NODE, SPIFFA_CHROMIUM, SPIFFA_FFMPEG, SPIFFA_FFPROBE,
// SPIFFA_DERIVE, SPIFFA_BUILD_PATH, SPIFFA_VIEWCOPY_MIN, SPIFFA_AUDIOCOPY_MIN,
// SPIFFA_CACHE and SPIFFA_DERIVE_LANES through getenv, once Home is known, for
// the program exe with the PATH path, of the user whose home directory is
// userHome.
func (cfg *Config) loadDerive(getenv func(string) string, path, userHome, exe string) error {
	var err error
	if cfg.Layout, err = layout.Resolve(cfg.Home, exe, getenv); err != nil {
		return err
	}
	cfg.DeriveDir = cfg.Layout.DeriveDir
	if cfg.Programs, err = programs(getenv, recordedPrograms(cfg.Layout.ToolsHome), path); err != nil {
		return err
	}
	if cfg.Here, err = programs(getenv, Programs{}, path); err != nil {
		return err
	}
	cfg.Chromium = getenv("SPIFFA_CHROMIUM")
	if err := absolute("SPIFFA_CHROMIUM", cfg.Chromium); err != nil {
		return err
	}
	cfg.buildFolders = nil
	if cfg.BuildPath = getenv("SPIFFA_BUILD_PATH"); cfg.BuildPath == "" {
		if cfg.buildFolders = []string{path}; runtime.GOOS != "windows" {
			cfg.buildFolders = append([]string{filepath.Join(userHome, ".local", "bin")}, SystemFolders(runtime.GOOS)...)
		}
		cfg.BuildPath = cfg.buildPath()
	}
	for _, size := range []struct {
		name string
		to   *int64
		def  int64
	}{{"SPIFFA_VIEWCOPY_MIN", &cfg.ViewCopyMin, defaultViewCopyMin}, {"SPIFFA_AUDIOCOPY_MIN", &cfg.AudioCopyMin, defaultAudioCopyMin}} {
		*size.to = size.def
		if m := getenv(size.name); m != "" {
			n, err := strconv.ParseInt(m, 10, 64)
			if err != nil || n < 0 {
				return fmt.Errorf("%s is not a size in bytes: %s", size.name, m)
			}
			*size.to = n
		}
	}
	if l := getenv("SPIFFA_DERIVE_LANES"); l != "" {
		for lane := range strings.SplitSeq(l, ",") {
			if lane = strings.TrimSpace(lane); lane != "" {
				cfg.DeriveLanes = append(cfg.DeriveLanes, lane)
			}
		}
		if len(cfg.DeriveLanes) == 0 {
			return errors.New("SPIFFA_DERIVE_LANES names no lanes")
		}
	}
	cache := cmp.Or(getenv("SPIFFA_CACHE"), filepath.Join(cfg.Home, "cache"))
	if cfg.Cache, err = filepath.Abs(cache); err != nil {
		return fmt.Errorf("resolving SPIFFA_CACHE %s: %w", cache, err)
	}
	return nil
}

// buildPath is the PATH of Node's folder and buildFolders.
func (cfg *Config) buildPath() string {
	var folders []string
	if cfg.Node != "" {
		folders = append(folders, filepath.Dir(cfg.Node))
	}
	for _, dir := range cfg.buildFolders {
		if dir != "" {
			folders = append(folders, dir)
		}
	}
	return strings.Join(folders, string(os.PathListSeparator))
}

// MissingTool is the error of what needs the tool name, such as ffmpeg, that
// Load found neither by setting, its SPIFFA_ variable, nor on the PATH.
// spiffa setup notes it for the server once it is there (RecordPrograms).
func MissingTool(name, setting string) error {
	return fmt.Errorf("%s is not installed: put it on the PATH or set %s, then run spiffa setup", name, setting)
}

// ErrNoNode is MissingTool's for Node.
var ErrNoNode = MissingTool("Node.js 20.9 or later", "SPIFFA_NODE")

// Overlaps tells whether the folders a and b are one, or one holds the
// other, by their names or by where they lead (links.Holds).
func Overlaps(a, b string) bool { return links.Holds(a, b) || links.Holds(b, a) }

// SystemFolders are the folders of programs for every user on the system
// goos, in the order a PATH has them, Homebrew's on macOS included; none on
// Windows, where every program has its own.
func SystemFolders(goos string) []string {
	switch goos {
	case "windows":
		return nil
	case "darwin":
		return []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin"}
	}
	return []string{"/usr/local/bin", "/usr/bin", "/bin"}
}

// DefaultHome is where the reviews are without SPIFFA_HOME, for the user
// whose home directory is userHome.
func DefaultHome(userHome string) string {
	return filepath.Join(userHome, ".spiffa")
}

// HostPort is the address the server listens on, and the Host header it accepts.
func (c Config) HostPort() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// URL is the server's base URL.
func (c Config) URL() string {
	return "http://" + c.HostPort()
}
