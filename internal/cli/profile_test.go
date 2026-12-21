package cli

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/store"
)

// profile record refuses an agent before it asks the server anything, as
// token list does, so no server starts and no token is made.
func TestAgentsRecordNoBuilds(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, vars := range [][]string{{"CLAUDECODE=1"}, {"SPIFFA_AGENT=codex"}, {"CODEX_THREAD_ID=019b0f6e"}} {
		want := "spiffa: builds are recorded by the owner: run spiffa profile record in your own terminal\n"
		if got := e.with(vars...).fails("profile", "record", "mine", "--dir", ".", "--entry", "mine.js"); got != want {
			t.Errorf("spiffa profile record with %v: %q, want %q", vars, got, want)
		}
	}
	if h := e.health(); h != nil {
		t.Errorf("a refused command started the server: %+v", h)
	}
	if _, err := os.Stat(filepath.Join(e.home, "agents")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a refused command made a token: %v", err)
	}
}

// The owner lists the profiles and records a build; the commands that
// registered and changed profiles are gone, as spiffa.json gives them.
func TestProfileCommands(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := e.writeFiles("mine.js", "game.js")
	e.dir = files
	e.putProfile(store.Profile{ID: "mine", Title: "Mine", Form: "folder", Path: files, Entry: "mine.js", Kinds: []string{"model", "scene"}})
	e.putProfile(store.Profile{ID: "game", Form: "folder", Path: filepath.Join(files, "look-render"), BuildCommand: []string{"node", "build.mjs"},
		Out: "dist", Entry: "look-render.js"})

	if out := e.ok("profile", "record", "mine", "--dir", ".", "--entry", "game.js", "--source", `{"note":"November paint"}`, "--owner"); !regexp.MustCompile(`^Recorded mine build [0-9a-f]{12}\n$`).MatchString(out) {
		t.Errorf("profile record: %q", out)
	}
	var list []api.Profile
	e.call(http.MethodGet, "/api/profiles", nil, &list)
	if len(list) != 2 || list[0].ID != "mine" || list[0].Current == nil {
		t.Fatalf("profiles %+v", list)
	}
	lines := strings.Split(strings.TrimSuffix(e.ok("profile", "list"), "\n"), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "mine  Mine  build "+list[0].Current.Build[:12]+" made ") || lines[1] != "game  game  no build yet" {
		t.Errorf("profile list: %q", lines)
	}

	for _, args := range []string{"profile", "profile add mine --file mine.js", "profile set mine --title x", "profile ui mine ui.json", "profile nope",
		"profile record mine --owner"} {
		if got := e.fails(strings.Fields(args)...); !strings.HasPrefix(got, "spiffa: "+errProfileUsage.Error()) {
			t.Errorf("spiffa %s: %q, want the usage", args, got)
		}
	}
}

// profile retire retires a profile of no project, as the owner or an agent
// asks: no longer listed. A profile only a project has, an unknown one,
// and no id are refused.
func TestProfileRetire(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := e.writeFiles("mine.js")
	e.putProfile(store.Profile{ID: "mine", Form: "folder", Path: files, Entry: "mine.js"})
	e.putProfile(store.Profile{ID: "old", Form: "folder", Path: files, Entry: "mine.js"})
	if out := e.with("CLAUDECODE=1").ok("profile", "retire", "mine"); out != "Retired profile mine: no longer listed; its builds stay\n" {
		t.Errorf("an agent's profile retire: %q", out)
	}
	if out := e.ok("profile", "retire", "old"); out != "Retired profile old: no longer listed; its builds stay\n" {
		t.Errorf("the owner's profile retire: %q", out)
	}
	if out := e.ok("profile", "list"); out != "" {
		t.Errorf("profile list after both retired: %q, want nothing", out)
	}
	for args, want := range map[string]string{
		"profile retire nope": "no profile nope",
		"profile retire":      errProfileUsage.Error(),
	} {
		if got := e.fails(strings.Fields(args)...); !strings.HasPrefix(got, "spiffa: "+want) {
			t.Errorf("spiffa %s: %q, want %q", args, got, want)
		}
	}
	if !strings.Contains(e.ok("help"), "spiffa profile retire ID") {
		t.Errorf("spiffa help does not list profile retire")
	}
}

// jsonIs tells whether a JSON text holds the same value as want.
func jsonIs(t *testing.T, got []byte, want string) bool {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		return false
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(g, w)
}

// Anyone, an agent too, asks for a build of a registered profile: --copy
// NAME is --arg copy=NAME, which a profile without {copy} refuses.
func TestProfileBuildCLI(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	dir := derivetest.FakeFolder(t, "A")
	// the profile's folder is in the allowed folders wherever TMPDIR is
	e.publishFrom(dir)
	e.putFolder("fake", dir, derivetest.FakeBuild)
	e.putFolder("plain", dir, "node build.mjs")
	agent := e.with("CLAUDECODE=1")

	out := agent.ok("profile", "build", "fake", "--copy", "try-x")
	if !regexp.MustCompile(`^Build [0-9a-f]{8} of fake \(copy try-x\): queued\n$`).MatchString(out) {
		t.Errorf("profile build --copy: %q", out)
	}
	var builds []api.ProfileBuild
	derivetest.Eventually(t, "the build to finish", func() bool {
		e.call(http.MethodGet, "/api/profiles/fake/builds", nil, &builds)
		return len(builds) > 0 && builds[0].State != "queued" && builds[0].State != "running"
	})
	if len(builds) != 1 || builds[0].State != "done" || !maps.Equal(builds[0].Args, map[string]string{"copy": "try-x"}) || builds[0].ID[:8] != out[6:14] {
		t.Errorf("the builds = %+v", builds)
	}
	if out := agent.ok("profile", "build", "plain"); !regexp.MustCompile(`^Build [0-9a-f]{8} of plain: queued\n$`).MatchString(out) {
		t.Errorf("profile build of a command without arguments: %q", out)
	}

	for args, want := range map[string]string{
		"profile build plain --copy try-x": "the build command has no {copy}",
		"profile build fake --arg copy=A":  `copy="A": give a value of 1 to 40 lowercase letters`,
		"profile build nope":               "no profile nope",
		"profile build":                    errProfileUsage.Error(),
	} {
		if got := agent.fails(strings.Fields(args)...); !strings.HasPrefix(got, "spiffa: "+want) {
			t.Errorf("spiffa %s: %q, want %q", args, got, want)
		}
	}
}

// A build's state in words: queued behind the builds the lane runs before
// it, waiting for room on the disk (a queued build with an error), running
// for how long, or as it ended.
func TestBuildState(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		build api.ProfileBuild
		want  string
	}{
		{api.ProfileBuild{State: "queued"}, "queued"},
		{api.ProfileBuild{State: "queued", Ahead: 1}, "queued behind 1 build"},
		{api.ProfileBuild{State: "queued", Ahead: 3}, "queued behind 3 builds"},
		{api.ProfileBuild{State: "queued", Ahead: 2, Error: "waiting for room: the disk where Spiffa keeps its files has under 256 MiB free; Spiffa tries again every 5 minutes"},
			"waiting for disk room"},
		{api.ProfileBuild{State: "running", Started: "2026-12-10T11:58:30.750Z"}, "running for 89 s"},
		{api.ProfileBuild{State: "done", Started: "2026-12-10T11:58:30.750Z"}, "done"},
		{api.ProfileBuild{State: "failed", Error: "the build failed (exit 1): see the log"}, "failed"},
	} {
		if got := buildState(c.build, now); got != c.want {
			t.Errorf("buildState(%+v) = %q, want %q", c.build, got, c.want)
		}
	}
}
