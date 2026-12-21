package service_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/logtest"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// Where model threads written on parts-v1 stand on parts-v2, whose hand_L
// alone moved: a surface reference is current while its mesh's hash is the
// same, outdated once it changed, unknown while stats are pending or when it
// names no node; a thread is outdated when any reference is, and one with
// no reference has no placement to show.
func TestPlacement(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v1.glb"), Role: "model"})
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v2.glb"), Role: "model"})
	note := func(body, anchor, data string) {
		t.Helper()
		in := service.NewThreadInput{Version: 1, Anchor: json.RawMessage(anchor), Body: body}
		if data != "" {
			in.Data = json.RawMessage(data)
		}
		if _, err := d.svc.NewThread(t.Context(), owner, "", "hero", in); err != nil {
			t.Fatal(err)
		}
	}
	screenshot := `{"kind": "model", ` + testCamera + `, "view": {"role": "model", "size": [1400, 900]}, "screenshot": {"image": [1400, 900], "panels": [{"label": "A", "asset": "hero", "version": 1, "role": "model"}]}}`
	pins := func(nodes ...string) string {
		var at []pinAt
		for _, node := range nodes {
			at = append(at, pinAt{0, node})
		}
		return screenshotPins(at...)
	}
	// written while v1's stats are pending: the pins have no meshHash, so
	// v1's stats are read for them
	note("a pin on hand_L", pinOn("figure/hand_L"), "")
	note("a pin on head", pinOn("figure/head"), "")
	note("a Screenshot on head and hand_L", screenshot, pins("figure/head", "figure/hand_L"))
	note("a Screenshot on head", screenshot, pins("figure/head"))
	note("a Screenshot off the model", screenshot, pins())
	note("an Adjust on shoe_L", `{"kind": "model", "adjust": `+adjustWith(map[string]any{"parts": map[string]any{"shoe_L": adjustPart(nil)}})+`}`, "")
	note("a camera-only note", `{"kind": "model", `+testCamera+`}`, "")
	note("a general comment", `null`, "")
	// the import wrote its threads through the store
	asset, err := d.st.AssetBySlug(t.Context(), "", "hero")
	if err != nil {
		t.Fatal(err)
	}
	v1, err := d.st.VersionByNumber(t.Context(), asset.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	err = d.st.Write(t.Context(), func(tx *store.Tx) error {
		_, err := tx.NewThread(store.NewThread{AssetID: asset.ID, VersionID: v1.ID, AuthorID: "owner", Body: "an imported pin without node", Imported: true,
			Anchor: json.RawMessage(`{"kind": "model", "pin": {"point": [0, 1, 0]}, ` + testCamera + `}`)})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	placements := func(on int) map[string]string {
		t.Helper()
		threads, err := d.svc.Threads(t.Context(), "", "hero", service.ThreadQuery{On: on})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, th := range threads {
			out[th.Comments[0].Body] = th.Placement
		}
		return out
	}
	// stats pending
	for body, got := range placements(2) {
		want := "unknown"
		switch body {
		case "a Screenshot off the model", "a camera-only note", "a general comment":
			want = "none"
		}
		if got != want {
			t.Errorf("%s on v2 while the stats are made: %s, want %s", body, got, want)
		}
	}

	d.run(t)
	d.meshHashes(t, "hero", 1)
	d.meshHashes(t, "hero", 2)
	// written since v1's stats were made: the pin has its meshHash
	note("a pin on hand_L with its mesh hash", pinOn("figure/hand_L"), "")
	want := map[string]string{
		"a pin on hand_L":                    "outdated",
		"a pin on hand_L with its mesh hash": "outdated",
		"a pin on head":                      "current",
		"a Screenshot on head and hand_L":    "outdated",
		"a Screenshot on head":               "current",
		"a Screenshot off the model":         "none",
		"an Adjust on shoe_L":                "current",
		"a camera-only note":                 "none",
		"a general comment":                  "none",
		"an imported pin without node":       "unknown",
	}
	got := placements(2)
	for body, w := range want {
		if got[body] != w {
			t.Errorf("%s on v2: %q, want %s", body, got[body], w)
		}
	}
	// on the version they were written on, a thread with a reference is
	// current
	for body, placed := range placements(1) {
		w := "current"
		if want[body] == "none" {
			w = "none"
		}
		if placed != w {
			t.Errorf("%s on v1: %s, want %s", body, placed, w)
		}
	}
	// without a version on screen there is no placement
	if threads := threadsOf(t, d.svc, "hero"); threads[0].Placement != "" {
		t.Errorf("a thread listed without on: placement %q, want none given", threads[0].Placement)
	}
	if _, err := d.svc.Threads(t.Context(), "", "hero", service.ThreadQuery{On: 9}); err == nil {
		t.Error("threads on a version the asset does not have: no error")
	}
	if _, err := d.svc.Threads(t.Context(), "", "", service.ThreadQuery{On: 1}); err == nil {
		t.Error("threads of every asset on a version: no error")
	}

	// agents read each thread placed on its asset's latest version, or on
	// the version they name
	all, err := d.svc.Threads(t.Context(), "", "", service.ThreadQuery{OnLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, th := range all {
		if body := th.Comments[0].Body; th.Placement != want[body] || th.PlacedOn != 2 {
			t.Errorf("%s on the latest: %q on v%d, want %s on v2", body, th.Placement, th.PlacedOn, want[body])
		}
	}
	for _, c := range []struct {
		on, placedOn int
		placed       string
	}{{0, 2, "outdated"}, {1, 1, "current"}, {2, 2, "outdated"}} {
		th, err := d.svc.ThreadOn(t.Context(), all[0].ID, c.on)
		if err != nil {
			t.Fatal(err)
		}
		if th.Placement != c.placed || th.PlacedOn != c.placedOn || th.Comments[0].Body != "a pin on hand_L" {
			t.Errorf("ThreadOn(%d): %s, %q on v%d, want %s on v%d", c.on, th.Comments[0].Body, th.Placement, th.PlacedOn, c.placed, c.placedOn)
		}
	}
	if _, err := d.svc.ThreadOn(t.Context(), all[0].ID, 9); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a thread on a version the asset does not have: %v", err)
	}
}

// A pose is where a note's spots were seen, not which mesh they are on:
// TestPlacement's notes written at a pose stand on parts-v2 as they do
// without one.
func TestPlacementIgnoresPose(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v1.glb"), Role: "model"})
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v2.glb"), Role: "model"})
	d.run(t)
	d.meshHashes(t, "hero", 1)
	d.meshHashes(t, "hero", 2)
	screenshot := `{"kind": "model", ` + testCamera + `, "view": {"role": "model", "size": [1400, 900]}, "screenshot": {"image": [1400, 900], "panels": [{"label": "A", "asset": "hero", "version": 1, "role": "model"}]}}`
	pins := func(nodes ...string) string {
		var at []pinAt
		for _, node := range nodes {
			at = append(at, pinAt{0, node})
		}
		return screenshotPins(at...)
	}
	pose := `{"clip": "wave", "time": 1.24, "shapes": "manual", "morphs": {"Grip.R": 1}}`
	want := map[string]string{}
	for _, c := range []struct {
		body, anchor, data, placed string
	}{
		{"a pin on hand_L", pinOn("figure/hand_L"), "", "outdated"},
		{"a pin on head", pinOn("figure/head"), "", "current"},
		{"a Screenshot on head and hand_L", screenshot, pins("figure/head", "figure/hand_L"), "outdated"},
		{"a Screenshot on head", screenshot, pins("figure/head"), "current"},
		{"a Screenshot off the model", screenshot, pins(), "none"},
		{"an Adjust on shoe_L", `{"kind": "model", "adjust": ` + adjustWith(map[string]any{"parts": map[string]any{"shoe_L": adjustPart(nil)}}) + `}`, "", "current"},
		{"a camera-only note", `{"kind": "model", ` + testCamera + `}`, "", "none"},
	} {
		in := service.NewThreadInput{Version: 1, Anchor: json.RawMessage(withPose(c.anchor, pose)), Body: c.body}
		if c.data != "" {
			in.Data = json.RawMessage(c.data)
		}
		if _, err := d.svc.NewThread(t.Context(), owner, "", "hero", in); err != nil {
			t.Fatalf("%s: %v", c.body, err)
		}
		want[c.body] = c.placed
	}
	threads, err := d.svc.Threads(t.Context(), "", "hero", service.ThreadQuery{On: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(threads) != len(want) {
		t.Fatalf("%d threads, want %d", len(threads), len(want))
	}
	for _, th := range threads {
		if body := th.Comments[0].Body; th.Placement != want[body] {
			t.Errorf("%s at a pose on v2: %q, want %s", body, th.Placement, want[body])
		}
	}
}

// A version whose files the owner purged has no model, as one whose model
// is missing: a pin written on it before its stats were made is current on
// it, as every thread on the version it was written on, and unknown on the
// next version; placing it asks for nothing of a file without bytes.
func TestPlacementOnAPurgedVersion(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v1.glb"), Role: "model"})
	if _, err := d.svc.NewThread(t.Context(), owner, "", "hero", service.NewThreadInput{Version: 1, Anchor: json.RawMessage(pinOn("figure/head")), Body: "the head"}); err != nil {
		t.Fatal(err)
	}
	if err := d.svc.Purge(t.Context(), owner, "", "hero", 1); err != nil {
		t.Fatal(err)
	}
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v2.glb"), Role: "model"})
	for on, want := range map[int]string{1: "current", 2: "unknown"} {
		threads, err := d.svc.Threads(t.Context(), "", "hero", service.ThreadQuery{On: on})
		if err != nil || len(threads) != 1 || threads[0].Placement != want {
			t.Errorf("the pin on the purged v1, placed on v%d: %+v, %v; want it %s", on, threads, err, want)
		}
	}
}

// An Adjust's part is placed by its nodes in the parts file of the version
// it was written on, not by its name: every mesh at or under each node, a
// group node's included, against the shown version's mesh of the same node
// path. parts-v2 moved hand_L alone. A part the version's parts file does
// not list is refused; on a version without a parts file the part's name
// is a node's.
func TestAdjustPlacedByPartsFile(t *testing.T) {
	d := newDeriving(t, "20971520")
	dir := t.TempDir()
	v1, v2 := fixture(t, "parts-v1.glb"), fixture(t, "parts-v2.glb")
	hands := writeFile(t, dir, "hands.json", `{"spiffaParts": 1, "mirrorX": true, "parts": [
		{"name": "left_hand", "nodes": ["hand_L"], "pivot": [0.25, 0.88, 0], "axes": "pca", "mirror": "right_hand"},
		{"name": "right_hand", "nodes": ["figure/hand_R"], "pivot": [-0.25, 0.88, 0], "axes": "pca", "mirror": "left_hand"},
		{"name": "everything", "nodes": ["figure"], "pivot": [0, 0.9, 0], "axes": "body"}]}`)
	misnamed := writeFile(t, dir, "misnamed.json", `{"spiffaParts": 1, "parts": [{"name": "head", "nodes": ["hand_L"], "pivot": [0.25, 0.88, 0], "axes": "body"}]}`)
	d.publishModel(t, "hero", false, service.FileInput{Path: v1, Role: "model"}, service.FileInput{Path: hands, Role: "parts"})
	d.publishModel(t, "hero", false, service.FileInput{Path: v1, Role: "model"}, service.FileInput{Path: misnamed, Role: "parts"})
	d.publishModel(t, "hero", false, service.FileInput{Path: v2, Role: "model"})
	adjust := func(n int, part string) error {
		anchor := `{"kind": "model", "adjust": ` + adjustWith(map[string]any{"parts": map[string]any{part: adjustPart(nil)}}) + `}`
		_, err := d.svc.NewThread(t.Context(), owner, "", "hero", service.NewThreadInput{Version: n, Anchor: json.RawMessage(anchor), Body: fmt.Sprintf("%s on v%d", part, n)})
		return err
	}
	for _, c := range []struct {
		n    int
		part string
	}{{1, "left_hand"}, {1, "right_hand"}, {1, "everything"}, {2, "head"}, {3, "head"}, {3, "hand_L"}} {
		if err := adjust(c.n, c.part); err != nil {
			t.Fatalf("an Adjust of %s on v%d: %v", c.part, c.n, err)
		}
	}
	err := adjust(1, "head")
	if want := "model anchor: adjust.parts.head: v1's parts file has no part of that name"; !errors.Is(err, store.ErrInvalid) || err.Error() != want {
		t.Errorf("an Adjust of a part v1's parts file lacks: %v, want %q", err, want)
	}

	placements := func(on int) map[string]string {
		t.Helper()
		threads, err := d.svc.Threads(t.Context(), "", "hero", service.ThreadQuery{On: on})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, th := range threads {
			out[th.Comments[0].Body] = th.Placement
		}
		return out
	}
	for body, got := range placements(3) {
		if !strings.HasSuffix(body, "on v3") && got != "unknown" {
			t.Errorf("%s on v3 while the stats are made: %s, want unknown", body, got)
		}
	}
	d.run(t)
	for n := 1; n <= 3; n++ {
		d.meshHashes(t, "hero", n)
	}
	for on, want := range map[int]map[string]string{
		// hand_L moved: the parts on it are outdated, a group above it too
		3: {"left_hand on v1": "outdated", "right_hand on v1": "current", "everything on v1": "outdated", "head on v2": "outdated", "head on v3": "current",
			"hand_L on v3": "current"},
		// the same model: a group node's part is placed too; on v3, which has
		// no parts file, a part is the node of its name
		2: {"left_hand on v1": "current", "right_hand on v1": "current", "everything on v1": "current", "head on v2": "current", "head on v3": "current",
			"hand_L on v3": "outdated"},
	} {
		got := placements(on)
		for body, w := range want {
			if got[body] != w {
				t.Errorf("%s on v%d: %q, want %s", body, on, got[body], w)
			}
		}
	}
}

// placedOn are the threads of slug placed on version on, by their first
// comment's text.
func placedOn(t *testing.T, svc *service.Service, slug string, on int) map[string]api.Thread {
	t.Helper()
	threads, err := svc.Threads(t.Context(), "", slug, service.ThreadQuery{On: on})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]api.Thread{}
	for _, th := range threads {
		out[th.Comments[0].Body] = th
	}
	return out
}

// execSQL runs statements on the database in home beside the store's own
// connections, as a sweep or a fault changes it under the service.
func execSQL(t *testing.T, home string, statements ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(home, "spiffa.db")+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, statement := range statements {
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

// Stats a placement needs that were never made, such as those the sweep
// dropped, are asked for when threads are placed, and the thread is unknown
// meanwhile: the written version's for a pin without its mesh's hash, the
// shown version's for one with it.
func TestPlacementAsksForStats(t *testing.T) {
	d := newDeriving(t, "20971520")
	v1 := d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v1.glb"), Role: "model"}).Files[0]
	v2 := d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v2.glb"), Role: "model"}).Files[0]
	if _, err := d.svc.NewThread(t.Context(), owner, "", "hero", service.NewThreadInput{Version: 1, Anchor: json.RawMessage(pinOn("figure/head")), Body: "a pin"}); err != nil {
		t.Fatal(err)
	}
	asset, err := d.st.AssetBySlug(t.Context(), "", "hero")
	if err != nil {
		t.Fatal(err)
	}
	written, err := d.st.VersionByNumber(t.Context(), asset.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	err = d.st.Write(t.Context(), func(tx *store.Tx) error {
		_, err := tx.NewThread(store.NewThread{AssetID: asset.ID, VersionID: written.ID, AuthorID: "owner", Body: "a pin with its mesh's hash", Imported: true,
			Anchor: json.RawMessage(`{"kind": "model", "pin": {"point": [0, 1, 0], "node": "figure/head", "meshHash": "` + sha("head") + `"}, ` + testCamera + `}`)})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, d.home, "DELETE FROM derivatives WHERE recipe = 'model-stats'")
	for _, hash := range []string{v1.Hash, v2.Hash} {
		if got := d.derived(t, hash, "model-stats"); len(got) != 0 {
			t.Fatalf("the stats after the drop = %+v", got)
		}
	}

	for body, th := range placedOn(t, d.svc, "hero", 2) {
		if th.Placement != "unknown" {
			t.Errorf("%s on v2 without stats: %s, want unknown", body, th.Placement)
		}
	}
	for n, hash := range map[int]string{1: v1.Hash, 2: v2.Hash} {
		if got := d.derived(t, hash, "model-stats"); len(got) != 1 || got[0].State != "queued" {
			t.Errorf("v%d's stats once its threads were placed = %+v, want them asked for", n, got)
		}
	}
}

// A thread whose stats cannot be read, as a stats file gone from disk, is
// unknown, and the reason is logged; a store that fails fails the list,
// rather than show every thread as not known yet.
func TestPlacementReadErrors(t *testing.T) {
	logged := logtest.Capture(t)
	d := newDeriving(t, "20971520")
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v1.glb"), Role: "model"})
	v2 := d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v2.glb"), Role: "model"}).Files[0]
	d.run(t)
	d.meshHashes(t, "hero", 1)
	d.meshHashes(t, "hero", 2)
	if _, err := d.svc.NewThread(t.Context(), owner, "", "hero", service.NewThreadInput{Version: 1, Anchor: json.RawMessage(pinOn("figure/head")), Body: "a pin"}); err != nil {
		t.Fatal(err)
	}
	if got := placedOn(t, d.svc, "hero", 2)["a pin"].Placement; got != "current" {
		t.Fatalf("a pin on v2's unchanged head: %s, want current", got)
	}

	if err := os.Remove(d.fs.Path(d.derived(t, v2.Hash, "model-stats")[0].Output)); err != nil {
		t.Fatal(err)
	}
	if got := placedOn(t, d.svc, "hero", 2)["a pin"].Placement; got != "unknown" {
		t.Errorf("a pin on v2 whose stats are gone from disk: %s, want unknown", got)
	}
	if want := "the stats of hero's model file for placing its threads"; !strings.Contains(logged.String(), want) {
		t.Errorf("the log %q does not say %q", logged, want)
	}

	execSQL(t, d.home, "ALTER TABLE version_files RENAME TO version_files_gone")
	if _, err := d.svc.Threads(t.Context(), "", "hero", service.ThreadQuery{On: 2}); err == nil {
		t.Error("threads placed while the store fails to list a version's files: no error")
	}
}

// pinAt is a Screenshot pin on the model: the index of its panel and its
// node's path.
type pinAt struct {
	panel int
	node  string
}

// screenshotPins is a Screenshot's data with a pin on the model at each of
// pins, as a hit gives it, then one off the model on panel 0.
func screenshotPins(pins ...pinAt) string {
	var list []map[string]any
	for i, p := range pins {
		list = append(list, map[string]any{"n": i + 1, "screen": []int{100 * i, 100}, "text": "", "panel": p.panel,
			"pin": json.RawMessage(hit(map[string]any{"point": []float64{0, 1, 0}, "node": p.node, "mesh": p.node[strings.LastIndex(p.node, "/")+1:]}))})
	}
	list = append(list, map[string]any{"n": len(pins) + 1, "screen": []int{5, 5}, "text": "", "panel": 0, "pin": nil})
	data, err := json.Marshal(map[string]any{"pins": list, "shapes": []any{}})
	if err != nil {
		panic(err)
	}
	return string(data)
}

// "Written on the version on screen" is current per spot, not per thread: a
// Screenshot made on v2 with a pin on compare panel B, which showed v1, reads
// that pin against v1's mesh. parts-v2 moved hand_L alone, so on v2 a pin on
// panel B's hand_L is outdated and one on its head current; on v1 those are
// current, and a pin on panel A's hand_L (v2's) is outdated.
func TestScreenshotPinsPlacedOnTheirPanel(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.run(t)
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v1.glb"), Role: "model"})
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v2.glb"), Role: "model"})
	d.meshHashes(t, "hero", 1)
	d.meshHashes(t, "hero", 2)
	shot := `{"kind": "model", ` + testCamera + `, "view": {"role": "model", "size": [700, 450]}, "screenshot": {"image": [1400, 450], "panels": [` +
		`{"label": "A · v2", "asset": "hero", "version": 2, "role": "model", "profile": "three"}, {"label": "B · v1", "asset": "hero", "version": 1, "role": "model", "profile": "three"}]}}`
	for body, data := range map[string]string{
		"panel B's hand_L": screenshotPins(pinAt{1, "figure/hand_L"}),
		"panel B's head":   screenshotPins(pinAt{1, "figure/head"}),
		"panel A's hand_L": screenshotPins(pinAt{0, "figure/hand_L"}),
	} {
		in := service.NewThreadInput{Version: 2, Anchor: json.RawMessage(shot), Data: json.RawMessage(data), Body: body}
		if _, err := d.svc.NewThread(t.Context(), owner, "", "hero", in); err != nil {
			t.Fatal(err)
		}
	}
	for on, want := range map[int]map[string]string{
		2: {"panel B's hand_L": "outdated", "panel B's head": "current", "panel A's hand_L": "current"},
		1: {"panel B's hand_L": "current", "panel B's head": "current", "panel A's hand_L": "outdated"},
	} {
		threads, err := d.svc.Threads(t.Context(), "", "hero", service.ThreadQuery{On: on})
		if err != nil {
			t.Fatal(err)
		}
		for _, th := range threads {
			if body := th.Comments[0].Body; th.Placement != want[body] {
				t.Errorf("a Screenshot made on v2 with a pin on %s, on v%d: %s, want %s", body, on, th.Placement, want[body])
			}
		}
	}
}
