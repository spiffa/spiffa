package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// The desktop app's release version is the Makefile's VERSION, which the
// build hands to tauri build with --config. The crates carry a placeholder
// and tauri.conf.json carries none, so no second version can drift.
func TestAppVersionHasOneSource(t *testing.T) {
	for _, path := range []string{"../../app/src-tauri/Cargo.toml", "../../app/core/Cargo.toml"} {
		var manifest struct {
			Package struct{ Version string }
		}
		if _, err := toml.DecodeFile(path, &manifest); err != nil {
			t.Fatal(err)
		}
		if manifest.Package.Version != "0.0.0" {
			t.Errorf("%s: package version %s, want 0.0.0", path, manifest.Package.Version)
		}
	}

	// tauri.conf.json and the per-OS files Tauri merges into it. Glob joins
	// its matches with the OS separator, so the wanted path is built the same.
	confs, err := filepath.Glob(filepath.Join("..", "..", "app", "src-tauri", "tauri*.conf.json"))
	if err != nil {
		t.Fatal(err)
	}
	if conf := filepath.Join("..", "..", "app", "src-tauri", "tauri.conf.json"); !slices.Contains(confs, conf) {
		t.Fatalf("no %s among %v", conf, confs)
	}
	for _, path := range confs {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var conf map[string]json.RawMessage
		if err := json.Unmarshal(b, &conf); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if v, ok := conf["version"]; ok {
			t.Errorf("%s has a top-level version, %s; the version comes from the Makefile through --config", path, v)
		}
	}

	if _, err := os.Stat("../../app/ci"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("app/ci exists (%v); the release workflow builds the app", err)
	}
}

// The tauri-cli pin in app/Cargo.toml, which the release workflow installs and
// app/tools/win-build.sh checks, must be the major.minor of the tauri crate in
// the lock.
func TestTauriCLIMatchesCrate(t *testing.T) {
	var workspace struct {
		Workspace struct {
			Metadata map[string]struct{ Version string }
		}
	}
	if _, err := toml.DecodeFile("../../app/Cargo.toml", &workspace); err != nil {
		t.Fatal(err)
	}
	cli, ok := workspace.Workspace.Metadata["tauri-cli"]
	if !ok {
		t.Fatal("app/Cargo.toml has no workspace.metadata.tauri-cli")
	}
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(cli.Version) {
		t.Fatalf("workspace.metadata.tauri-cli.version %q, want x.y.z", cli.Version)
	}

	var lock struct {
		Package []struct{ Name, Version string }
	}
	if _, err := toml.DecodeFile("../../app/Cargo.lock", &lock); err != nil {
		t.Fatal(err)
	}
	var tauri []string
	for _, p := range lock.Package {
		if p.Name == "tauri" {
			tauri = append(tauri, p.Version)
		}
	}
	if len(tauri) != 1 {
		t.Fatalf("app/Cargo.lock has %d tauri packages (%v), want 1", len(tauri), tauri)
	}
	if got, want := majorMinor(cli.Version), majorMinor(tauri[0]); got != want {
		t.Errorf("tauri-cli %s is %s, the tauri crate %s in app/Cargo.lock is %s; they must match",
			cli.Version, got, tauri[0], want)
	}
}

func majorMinor(v string) string {
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return v
	}
	return parts[0] + "." + parts[1]
}
