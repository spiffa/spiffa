package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/store"
)

// profile check refuses, in words, what it cannot check: flags that do not
// go together or do not parse, a model that is not there, a profile or a
// build that is not there, a copy with no build and a build not done. The
// checks themselves run in the profile smoke (page/tests/profile.smoke.mjs),
// which runs this command on its test Spiffa.
func TestProfileCheckRefuses(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := e.writeFiles("mine.js")
	e.dir = files
	e.putProfile(store.Profile{ID: "mine", Form: "folder", Path: files, Entry: "mine.js"})
	e.ok("profile", "record", "mine", "--dir", ".", "--entry", "mine.js", "--owner")
	e.putProfile(store.Profile{ID: "game", Form: "folder", Path: files, BuildCommand: []string{"node", "nowhere.mjs", "--copy", "{copy}"},
		ArgDefaults: map[string]string{"copy": "main"}, Out: "dist", Entry: "game.js"})

	for args, want := range map[string]string{
		"profile check":                                 errProfileUsage.Error(),
		"profile check mine more":                       errProfileUsage.Error(),
		"profile check mine --build 1234 --copy main":   "give --build or --copy, not both",
		"profile check mine --copy Main":                "--copy Main: give a copy's name",
		"profile check mine --timeout 0":                "--timeout: give a whole number of seconds above 0",
		"profile check mine --model nope.glb":           "--model " + filepath.Join(files, "nope.glb") + ": no such file",
		"profile check mine --file flow=mine.js":        "--file goes with --model",
		"profile check mine --model mine.js --file x":   "--file x: give ROLE=PATH",
		"profile check mine --same 3":                   "--same 3: give the look's settings as a JSON object",
		"profile check mine --same [[]]":                "--same [[]]: give settings, or a list of two lists of poses",
		"profile check mine --differ {}":                "--differ {}: give a list of two settings",
		"profile check mine --differ [{},3]":            "--differ 3: give the look's settings as a JSON object",
		"profile check mine --camera-differs []":        "--camera-differs []: give the look's settings as a JSON object",
		"profile check mine --lod-at 3":                 "--lod-at 3: give DISTANCE=ROLE,...",
		"profile check three --copy main":               "Spiffa's own Three.js has no builds",
		"profile check nope":                            "no profile nope",
		"profile check game":                            "game has no build yet: spiffa profile build game",
		"profile check game --copy main":                "game has no build of copy main: spiffa profile build game --copy main",
		"profile check mine --build ffffffffffffffffff": "mine has no build ffffffffffffffffff (spiffa profile builds mine)",
	} {
		if got := e.fails(strings.Fields(args)...); !strings.HasPrefix(got, "spiffa: "+want) {
			t.Errorf("spiffa %s: %q, want %q", args, got, want)
		}
	}
}
