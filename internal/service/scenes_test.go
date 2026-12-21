package service_test

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/logtest"
	"github.com/spiffa/spiffa/internal/scene"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// sceneFile is a draw list for the scene tests, written to a file of dir
// named name: a straight 100 m path along +z from z = -50 to 50, 4 m wide,
// at x = shift, on flat ground (n = 21, size 120), with barn-3 at
// (10, 0, 4) and the props more.
func sceneFile(t *testing.T, dir, name string, shift float64, more ...scene.Prop) string {
	t.Helper()
	dl := scene.DrawList{Format: "spiffa-scene/3", Scene: "yard-t", Seed: 7, Size: 120, N: 21, Heights: make([]float64, 21*21),
		Path:  &scene.Path{Width: 4},
		Props: append([]scene.Prop{{ID: "barn-3", Kind: "barn", Asset: "barn", Kit: "architecture-kit.glb", Position: [3]float64{10, 0, 4}, Scale: 1}}, more...)}
	for z := -50.0; z <= 50; z += 10 {
		dl.Path.Points = append(dl.Path.Points, [3]float64{shift, 0, z})
	}
	raw, err := json.Marshal(dl)
	if err != nil {
		t.Fatal(err)
	}
	return writeFile(t, dir, name, string(raw))
}

// Scene anchors as the scene viewer writes them: a point 1 m left of the
// edge of sceneFile's path at x = 0, made in Map, and a Screenshot of it;
// and a point with only its path place, as one made on a version whose
// draw list is missing.
const (
	mapCamera   = `"camera": {"projection": "orthographic", "position": [3, 80, 0], "target": [3, 0, 0], "height": 60}`
	scenePoint  = `{"kind": "scene", "shape": "point", "point": [3, 0, 0], "target": {"kind": "ground"}, "path": {"along": 50, "side": "left", "fromEdge": 1, "above": 0}, "near": {"id": "barn-3", "kind": "barn", "distance": 8.06}, ` + mapCamera + `, "view": {"role": "scene:7", "mode": "map"}}`
	sceneShot   = `{"kind": "scene", "shape": "screenshot", ` + mapCamera + `, "screenshot": {"image": [1400, 900], "panels": [{"label": "A", "asset": "scene-yard-t", "version": 1, "role": "scene:7"}]}}`
	sceneStored = `{"kind": "scene", "shape": "point", "point": [3, 0, 0], "path": {"along": 50, "side": "left", "fromEdge": 1}}`
)

// sceneNote starts a thread on version n of slug's draw list scene:7.
func sceneNote(t *testing.T, svc *service.Service, slug string, n int, body, anchor string) api.Thread {
	t.Helper()
	th, err := svc.NewThread(t.Context(), owner, "", slug, service.NewThreadInput{Version: n, FileRole: "scene:7", Anchor: json.RawMessage(anchor), Body: body})
	if err != nil {
		t.Fatalf("%s: %v", body, err)
	}
	return th
}

// A thread on a scene takes no anchor, for a general comment, or a scene
// anchor scene.ParseAnchor takes; anything else is a 400 with its reason.
func TestSceneAnchorRefusedOnNewThread(t *testing.T) {
	svc, _ := newService(t)
	publish(t, svc, agent, "scene-yard-t", service.PublishInput{Kind: "scene", Files: []service.FileInput{{Path: sceneFile(t, t.TempDir(), "yard-t.json", 0), Role: "scene:7"}}})
	for _, anchor := range []string{``, `null`, scenePoint, sceneShot, sceneStored,
		`{"kind": "scene", "shape": "span", "span": {"from": 40, "to": 75, "side": "left"}}`} {
		if _, err := svc.NewThread(t.Context(), owner, "", "scene-yard-t", service.NewThreadInput{FileRole: "scene:7", Anchor: json.RawMessage(anchor), Body: "x"}); err != nil {
			t.Errorf("NewThread with %s: %v", anchor, err)
		}
	}
	for _, anchor := range []string{
		`{"kind": "model", ` + testCamera + `}`,
		`{"kind": "scene", "shape": "point", "point": [3, 0, 0], "path": {"along": 50, "side": "left", "fromEdge": 1}, "import": {"source": "notes"}}`,
		`{"kind": "scene", "shape": "span", "span": {"from": 75, "to": 40, "side": "left"}}`,
		`{"kind": "scene", "shape": "screenshot", "camera": {"projection": "orthographic", "position": [3, 80, 0], "target": [3, 0, 0]}, "screenshot": {"image": [1400, 900], "panels": []}}`,
		`[1, 2]`,
	} {
		_, refused := scene.ParseAnchor(json.RawMessage(anchor))
		_, err := svc.NewThread(t.Context(), owner, "", "scene-yard-t", service.NewThreadInput{FileRole: "scene:7", Anchor: json.RawMessage(anchor), Body: "x"})
		if kind, _ := service.Failure(err); refused == nil || kind != service.Invalid || err.Error() != refused.Error() {
			t.Errorf("NewThread with %s: %v, want a 400 %v", anchor, err, refused)
		}
	}
}

// A scene thread's spot is in words, as the CLI and MCP show it, also on a
// version whose draw list is missing.
func TestSceneThreadWords(t *testing.T) {
	svc, st := newService(t)
	publish(t, svc, agent, "scene-yard-t", service.PublishInput{Kind: "scene", Files: []service.FileInput{{Path: sceneFile(t, t.TempDir(), "yard-t.json", 0), Role: "scene:7"}}})
	missingDrawList(t, st, "scene-yard-t")
	want := map[string]string{
		"a point":                   "scene:7 at (3.0, 0.0, 0.0), 50.0 m along the path, 1.0 m off its left edge, on ground, near barn-3 (barn) 8.1 m away; camera map",
		"a point by its path place": "scene:7 at (3.0, 0.0, 0.0), 50.0 m along the path, 1.0 m off its left edge",
	}
	if th := sceneNote(t, svc, "scene-yard-t", 1, "a point", scenePoint); th.Words != want["a point"] {
		t.Errorf("a new thread's words: %q, want %q", th.Words, want["a point"])
	}
	sceneNote(t, svc, "scene-yard-t", 2, "a point by its path place", sceneStored)
	for _, th := range threadsOf(t, svc, "scene-yard-t") {
		if w := want[th.Comments[0].Body]; th.Words != w {
			t.Errorf("%s in words: %q, want %q", th.Comments[0].Body, th.Words, w)
		}
	}
}

// missingDrawList adds a version of slug whose draw list scene:7 is
// missing, as an import makes one, and returns its number.
func missingDrawList(t *testing.T, st *store.Store, slug string) int {
	t.Helper()
	var v store.Version
	err := st.Write(t.Context(), func(tx *store.Tx) error {
		a, err := tx.AssetBySlug("", slug)
		if err != nil {
			return err
		}
		if v, err = tx.AddVersion(store.Version{AssetID: a.ID}); err != nil {
			return err
		}
		_, err = tx.AddMissingFile(store.File{VersionID: v.ID, Role: "scene:7", Name: "yard-t.json"}, "not found when it was imported")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return v.Number
}

// A scene thread is placed on the version on screen by its draw list of
// the thread's role: a spot the path moved is moved, with its anchor at
// the new place; a Screenshot is current only on the very draw list it was
// made on; a spot is compared with the draw list it was written on, and
// one written on a version whose draw list is missing is carried by its
// path place and height alone; a draw list that is missing makes the spots
// on it outdated, and one that cannot be read unknown, which is logged.
func TestScenePlacementMovedCarriesAnchor(t *testing.T) {
	logged := logtest.Capture(t)
	svc, st := newService(t)
	dir := t.TempDir()
	publishScene := func(files ...service.FileInput) {
		t.Helper()
		publish(t, svc, agent, "scene-yard-t", service.PublishInput{Kind: "scene", Files: files})
	}
	v1 := sceneFile(t, dir, "v1.json", 0)
	publishScene(service.FileInput{Path: v1, Role: "scene:7"})
	// the path 1 m over, beside another seed's draw list that is v1's file
	publishScene(service.FileInput{Path: v1, Role: "scene:8"}, service.FileInput{Path: sceneFile(t, dir, "v2.json", 1), Role: "scene:7"})
	publishScene(service.FileInput{Path: sceneFile(t, dir, "v3.json", 0), Role: "scene:7"}) // v1's file again
	missingDrawList(t, st, "scene-yard-t")                                                  // v4
	publishScene(service.FileInput{Path: writeFile(t, dir, "v5.json", `{"format": "spiffa-scene/3", "path": {"points": []}}`), Role: "scene:7"})
	// a planter came by the spot, which only v1's file shows
	planter := scene.Prop{ID: "planter-1", Kind: "planter", Position: [3]float64{4, 0, 1}, Scale: 1}
	publishScene(service.FileInput{Path: sceneFile(t, dir, "v6.json", 0, planter), Role: "scene:7"})
	sceneNote(t, svc, "scene-yard-t", 1, "a point", scenePoint)
	sceneNote(t, svc, "scene-yard-t", 1, "a screenshot", sceneShot)
	sceneNote(t, svc, "scene-yard-t", 4, "a point by its path place", sceneStored)
	if _, err := svc.NewThread(t.Context(), owner, "", "scene-yard-t", service.NewThreadInput{Version: 1, Body: "a general comment"}); err != nil {
		t.Fatal(err)
	}

	for on, want := range map[int]map[string]string{
		1: {"a point": "current", "a screenshot": "current", "a point by its path place": "current", "a general comment": "none"},
		2: {"a point": "moved", "a screenshot": "outdated", "a point by its path place": "moved", "a general comment": "none"},
		3: {"a point": "current", "a screenshot": "current", "a point by its path place": "current", "a general comment": "none"},
		4: {"a point": "outdated", "a screenshot": "outdated", "a point by its path place": "current", "a general comment": "none"},
		5: {"a point": "unknown", "a screenshot": "outdated", "a point by its path place": "unknown", "a general comment": "none"},
		6: {"a point": "outdated", "a screenshot": "outdated", "a point by its path place": "current", "a general comment": "none"},
	} {
		for body, th := range placedOn(t, svc, "scene-yard-t", on) {
			if th.Placement != want[body] {
				t.Errorf("%s on v%d: %s, want %s", body, on, th.Placement, want[body])
			}
			raw, err := json.Marshal(th)
			if err != nil {
				t.Fatal(err)
			}
			if moved := th.Placement == "moved"; moved != (th.PlacedAnchor != nil) || moved != strings.Contains(string(raw), `"placedAnchor":`) {
				t.Errorf("%s on v%d, %s: placedAnchor %s", body, on, th.Placement, th.PlacedAnchor)
			}
		}
	}
	if want := "the draw list v5.json of scene-yard-t for placing its threads"; !strings.Contains(logged.String(), want) {
		t.Errorf("the log %q does not say %q", logged, want)
	}

	// moved, a spot keeps its path place on the path 1 m over
	for body, th := range placedOn(t, svc, "scene-yard-t", 2) {
		if th.Placement != "moved" {
			continue
		}
		placed, err := scene.ParseAnchor(th.PlacedAnchor)
		if err != nil {
			t.Fatalf("%s's placedAnchor %s: %v", body, th.PlacedAnchor, err)
		}
		p, r := placed.Point, placed.Path
		if math.Hypot(p[0]-4, p[2]) > 1e-9 || p[1] != 0 || r == nil || math.Abs(r.Along-50) > 1e-9 || r.Side != "left" || math.Abs(r.FromEdge-1) > 1e-9 {
			t.Errorf("%s moved to %s, want (4, 0, 0), 50 m along on the left, 1 m off the edge", body, th.PlacedAnchor)
		}
		if !jsonEqual(th.Anchor, json.RawMessage(map[string]string{"a point": scenePoint, "a point by its path place": sceneStored}[body])) {
			t.Errorf("%s's anchor changed: %s", body, th.Anchor)
		}
	}
}

// A scene published with a scene style must name one the project's
// allowed spiffa.json has; one it has is the asset's meta.sceneStyle.
func TestPublishSceneStyleMustBeAllowed(t *testing.T) {
	svc, _ := newService(t)
	r, id := projectRepo(t, svc)
	r.Commit("town.json", `{"shapes":{}}`, "town")
	r.Commit("yard.json", `{"tilts":["fence"]}`, "yard")
	allowSettings(t, svc, r, id, map[string]any{"sceneStyles": map[string]string{"town": "town.json", "yard": "yard.json"}})
	in := func(style string) service.PublishInput {
		return service.PublishInput{Kind: "scene", SceneStyle: style,
			Files: []service.FileInput{{Path: sceneFile(t, t.TempDir(), "yard-t.json", 0), Role: "scene:7"}}}
	}
	_, err := svc.Publish(t.Context(), agent, r.Dir, "scene-yard-t", in("lake"))
	if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), "town, yard") {
		t.Errorf("an unknown style: %v, want an ErrInvalid naming town, yard", err)
	}
	if _, err := svc.Publish(t.Context(), agent, r.Dir, "scene-yard-t", in("yard")); err != nil {
		t.Fatal(err)
	}
	a, err := svc.GetAsset(t.Context(), r.Dir, "scene-yard-t")
	var meta struct {
		SceneStyle string `json:"sceneStyle"`
	}
	if err != nil || json.Unmarshal(a.Meta, &meta) != nil || meta.SceneStyle != "yard" || a.SceneStyle != "yard" {
		t.Errorf("the asset = %+v, %v, want meta.sceneStyle yard", a, err)
	}
}
