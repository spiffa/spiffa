package service_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// A picture's anchor has its shape, unknown fields refused at every level,
// on a picture of the version, and Spiffa fills its size in pixels.
func TestImageAnchorValidated(t *testing.T) {
	svc, _ := newService(t)
	publish(t, svc, agent, "concept", service.PublishInput{Kind: "image", Files: []service.FileInput{
		{Path: copyFixture(t, "concept_front.png", ""), Role: "image"},
		{Path: copyFixture(t, "box.glb", ""), Role: "source"},
		{Path: writeFile(t, t.TempDir(), "notes.md", "# Notes\n\nThe edge.\n"), Role: "text"},
	}})
	const pic = `"kind": "image", "name": "concept_front.png", `
	screenshot := `"screenshot": {"image": [1400, 900], "panels": [{"label": "A", "asset": "concept", "version": 1, "role": "image",
		"name": "concept_front.png", "rect": [0, 0, 1, 1]}]}`
	view := `"view": {"rect": [0.25, 0.25, 0.5, 0.5], "channel": "a", "tile": false, "cmp": "onion", "onion": 0.5}`
	for _, c := range []struct {
		why, role, anchor, refusal string
	}{
		{"a point", "image", `{` + pic + `"point": [0.5, 0.25]}`, ""},
		{"a rect with its view", "image", `{` + pic + `"rect": [0.1, 0.2, 0.3, 0.4], ` + view + `}`, ""},
		{"a screenshot", "image", `{` + pic + screenshot + `, ` + view + `}`, ""},
		{"a pin in compare panel B", "image", `{` + pic + `"point": [1, 1], "page": {"asset": "concept", "version": 1}}`, ""},
		{"a size the caller sent", "image", `{` + pic + `"point": [0, 0], "size": [1, 1]}`, ""},
		{"none", "image", `null`, ""},
		{"a point and a rect", "image", `{` + pic + `"point": [0.5, 0.5], "rect": [0.1, 0.1, 0.2, 0.2]}`, "point"},
		{"neither", "image", `{` + pic + view + `}`, "point"},
		{"a rect past 1", "image", `{` + pic + `"rect": [0.8, 0.2, 0.3, 0.4]}`, "rect"},
		{"a rect 0 wide", "image", `{` + pic + `"rect": [0.1, 0.2, 0, 0.4]}`, "rect"},
		{"a point past 1", "image", `{` + pic + `"point": [1.01, 0.5]}`, "point"},
		{"a point of three", "image", `{` + pic + `"point": [0.1, 0.2, 0.3]}`, "point"},
		{"NaN", "image", `{` + pic + `"point": [NaN, 0.5]}`, "anchor"},
		{"an unknown key", "image", `{` + pic + `"point": [0.5, 0.5], "zoom": 2}`, "zoom"},
		{"an unknown key in its view", "image", `{` + pic + `"point": [0.5, 0.5], "view": {"rect": [0, 0, 1, 1], "channel": "rgb", "tile": false, "zoom": 2}}`, "zoom"},
		{"an unknown channel", "image", `{` + pic + `"point": [0.5, 0.5], "view": {"rect": [0, 0, 1, 1], "channel": "cmyk", "tile": false}}`, "channel"},
		{"a view with its file's role", "image", `{` + pic + `"point": [0.5, 0.5], "view": {"rect": [0, 0, 1, 1], "channel": "rgb", "tile": false, "role": "image"}}`, ""},
		{"a view of another role than the thread's", "image", `{` + pic + `"point": [0.5, 0.5], "view": {"rect": [0, 0, 1, 1], "channel": "rgb", "tile": false, "role": "variant:a"}}`, "view.role"},
		{"a view of no role", "image", `{` + pic + `"point": [0.5, 0.5], "view": {"rect": [0, 0, 1, 1], "channel": "rgb", "tile": false, "role": "no such"}}`, "view.role"},
		{"an onion past 1", "image", `{` + pic + `"point": [0.5, 0.5], "view": {"rect": [0, 0, 1, 1], "channel": "rgb", "tile": false, "onion": 2}}`, "onion"},
		{"a screenshot panel without its rect", "image", `{` + pic + `"screenshot": {"image": [1400, 900], "panels": [{"label": "A", "asset": "concept", "version": 1, "role": "image", "name": "concept_front.png"}]}}`, "rect"},
		{"a name not in the version", "image", `{"kind": "image", "name": "concept_back.png", "point": [0.5, 0.5]}`, "concept_back.png"},
		{"a name of another role", "variant:a", `{` + pic + `"point": [0.5, 0.5]}`, "concept_front.png"},
		{"a name that is a GLB", "source", `{"kind": "image", "name": "box.glb", "point": [0.5, 0.5]}`, "box.glb"},
		{"no name", "image", `{"kind": "image", "point": [0.5, 0.5]}`, "name"},
		{"another kind on an image", "image", `{"kind": "model", "camera": {"position": [0, 0, 1], "target": [0, 0, 0]}}`, "kind"},
		{"the older x, y shape", "image", `{"kind": "image", "x": 0.5, "y": 0.5}`, "x"},
		{"a passage of an image's text", "text", `{"kind": "text", "name": "notes.md", "quote": "The edge."}`, ""},
	} {
		th, err := svc.NewThread(t.Context(), owner, "", "concept", service.NewThreadInput{FileRole: c.role, Body: c.why, Anchor: json.RawMessage(c.anchor)})
		if c.refusal != "" {
			if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), c.refusal) {
				t.Errorf("%s: %v; want a refusal naming %s", c.why, err, c.refusal)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.why, err)
			continue
		}
		if strings.Contains(c.anchor, `"image"`) && !slices.Equal(sizeOf(t, th.Anchor), []int{512, 1024}) {
			t.Errorf("%s: the anchor %s, want size [512,1024] from meta", c.why, th.Anchor)
		}
	}
}
