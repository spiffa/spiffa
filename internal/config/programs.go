package config

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spiffa/spiffa/internal/proc"
)

// Programs are the programs that Spiffa runs and does not bring, each by its
// absolute path; "" is one that is not found (MissingTool).
type Programs struct {
	Node    string `json:"node,omitempty"`
	FFmpeg  string `json:"ffmpeg,omitempty"`
	FFprobe string `json:"ffprobe,omitempty"`
}

// programsFile is the file in the tools' folder of a home that says which
// programs spiffa setup found to work (RecordPrograms).
const programsFile = "programs.json"

// RecordPrograms notes the programs p that work, for every Spiffa of this
// home (Load): the window spiffa setup runs in finds programs that the
// server does not, whose PATH is its service's, or that of the window that
// started it. changed tells that it noted others before.
func (cfg Config) RecordPrograms(p Programs) (changed bool, err error) {
	path := filepath.Join(cfg.Layout.ToolsHome, programsFile)
	before, _ := os.ReadFile(path)
	data, err := json.Marshal(p)
	if err != nil {
		return false, err
	}
	if data = append(data, '\n'); string(data) == string(before) {
		return false, nil
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return false, fmt.Errorf("noting the programs for the server: %w", err)
	}
	return true, nil
}

// recordedPrograms are the ones noted last for the tools' folder toolsHome,
// each only while it is there.
func recordedPrograms(toolsHome string) Programs {
	var p Programs
	data, err := os.ReadFile(filepath.Join(toolsHome, programsFile))
	if err != nil || json.Unmarshal(data, &p) != nil {
		return Programs{}
	}
	there := func(path string) string {
		if !filepath.IsAbs(path) {
			return ""
		}
		at, _ := proc.LookPathIn(path, "")
		return at
	}
	return Programs{Node: there(p.Node), FFmpeg: there(p.FFmpeg), FFprobe: there(p.FFprobe)}
}

// programs are the ones of the settings getenv reads, else the recorded ones,
// else the ones in the folders of path, a PATH. Without a setting or a record
// of its own, ffprobe is the one beside ffmpeg first, which it comes with.
func programs(getenv func(string) string, recorded Programs, path string) (Programs, error) {
	found := func(name string) string {
		at, _ := proc.LookPathIn(name, path)
		return at
	}
	p := Programs{
		Node:    cmp.Or(getenv("SPIFFA_NODE"), recorded.Node, found("node")),
		FFmpeg:  cmp.Or(getenv("SPIFFA_FFMPEG"), recorded.FFmpeg, found("ffmpeg")),
		FFprobe: getenv("SPIFFA_FFPROBE"),
	}
	if p.FFprobe == "" && p.FFmpeg == recorded.FFmpeg {
		p.FFprobe = recorded.FFprobe
	}
	if p.FFprobe == "" && p.FFmpeg != "" {
		p.FFprobe = found(filepath.Join(filepath.Dir(p.FFmpeg), "ffprobe"))
	}
	p.FFprobe = cmp.Or(p.FFprobe, found("ffprobe"))
	return p, errors.Join(absolute("SPIFFA_NODE", p.Node), absolute("SPIFFA_FFMPEG", p.FFmpeg), absolute("SPIFFA_FFPROBE", p.FFprobe))
}

// absolute refuses a tool's setting name whose path is relative: from which
// folder, the server and a command would not agree on.
func absolute(name, path string) error {
	if path != "" && !filepath.IsAbs(path) {
		return fmt.Errorf("%s is not an absolute path: %s", name, path)
	}
	return nil
}

// With is cfg with the programs p in place of its own, and Node's folder first
// on the BuildPath, unless SPIFFA_BUILD_PATH gives that.
func (cfg Config) With(p Programs) Config {
	cfg.Programs = p
	if cfg.buildFolders != nil {
		cfg.BuildPath = cfg.buildPath()
	}
	return cfg
}
