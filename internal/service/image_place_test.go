package service_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/service"
)

// publishPicturesAs publishes, as an agent, a version of the image asset
// slug with the fixtures given by role, each stored under the file name
// beside it: {role: {fixture, name}}.
func (d *deriving) publishPicturesAs(t *testing.T, slug string, byRole map[string][2]string) api.VersionDetail {
	t.Helper()
	var in []service.FileInput
	for role, f := range byRole {
		in = append(in, service.FileInput{Path: copyFixture(t, f[0], f[1]), Role: role})
	}
	return publish(t, d.svc, agent, slug, service.PublishInput{Kind: "image", Files: in})
}

// imageNote writes a note on v1 of slug, on its picture of the role, with
// the image anchor anchor; its body is why.
func (d *deriving) imageNote(t *testing.T, slug, role, why, anchor string) {
	t.Helper()
	if _, err := d.svc.NewThread(t.Context(), owner, "", slug, service.NewThreadInput{Version: 1, FileRole: role, Body: why, Anchor: json.RawMessage(anchor)}); err != nil {
		t.Fatalf("the note %q: %v", why, err)
	}
}

// placedOn is each thread of slug's placement on version n, by its body.
func (d *deriving) placedOn(t *testing.T, slug string, n int) map[string]string {
	t.Helper()
	threads, err := d.svc.Threads(t.Context(), "", slug, service.ThreadQuery{On: n})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, th := range threads {
		out[th.Comments[0].Body] = th.Placement
	}
	return out
}

// A note on a picture stands on another version by the difference under
// its spot between the two pictures' placement grids: v2.png adds a red
// box at (700, 700)–(800, 800) of 1024 px to v1.png, so a pin or a rect on
// it, and a Screenshot whose view showed it, are outdated, and a pin, or a
// Screenshot's view, away from it current, wherever the Screenshot's
// panel sat in it (a panel's rect is its place in the Screenshot, not a
// part of the picture). A Screenshot with no view is about the whole
// picture. A picture of another aspect ratio, or none of the note's role
// on the version, is outdated. The grids stay through a
// collection a month on.
func TestPlaceImage(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.run(t)
	v1 := d.publishPicturesAs(t, "board", map[string][2]string{"image": {"v1.png", "board.png"}, "variant:a": {"small.png", "a.png"}})
	v2 := d.publishPicturesAs(t, "board", map[string][2]string{"image": {"v2.png", "board.png"}})
	d.publishPicturesAs(t, "frame", map[string][2]string{"image": {"v1.png", "frame.png"}})
	d.publishPicturesAs(t, "frame", map[string][2]string{"image": {"tall.png", "frame.png"}})
	pin := func(x, y string) string {
		return `{"kind": "image", "name": "board.png", "point": [` + x + `, ` + y + `]}`
	}
	d.imageNote(t, "board", "image", "a pin on the box", pin("0.73", "0.73"))
	d.imageNote(t, "board", "image", "a pin away from the box", pin("0.2", "0.2"))
	d.imageNote(t, "board", "image", "a rect over the box", `{"kind": "image", "name": "board.png", "rect": [0.66, 0.66, 0.15, 0.15]}`)
	shot := func(view, panel string) string {
		return `{"kind": "image", "name": "board.png", ` + view + `"screenshot": {"image": [1400, 900],
			"panels": [{"label": "A", "asset": "board", "version": 1, "role": "image", "name": "board.png", "rect": ` + panel + `}]}}`
	}
	d.imageNote(t, "board", "image", "a Screenshot of a view over the box", shot(`"view": {"rect": [0.6, 0.6, 0.3, 0.3], "channel": "rgb", "tile": false}, `, "[0, 0, 1, 1]"))
	d.imageNote(t, "board", "image", "a Screenshot of a view away from the box", shot(`"view": {"rect": [0, 0, 0.4, 0.4], "channel": "rgb", "tile": false}, `, "[0.5, 0, 0.5, 1]"))
	d.imageNote(t, "board", "image", "a Screenshot with no view", shot("", "[0, 0, 0.3, 0.3]"))
	d.imageNote(t, "board", "variant:a", "a pin on a variant v2 lacks", `{"kind": "image", "name": "a.png", "point": [0.5, 0.5]}`)
	d.imageNote(t, "frame", "image", "a pin on a frame that grew tall", `{"kind": "image", "name": "frame.png", "point": [0.2, 0.2]}`)
	for _, hash := range []string{fileNamed(t, v1, "board.png").Hash, fileNamed(t, v1, "a.png").Hash, fileNamed(t, v2, "board.png").Hash} {
		eventually(t, "the placement grids", func() bool {
			rows := d.rows(t, hash, derive.GridRecipe)
			return len(rows) == 1 && rows[0].State == "done"
		})
	}
	want := map[string]string{"a pin on the box": "outdated", "a pin away from the box": "current", "a rect over the box": "outdated",
		"a Screenshot of a view over the box": "outdated", "a Screenshot of a view away from the box": "current",
		"a Screenshot with no view": "outdated", "a pin on a variant v2 lacks": "outdated"}
	for why, placed := range d.placedOn(t, "board", 2) {
		if placed != want[why] {
			t.Errorf("%s on v2: %s, want %s", why, placed, want[why])
		}
	}
	if got := d.placedOn(t, "frame", 2)["a pin on a frame that grew tall"]; got != "outdated" {
		t.Errorf("a pin on a frame that grew tall on v2: %s, want outdated", got)
	}
	d.collect(t, 31*24*time.Hour, false)
	if rows := d.rows(t, fileNamed(t, v2, "board.png").Hash, derive.GridRecipe); len(rows) != 1 || rows[0].State != "done" {
		t.Errorf("v2's placement grid after a collection a month on: %+v, want it kept", rows)
	}
}

// While a placement grid is pending a note is unknown, and placing it asks
// for the grids at priority 10: a version queues grids of its image and
// variant:* pictures only, so a reference picture's are first asked for
// then. A note on the same blob on both versions is current without a
// grid.
func TestPlaceImagePending(t *testing.T) {
	d := newDeriving(t, "20971520")
	v1 := d.publishPicturesAs(t, "sheet", map[string][2]string{"image": {"small.png", "sheet.png"}, "reference": {"v1.png", "ref.png"}})
	v2 := d.publishPicturesAs(t, "sheet", map[string][2]string{"image": {"small.png", "sheet.png"}, "reference": {"v2.png", "ref.png"}})
	sheet, ref1, ref2 := fileNamed(t, v1, "sheet.png"), fileNamed(t, v1, "ref.png"), fileNamed(t, v2, "ref.png")
	if rows := d.rows(t, sheet.Hash, derive.GridRecipe); len(rows) != 1 || rows[0].State != "queued" {
		t.Errorf("the image's placement grid as its version is queued: %+v, want it queued", rows)
	}
	if rows := d.rows(t, ref1.Hash, derive.GridRecipe); len(rows) != 0 {
		t.Errorf("a reference picture's placement grid as its version is queued: %+v, want none", rows)
	}
	d.imageNote(t, "sheet", "image", "a pin on the same picture", `{"kind": "image", "name": "sheet.png", "point": [0.5, 0.5]}`)
	d.imageNote(t, "sheet", "reference", "a pin on the reference", `{"kind": "image", "name": "ref.png", "point": [0.73, 0.73]}`)
	got := d.placedOn(t, "sheet", 2)
	if got["a pin on the same picture"] != "current" || got["a pin on the reference"] != "unknown" {
		t.Errorf("on v2 while the grids are pending: %v, want the same picture current and the reference unknown", got)
	}
	for n, f := range []api.File{ref1, ref2} {
		if rows := d.rows(t, f.Hash, derive.GridRecipe); len(rows) != 1 || rows[0].State != "queued" || rows[0].Priority != 10 {
			t.Errorf("v%d's reference's placement grid once placed: %+v, want it queued at priority 10", n+1, rows)
		}
	}
}
