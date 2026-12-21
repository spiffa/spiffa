package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The programs noted for a home win over the PATH, and a setting over them;
// an ffmpeg that a setting names has its own ffprobe, beside it. What is noted
// that is gone, or no absolute path, is not used, and a file that cannot be
// read notes nothing.
func TestRecordedPrograms(t *testing.T) {
	noDeriveSettings(t)
	programsIn := func(dir string) Programs {
		return Programs{Node: tool(t, dir, "node"), FFmpeg: tool(t, dir, "ffmpeg"), FFprobe: tool(t, dir, "ffprobe")}
	}
	folder := t.TempDir()
	onPath, noted, set := programsIn(folder), programsIn(t.TempDir()), programsIn(t.TempDir())
	t.Setenv("PATH", folder)
	load := func() Config {
		t.Helper()
		cfg, err := Load("test")
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	before := load()
	if before.Programs != onPath || before.Here != onPath {
		t.Fatalf("with nothing noted: %+v, here %+v", before.Programs, before.Here)
	}
	if err := os.MkdirAll(before.Layout.ToolsHome, 0o700); err != nil {
		t.Fatal(err)
	}
	for i, want := range []bool{true, false} {
		if changed, err := before.RecordPrograms(noted); err != nil || changed != want {
			t.Errorf("noting them, time %d: changed %t, %v", i+1, changed, err)
		}
	}
	cfg := load()
	if cfg.Programs != noted || cfg.Here != onPath || filepath.SplitList(cfg.BuildPath)[0] != filepath.Dir(noted.Node) {
		t.Errorf("with programs noted: %+v, here %+v, the build PATH %s", cfg.Programs, cfg.Here, cfg.BuildPath)
	}
	t.Setenv("SPIFFA_FFMPEG", set.FFmpeg)
	if got, want := load().Programs, (Programs{Node: noted.Node, FFmpeg: set.FFmpeg, FFprobe: set.FFprobe}); got != want {
		t.Errorf("with SPIFFA_FFMPEG: %+v, want %+v", got, want)
	}
	t.Setenv("SPIFFA_FFMPEG", "")
	if err := errors.Join(os.Remove(noted.Node), os.Remove(noted.FFprobe)); err != nil {
		t.Fatal(err)
	}
	if got, want := load().Programs, (Programs{Node: onPath.Node, FFmpeg: noted.FFmpeg, FFprobe: onPath.FFprobe}); got != want {
		t.Errorf("with the node and the ffprobe noted gone: %+v, want %+v", got, want)
	}
	for _, text := range []string{"no JSON", `{"node":"node","ffmpeg":"./ffmpeg","ffprobe":"ffprobe"}`} {
		if err := os.WriteFile(filepath.Join(before.Layout.ToolsHome, programsFile), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := load().Programs; got != onPath {
			t.Errorf("with %s noted: %+v", text, got)
		}
	}
}
