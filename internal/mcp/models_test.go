package mcp_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	spiffamcp "github.com/spiffa/spiffa/internal/mcp"
	"github.com/spiffa/spiffa/internal/scene"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// camera is a model note's camera, front-3/4 left of the model.
const camera = `"camera": {"position": [1, 1.6, 1], "target": [0, 1.6, 0], "fov": 28, "projection": "perspective"}`

// pin is a pin on the model's node at point, as a hit gives it.
func pin(node string, point [3]float64) map[string]any {
	return map[string]any{"point": point, "normal": []float64{0, 0, 1}, "node": node, "mesh": node[strings.LastIndex(node, "/")+1:],
		"triangle": 0, "barycentric": []float64{0.2, 0.3, 0.5}, "file": "original"}
}

// images are a result's pictures, in order.
func images(res *mcp.CallToolResult) []*mcp.ImageContent {
	var out []*mcp.ImageContent
	for _, c := range res.Content {
		if ic, ok := c.(*mcp.ImageContent); ok {
			out = append(out, ic)
		}
	}
	return out
}

// publishModel publishes the next version of a model asset from a fixture,
// with extra, through MCP.
func (e *env) publishModel(cs *mcp.ClientSession, slug, fixture string, extra map[string]any) string {
	e.t.Helper()
	args := map[string]any{"project": e.dir, "asset": slug, "kind": "model",
		"files": []map[string]any{{"path": filepath.Join(derivetest.Fixtures(e.t), fixture), "role": "model"}}}
	for k, v := range extra {
		args[k] = v
	}
	return ok(e.t, cs, "publish_version", args)
}

// A Screenshot thread gives an agent its words, the marked picture, and a
// crop around each of its pins; a Screenshot too large to crop gives none,
// and says so.
func TestMCPThreadsReturnScreenshotAndCrops(t *testing.T) {
	e := newDerivingEnv(t)
	cs := e.connect("", nil)
	e.publishModel(cs, "hero", "box.glb", nil)
	screenshot := func(picture []byte) api.Thread {
		t.Helper()
		pins := []map[string]any{
			{"n": 1, "screen": []int{200, 300}, "text": "the corner", "panel": 0, "pin": pin("box", [3]float64{0.5, 0.25, 0.5})},
			{"n": 2, "screen": []int{1300, 800}, "text": "", "panel": 0, "pin": nil},
		}
		var th api.Thread
		e.owner(http.MethodPost, "/api/assets/hero/-/threads", map[string]any{"body": "1. the corner",
			"anchor":      json.RawMessage(`{"kind": "model", ` + camera + `, "view": {"role": "model", "size": [1400, 900]}, "screenshot": {"image": [1400, 900], "panels": [{"label": "A · v1", "asset": "hero", "version": 1, "role": "model", "profile": "three"}]}}`),
			"data":        map[string]any{"pins": pins, "shapes": []any{}},
			"attachments": []map[string]any{{"path": e.file("shot.png", picture), "role": "screenshot"}}}, http.StatusCreated, &th)
		return th
	}
	th := screenshot(pngOf(1400, 900))

	for _, res := range []*mcp.CallToolResult{
		call(t, cs, "get_thread", map[string]any{"id": th.ID}),
		call(t, cs, "list_threads", map[string]any{"project": e.dir, "asset": "hero"}),
	} {
		got := images(res)
		if res.IsError || len(got) != 3 {
			t.Fatalf("%d pictures, error %t, want the screenshot and two crops: %s", len(got), res.IsError, textOf(res))
		}
		for i, want := range [][2]int{{1400, 900}, {512, 512}, {512, 512}} {
			img, err := png.Decode(bytes.NewReader(got[i].Data))
			if err != nil {
				t.Fatalf("picture %d: %v", i+1, err)
			}
			if size := img.Bounds().Size(); size.X != want[0] || size.Y != want[1] {
				t.Errorf("picture %d is %v, want %d×%d", i+1, size, want[0], want[1])
			}
		}
		text := textOf(res)
		for _, want := range []string{
			"At: screenshot 1400×900, 2 pins: 1 box (0.500, -0.500, 0.250), 2 off the model; camera front-3/4 left",
			"Attached: screenshot, a picture (image/png, ",
			"Crop of the screenshot around pin 1, shown below",
			"Crop of the screenshot around pin 2, shown below",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("the thread does not say %q:\n%s", want, text)
			}
		}
	}

	// 8000 × 7000 is 56 megapixels: the picture is not decoded for crops
	huge := screenshot(spiffamcp.PNGClaiming(8000, 7000, 8, 6))
	res := call(t, cs, "get_thread", map[string]any{"id": huge.ID})
	text := textOf(res)
	if len(images(res)) != 0 || !strings.Contains(text, "a picture too large to show here") ||
		!strings.Contains(text, "The screenshot is too large to crop (over 50 megapixels): its pins have no crops") {
		t.Errorf("a screenshot too large to crop: %d pictures:\n%s", len(images(res)), text)
	}
}

// A thread on a model says where it stands on the version asked for, the
// asset's latest unless an agent names one: a pin on hand_L written on v1
// is outdated on v2, which moved hand_L, and current on v1; one on the
// head is current on both. A wait gives the thread placed on the latest.
func TestMCPThreadsShowPlacement(t *testing.T) {
	e := newDerivingEnv(t)
	cs := e.connect("", nil)
	e.publishModel(cs, "hero", "parts-v1.glb", nil)
	e.publishModel(cs, "hero", "parts-v2.glb", nil)
	for n := 1; n <= 2; n++ {
		for until := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			var stats api.VersionStats
			e.owner(http.MethodGet, fmt.Sprintf("/api/assets/hero/-/versions/%d/stats", n), nil, http.StatusOK, &stats)
			if stats.State == "done" {
				break
			}
			if stats.State == "failed" || time.Now().After(until) {
				t.Fatalf("the stats of v%d: %+v", n, stats)
			}
		}
	}
	note := func(node string, point [3]float64) api.Thread {
		t.Helper()
		anchor, err := json.Marshal(map[string]any{"kind": "model", "pin": pin(node, point),
			"camera": map[string]any{"position": []float64{1, 1.6, 1}, "target": []float64{0, 1.6, 0}, "fov": 28, "projection": "perspective"}})
		if err != nil {
			t.Fatal(err)
		}
		var th api.Thread
		e.owner(http.MethodPost, "/api/assets/hero/-/threads", map[string]any{"version": 1, "body": "look at " + node, "anchor": json.RawMessage(anchor)},
			http.StatusCreated, &th)
		return th
	}
	hand := note("figure/hand_L", [3]float64{0.25, 0.8, 0.02})
	head := note("figure/head", [3]float64{0, 1.6, 0.1})

	for _, c := range []struct {
		thread api.Thread
		on     int
		want   string
	}{
		{hand, 0, "\nOutdated on v2: the mesh changed since the note\n"},
		{hand, 2, "\nOutdated on v2: the mesh changed since the note\n"},
		{hand, 1, "\nCurrent on v1\n"},
		{head, 0, "\nCurrent on v2\n"},
	} {
		args := map[string]any{"id": c.thread.ID}
		if c.on != 0 {
			args["on"] = c.on
		}
		if got := ok(t, cs, "get_thread", args); !strings.Contains(got, c.want) {
			t.Errorf("get_thread of %s on %d does not say %q:\n%s", c.thread.Comments[0].Body, c.on, c.want, got)
		}
	}
	list := ok(t, cs, "list_threads", map[string]any{"project": e.dir, "asset": "hero"})
	if strings.Count(list, "\nOutdated on v2: the mesh changed since the note\n") != 1 || strings.Count(list, "\nCurrent on v2\n") != 1 {
		t.Errorf("list_threads does not place each thread on v2:\n%s", list)
	}
	if list := ok(t, cs, "list_threads", map[string]any{"project": e.dir}); strings.Count(list, "on v2") != 2 {
		t.Errorf("list_threads of every asset does not place each thread on its asset's latest:\n%s", list)
	}
	if list := ok(t, cs, "list_threads", map[string]any{"project": e.dir, "asset": "hero", "on": 1}); strings.Count(list, "\nCurrent on v1\n") != 2 {
		t.Errorf("list_threads on v1:\n%s", list)
	}

	// the owner's reply on the old pin reaches a wait placed on the latest,
	// as get_thread gives it
	ok(t, cs, "list_threads", map[string]any{"project": e.dir, "asset": "hero", "since_cursor": true, "session": "w"})
	e.owner(http.MethodPost, "/api/threads/"+hand.ID+"/comments", map[string]any{"body": "still too low"}, http.StatusCreated, nil)
	got := ok(t, cs, "wait_for_feedback", map[string]any{"project": e.dir, "asset": "hero", "session": "w", "timeout_s": 5})
	for _, want := range []string{"The owner replied on thread " + hand.ID, "\nOutdated on v2: the mesh changed since the note\n", "still too low"} {
		if !strings.Contains(got, want) {
			t.Errorf("wait_for_feedback does not say %q:\n%s", want, got)
		}
	}
}

// A note on a model without a picture of its own gets Spiffa's shot from its
// camera: get_thread says it is being drawn until it is made, then sends
// it, or says that Spiffa could not draw it.
func TestMCPThreadsGiveSpiffasShot(t *testing.T) {
	e := newDerivingEnv(t)
	cs := e.connect("", nil)
	e.publishModel(cs, "hero", "box.glb", nil)
	var v api.VersionDetail
	e.owner(http.MethodGet, "/api/assets/hero/-/versions/1", nil, http.StatusOK, &v)
	model := v.Files[0].Hash
	// a note from its own camera, whose shot get_thread asks for
	note := func(x float64) api.Thread {
		t.Helper()
		var th api.Thread
		e.owner(http.MethodPost, "/api/assets/hero/-/threads", map[string]any{"body": "from here", "anchor": map[string]any{"kind": "model",
			"camera": map[string]any{"position": []float64{x, 1.6, 1}, "target": []float64{0, 1.6, 0}, "fov": 28, "projection": "perspective"}}},
			http.StatusCreated, &th)
		res := call(t, cs, "get_thread", map[string]any{"id": th.ID})
		if text := textOf(res); len(images(res)) != 0 || !strings.Contains(text, "\nPreview from the note's camera: being drawn; get_thread shows it once it is made") {
			t.Errorf("a shot not made yet: %d pictures:\n%s", len(images(res)), text)
		}
		return th
	}

	drawn := note(1)
	derivetest.FinishDerived(t, e.cfg.Home, model, derive.ModelShotRecipe, pngOf(800, 600))
	res := call(t, cs, "get_thread", map[string]any{"id": drawn.ID})
	if got := images(res); len(got) != 1 || !strings.Contains(textOf(res), "\nPreview from the note's camera, drawn in Three.js, shown below") {
		t.Fatalf("a shot made: %d pictures:\n%s", len(got), textOf(res))
	}
	if img, err := png.Decode(bytes.NewReader(images(res)[0].Data)); err != nil || img.Bounds().Dx() != 800 || img.Bounds().Dy() != 600 {
		t.Errorf("the shot sent: %v, %v", err, img.Bounds())
	}

	failed := note(-1)
	derivetest.FailDerived(t, e.cfg.Home, model, derive.ModelShotRecipe, "the page did not draw")
	if got := ok(t, cs, "get_thread", map[string]any{"id": failed.ID}); !strings.Contains(got, "\nPreview from the note's camera: Spiffa could not draw it") {
		t.Errorf("a shot that failed:\n%s", got)
	}
}

// A note on a scene without a picture of its own gets Spiffa's shot from its
// camera too, as a model's: being drawn until it is made, then sent.
func TestMCPSceneThreadsGiveSpiffasShot(t *testing.T) {
	e := newDerivingEnv(t)
	cs := e.connect("", nil)
	dl := scene.DrawList{Format: "spiffa-scene/3", Scene: "yard-t", Seed: 7, Path: &scene.Path{Width: 4}, Size: 120, N: 21, Heights: make([]float64, 21*21)}
	for z := -50.0; z <= 50; z += 10 {
		dl.Path.Points = append(dl.Path.Points, [3]float64{0, 0, z})
	}
	raw, err := json.Marshal(dl)
	if err != nil {
		t.Fatal(err)
	}
	ok(t, cs, "publish_version", map[string]any{"project": e.dir, "asset": "scene-yard-t", "kind": "scene",
		"files": []map[string]any{{"path": e.file("yard-t.json", raw), "role": "scene:7"}}})
	var v api.VersionDetail
	e.owner(http.MethodGet, "/api/assets/scene-yard-t/-/versions/1", nil, http.StatusOK, &v)
	var th api.Thread
	e.owner(http.MethodPost, "/api/assets/scene-yard-t/-/threads", map[string]any{"body": "the bank", "anchor": map[string]any{
		"kind": "scene", "shape": "point", "point": []float64{3, 0, 0}, "path": map[string]any{"along": 50, "side": "left", "fromEdge": 1},
		"camera": map[string]any{"projection": "perspective", "position": []float64{-40, 30, -20}, "target": []float64{3, 0, 0}, "fov": 50}}},
		http.StatusCreated, &th)
	res := call(t, cs, "get_thread", map[string]any{"id": th.ID})
	if text := textOf(res); len(images(res)) != 0 || !strings.Contains(text, "\nPreview from the note's camera: being drawn; get_thread shows it once it is made") {
		t.Errorf("a scene shot not made yet: %d pictures:\n%s", len(images(res)), text)
	}
	derivetest.FinishDerived(t, e.cfg.Home, v.Files[0].Hash, derive.SceneShotRecipe, pngOf(800, 600))
	res = call(t, cs, "get_thread", map[string]any{"id": th.ID})
	if got := images(res); len(got) != 1 || !strings.Contains(textOf(res), "\nPreview from the note's camera, drawn in Three.js, shown below") {
		t.Errorf("a scene shot made: %d pictures:\n%s", len(got), textOf(res))
	}
}

// publish_version takes a render profile as {id}, the newest done build of
// its default arguments, {id, args}, the newest of those, or {id, build},
// and the version records the exact build; with no done build of the
// arguments the refusal says how to make one.
func TestMCPPublishWithProfileBuild(t *testing.T) {
	e := newDerivingEnv(t)
	cs := e.connect("", nil)
	dir := derivetest.FakeFolder(t, "A")
	err := e.st.Write(t.Context(), func(tx *store.Tx) error {
		_, err := tx.PutProfile(store.Profile{ID: "fake", Form: "folder", Path: dir, BuildCommand: strings.Fields(derivetest.FakeBuild),
			ArgDefaults: map[string]string{"copy": "main"}, Out: derivetest.FakeOut, Entry: derivetest.FakeEntry})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	build := func(args map[string]string) api.ProfileBuild {
		t.Helper()
		var b api.ProfileBuild
		e.owner(http.MethodPost, "/api/profiles/fake/builds", map[string]any{"args": args}, http.StatusAccepted, &b)
		derivetest.Eventually(t, "build "+b.ID+" to finish", func() bool {
			e.owner(http.MethodGet, "/api/profiles/fake/builds/"+b.ID, nil, http.StatusOK, &b)
			return b.State == "done" || b.State == "failed"
		})
		if b.State != "done" {
			t.Fatalf("the build: %+v", b)
		}
		return b
	}
	main, tryX := build(nil), build(map[string]string{"copy": "try-x"})

	for n, c := range []struct {
		profile map[string]any
		want    string
	}{
		{map[string]any{"id": "fake"}, main.Build},
		{map[string]any{"id": "fake", "args": map[string]string{"copy": "try-x"}}, tryX.Build},
		{map[string]any{"id": "fake", "build": tryX.Build[:12]}, tryX.Build},
	} {
		e.publishModel(cs, "hero", "box.glb", map[string]any{"profile": c.profile})
		var v api.VersionDetail
		e.owner(http.MethodGet, fmt.Sprintf("/api/assets/hero/-/versions/%d", n+1), nil, http.StatusOK, &v)
		if want := `{"id":"fake","build":"` + c.want + `"}`; string(v.Profile) != want || v.Build == nil || v.Build.Build != c.want {
			t.Errorf("published with %v: %s (build %+v), want %s", c.profile, v.Profile, v.Build, want)
		}
	}
	args := map[string]any{"project": e.dir, "asset": "hero", "files": []map[string]any{{"path": filepath.Join(derivetest.Fixtures(t), "box.glb"), "role": "model"}},
		"profile": map[string]any{"id": "fake", "args": map[string]string{"copy": "nope"}}}
	if got := failure(t, cs, "publish_version", args); got != "fake has no done build of copy nope: build it first (spiffa profile build fake --copy nope)" {
		t.Errorf("publish_version without a done build: %q", got)
	}
}

// Agents attach local files to a new thread or a reply, each with a
// role (attachment unless given) and a name (its base name unless given);
// a thread names each attachment by its name and role.
func TestMCPAttachesFiles(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	e.publish(cs, "char-06", nil)
	notes := e.file("notes.txt", []byte("see the hat"))
	front := e.file("front-render.png", pngOf(40, 30))
	started := ok(t, cs, "new_thread", map[string]any{"project": e.dir, "asset": "char-06", "text": "which hat?",
		"attachments": []map[string]any{{"path": notes}, {"path": front, "role": "screenshot", "name": "front.png"}}})
	id := strings.Fields(started)[1]
	ok(t, cs, "reply", map[string]any{"thread": id, "text": "the other one", "attachments": []map[string]any{{"path": e.file("back.png", pngOf(20, 10))}}})

	res := call(t, cs, "get_thread", map[string]any{"id": id})
	text := textOf(res)
	for _, want := range []string{
		"Attached: notes.txt (attachment), text/plain",
		"Attached: front.png (screenshot), a picture (image/png, ",
		"Attached: back.png (attachment), a picture (image/png, ",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("get_thread does not say %q:\n%s", want, text)
		}
	}
	if len(images(res)) != 2 {
		t.Errorf("get_thread sent %d pictures, want 2", len(images(res)))
	}
	if got := failure(t, cs, "reply", map[string]any{"thread": id, "text": "x", "attachments": []map[string]any{{"path": testenv.SystemFile()}}}); !strings.Contains(got, "outside the allowed folders") {
		t.Errorf("an attachment outside the allowed folders: %q", got)
	}
}
