package cli

import (
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
)

// --lod KEY=FILE[:PATTERNS][@FROM|%SIZE] is one level: patterns split at
// commas, @ a distance in metres, % a share of the view in percent; a key
// that is not model or lod:<name> is refused.
func TestParseLevelFlag(t *testing.T) {
	t.Parallel()
	got, err := parseLevelFlag("lod:far=model:body_far,wheel_*@14")
	if err != nil {
		t.Fatal(err)
	}
	if got.Key != "lod:far" || got.File != "model" || !reflect.DeepEqual(got.Nodes, []string{"body_far", "wheel_*"}) ||
		got.From == nil || *got.From != 14 || got.Size != nil {
		t.Errorf("lod:far=model:body_far,wheel_*@14 = %+v", got)
	}
	got, err = parseLevelFlag("lod:2=lod:2%4")
	if err != nil {
		t.Fatal(err)
	}
	if got.Key != "lod:2" || got.File != "lod:2" || got.Nodes != nil || got.From != nil || got.Size == nil || *got.Size != 0.04 {
		t.Errorf("lod:2=lod:2%%4 = %+v", got)
	}
	got, err = parseLevelFlag("model=model:body,wheel_*")
	if err != nil {
		t.Fatal(err)
	}
	if got.Key != "model" || got.File != "model" || !reflect.DeepEqual(got.Nodes, []string{"body", "wheel_*"}) || got.From != nil {
		t.Errorf("model=model:body,wheel_* = %+v", got)
	}
	for _, bad := range []string{"far=model", "near=model", "model", "model=", "lod:far=model:", "lod:far=model@x", "lod:far=model%0", "lod:far=model:a,,b"} {
		if _, err := parseLevelFlag(bad); err == nil || err.Error() != "--lod wants KEY=FILE[:NODES][@FROM|%SIZE]" {
			t.Errorf("--lod %s: %v", bad, err)
		}
	}
}

// spiffa lod ASSET N prints a version's levels, a line each; --keep-detected
// registers the levels Spiffa detected, --lod gives new ones and --clear
// drops them.
func TestLodCommand(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := derivetest.Fixtures(t)
	e.publishFrom(files)
	e.ok("publish", "bodies", "--kind", "model", "--file", "model="+filepath.Join(files, "bodies.glb"))

	detected := "model  Model  model: body  (detected)\nlod:far  Far  model: body_far  (detected)\n"
	if got := e.ok("lod", "bodies", "1"); got != detected {
		t.Errorf("spiffa lod bodies 1:\n%s\nwant\n%s", got, detected)
	}
	e.ok("lod", "bodies", "1", "--keep-detected")
	want := "model  Model  model: body  (registered)\nlod:far  Far  model: body_far  (registered)\n"
	if got := e.ok("lod", "bodies", "1"); got != want {
		t.Errorf("spiffa lod bodies 1 after --keep-detected:\n%s\nwant\n%s", got, want)
	}

	want = "model  Model  model: body, wheel_*  (registered)\nlod:far  Far  model: body_far, wheel_*  from 14 m  (registered)\n"
	if got := e.ok("lod", "bodies", "1", "--lod", "model=model:body,wheel_*", "--lod", "lod:far=model:body_far,wheel_*@14"); got != want {
		t.Errorf("spiffa lod bodies 1 --lod …:\n%s\nwant\n%s", got, want)
	}
	if got := e.fails("lod", "bodies", "1", "--lod", "model=model:body", "--lod", "lod:far=model:roof"); !strings.Contains(got, "level lod:far: pattern roof matches no node of model") {
		t.Errorf("a pattern that matches no node: %s", got)
	}
	if got := e.fails("lod", "bodies", "1", "--clear", "--keep-detected"); !strings.Contains(got, "usage: spiffa lod") {
		t.Errorf("two changes at once: %s", got)
	}
	if got := e.ok("lod", "bodies", "1", "--clear"); got != detected {
		t.Errorf("spiffa lod bodies 1 --clear:\n%s\nwant\n%s", got, detected)
	}

	// publish registers levels with the version
	e.ok("publish", "bodies", "--file", "model="+filepath.Join(files, "bodies.glb"), "--lod", "model=model:body,wheel_*", "--lod", "lod:far=model:body_far,wheel_*%25")
	want = "model  Model  model: body, wheel_*  (registered)\nlod:far  Far  model: body_far, wheel_*  under 25 % of the view  (registered)\n"
	if got := e.ok("lod", "bodies", "2"); got != want {
		t.Errorf("spiffa lod bodies 2:\n%s\nwant\n%s", got, want)
	}
	if got := e.fails("publish", "bodies", "--file", "model="+filepath.Join(files, "bodies.glb"), "--lod", "far=model"); !strings.Contains(got, "--lod wants KEY=FILE[:NODES][@FROM|%SIZE]") {
		t.Errorf("publish --lod far=model: %s", got)
	}
}

// spiffa capture --lod draws a level: a key or a level's name sets role,
// near is model, auto and game set lod; a level the version lacks is
// refused, naming the version's levels.
func TestCaptureLodKeys(t *testing.T) {
	t.Parallel()
	from := 14.0
	v := api.VersionDetail{VersionBrief: api.VersionBrief{Number: 1}, LOD: &api.Levels{Source: "registered", Levels: []api.Level{
		{Key: "model", File: "model", Nodes: []string{"body"}},
		{Key: "lod:far", File: "model", Nodes: []string{"body_far"}, From: &from},
	}}}
	for flag, want := range map[string]string{
		"far": "role=lod:far", "Far": "role=lod:far", "lod:far": "role=lod:far",
		"model": "role=model", "near": "role=model",
		"auto": "lod=auto", "game": "lod=game",
	} {
		keys := url.Values{"role": {"model"}, "lod": {"game"}}
		if err := levelKeys(keys, v, flag); err != nil {
			t.Errorf("--lod %s: %v", flag, err)
			continue
		}
		if got, _ := url.QueryUnescape(keys.Encode()); got != want {
			t.Errorf("--lod %s: %s, want %s", flag, got, want)
		}
	}
	if err := levelKeys(url.Values{}, v, "roof"); err == nil || err.Error() != "no level roof in v1: model, lod:far" {
		t.Errorf("--lod roof: %v", err)
	}
}
