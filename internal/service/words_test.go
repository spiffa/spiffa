package service_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/scene"
	"github.com/spiffa/spiffa/internal/service"
)

// A page's links say where the remote one is, or why there is none.
func TestLinkLines(t *testing.T) {
	for want, l := range map[string]api.LinkAnswer{
		"Local: http://l/a\nRemote: https://r/a (paired devices only)": {Links: api.Links{Local: "http://l/a", Remote: "https://r/a"}, State: "up"},
		"Local: http://l/a\nRemote: the quick tunnel is not running or restarting": {Links: api.Links{Local: "http://l/a"}, State: "down",
			Why: "the quick tunnel is not running or restarting"},
	} {
		if got := service.LinkLines(l); got != want {
			t.Errorf("LinkLines(%+v) = %q, want %q", l, got, want)
		}
	}
}

// Every medium's anchor in words, as the CLI and MCP show a thread's spot.
func TestAnchorWords(t *testing.T) {
	camera := func(position string, projection string) string {
		return `"camera": {"position": ` + position + `, "target": [0, 0, 0], "projection": "` + projection + `"}`
	}
	long := strings.Repeat("word ", 30)
	for _, c := range []struct {
		role, anchor, want string
	}{
		{"", ``, "general comment"},
		{"", `null`, "general comment"},
		{"image", `null`, "general comment on its image file"},
		{"", `{"kind": "code", "item": 1}`, "item 1 as a whole"},
		{"", `{"kind": "code", "item": 0, "file": "a.txt", "side": "new", "line": 2, "code": "two", "sha": "abc1234"}`,
			"a.txt:2 (new), item 0 at abc1234\n> two"},
		{"", `{"kind": "code", "item": 0, "path": "b.go", "side": "old", "line": 9}`, "b.go:9 (old), item 0"},
		{"image", `{"kind": "image", "name": "concept_front.png", "size": [2048, 2048], "point": [0.587646484375, 0.429931640625]}`,
			"concept_front.png at 1203,880"},
		{"image", `{"kind": "image", "name": "concept_front.png", "size": [2000, 1600], "rect": [0.55, 0.5, 0.1, 0.1]}`,
			"concept_front.png box 1100,800–1300,960 (200×160 px)"},
		{"texture:base", `{"kind": "image", "name": "tex.png", "size": [4096, 4096], "point": [1, 0]}`, "tex.png (texture:base) at 4095,0"},
		{"", `{"kind": "image", "name": "concept_front.png", "point": [0.375, 0.42]}`, "concept_front.png at 37.5%, 42%"},
		{"render:front", `{"kind": "image", "name": "front.png", "rect": [0.3, 0.4, 0.15, 0.12]}`, "front.png (render:front) from 30%, 40% to 45%, 52%"},
		{"render:front", `{"kind": "image", "x": 0.25, "y": 0.5}`, `its render:front file at {"kind":"image","x":0.25,"y":0.5}`},
		{"model", `{"kind": "model", "pin": {"point": [0.02, 1.61, 0.11], "node": "figure/head_L"}, ` + camera("[1, 0, 1]", "perspective") + `}`,
			"surface: head_L at (0.020, -0.110, 1.610) Blender, camera front-3/4 left"},
		{"", `{"kind": "model", "pin": {"point": [0, 0, 0], "node": "cap"}}`, "surface: cap at (0.000, 0.000, 0.000) Blender"},
		{"", `{"kind": "model", ` + camera("[0, 0, 5]", "perspective") + `}`, "camera front"},
		{"", `{"kind": "model", ` + camera("[0, 0, -5]", "orthographic") + `}`, "camera back (ortho)"},
		{"", `{"kind": "model", ` + camera("[-5, 0, 0]", "perspective") + `}`, "camera side right"},
		{"", `{"kind": "model", ` + camera("[-1, 0, -1]", "perspective") + `}`, "camera back-3/4 right"},
		{"", `{"kind": "model", ` + camera("[0.1, 5, 0]", "perspective") + `}`, "camera top"},
		{"", `{"kind": "model", ` + camera("[0, -5, 0.1]", "perspective") + `}`, "camera below"},
		{"video", `{"kind": "video", "frames": [3193, 3252], "rate": [24, 1]}`, "02:13.042–02:15.500 (frames 3193–3252 at 24 fps) on its video file"},
		{"", `{"kind": "video", "frames": [89397, 89397], "rate": [24, 1]}`, "1:02:04.875 (frame 89397 at 24 fps)"},
		{"", `{"kind": "video", "frames": [120, 120], "rate": [30000, 1001]}`, "00:04.004 (frame 120 at 29.97 fps)"},
		{"", `{"kind": "video", "frames": [120, 179], "rate": [24, 1], "rect": [0.1, 0.2, 0.3, 0.45]}`,
			"00:05.000–00:07.458 (frames 120–179 at 24 fps), from 10%, 20% to 40%, 65%"},
		{"reference", `{"kind": "video", "name": "take-2.mp4", "frames": [120, 120], "rate": [24, 1], "point": [0.25, 0.4]}`,
			"00:05.000 (frame 120 at 24 fps), at 25%, 40% on its reference file take-2.mp4"},
		{"", `{"kind": "video", "start": 133.04}`, `{"kind":"video","start":133.04}`},
		{"", `{"kind": "audio", "start": 12, "end": 14.5, "low": 200, "high": 800}`, "00:12.000–00:14.500, 200–800 Hz"},
		{"mix:dry", `{"kind": "audio", "start": 0, "end": 1}`, "00:00.000–00:01.000 on its mix:dry file"},
		{"mix:today", `{"kind": "audio", "name": "near.wav", "start": 0, "end": 1}`, "00:00.000–00:01.000 on its mix:today file near.wav"},
		{"text", `{"kind": "text", "name": "plan.md", "quote": "the hat\nis red", "start": 4100, "end": 4114, "lines": [120, 122], "section": "6.4 Words"}`,
			`plan.md lines 120–122, §6.4 "the hat is red"`},
		{"text", `{"kind": "text", "name": "plan.md", "quote": "SM:ssä", "start": 10, "end": 16, "lines": [3, 3], "section": "3 Kilpailijat"}`,
			`plan.md line 3, §3 "SM:ssä"`},
		{"", `{"kind": "text", "name": "plan.md", "quote": "` + long + `", "lines": [7, 9], "section": "Notes on the hat and on everything else it wears"}`,
			`plan.md lines 7–9, §"Notes on the hat and on everything else…" "` + strings.TrimSpace(long)[:79] + `…"`},
		{"", `{"kind": "text", "item": 0, "path": "docs/x.md", "side": "new", "quote": "two", "lines": [12, 13], "section": "2. Rules",
			"sha": "3f2a9c1e0b7d4a5f6e8c9b0a1d2e3f4a5b6c7d8e"}`, `docs/x.md lines 12–13 (new) at 3f2a9c1, §2 "two"`},
		{"text", `{"kind": "text", "name": "plan.md", "quote": "the hat"}`, `plan.md "the hat"`},
		{"", `{"kind": "text", "quote": "two", "prefix": "one\n", "start": 4}`, `"two"`},
		{"", `{"kind": "scene", "point": [1, 2, 3]}`, `{"kind":"scene","point":[1,2,3]}`},
		{"scene:a", `{"kind": "scene"}`, `its scene:a file at {"kind":"scene"}`},
		{"", `{"kind": "image", "x": "left"}`, `{"kind":"image","x":"left"}`},
		{"", `[1, 2]`, `[1,2]`},
	} {
		if got := service.AnchorWords(c.role, json.RawMessage(c.anchor), nil); got != c.want {
			t.Errorf("AnchorWords(%q, %s) = %q, want %q", c.role, c.anchor, got, c.want)
		}
	}
	// a long anchor of another kind is cut
	big := `{"kind": "scene", "note": "` + strings.Repeat("x", 400) + `"}`
	if got := service.AnchorWords("", json.RawMessage(big), nil); len([]rune(got)) != 301 || !strings.HasSuffix(got, "…") {
		t.Errorf("a long anchor in words: %d characters", len([]rune(got)))
	}
}

// A picture's Screenshot in words: the screenshot's size, the part of the
// picture it shows, in pixels, and its pins from the root comment's data,
// each at its pixel or off the picture; in percent for a picture Spiffa
// cannot decode.
func TestImageScreenshotWords(t *testing.T) {
	shot := `"screenshot": {"image": [1400, 900], "panels": [{"label": "A", "asset": "concept", "version": 1, "role": "image", "name": "concept_front.png", "rect": [0, 0, 1, 1]}]}`
	view := `"view": {"rect": [0.5, 0.35, 0.3, 0.193], "channel": "rgb", "tile": false}`
	pins := `{"pins": [{"n": 1, "screen": [400, 300], "text": "the edge", "panel": 0, "pin": {"point": [0.60175, 0.44025]}},
		{"n": 2, "screen": [1300, 80], "text": "", "panel": 0, "pin": null}], "shapes": []}`
	for _, c := range []struct {
		role, anchor, data, want string
	}{
		{"image", `{"kind": "image", "name": "concept_front.png", "size": [2000, 2000], ` + shot + `, ` + view + `}`, pins,
			"concept_front.png screenshot 1400×900 of 1000,700–1600,1086, 2 pins: 1 at 1203,880, 2 off the picture"},
		{"reference", `{"kind": "image", "name": "concept_front.png", ` + shot + `, ` + view + `}`, pins,
			"concept_front.png (reference) screenshot 1400×900 of 50%, 35% to 80%, 54.3%, 2 pins: 1 at 60.2%, 44%, 2 off the picture"},
		{"image", `{"kind": "image", "name": "concept_front.png", "size": [2000, 2000], ` + shot + `}`, `{"pins": [{"screen": [1, 2], "pin": {"point": [0, 1]}}]}`,
			"concept_front.png screenshot 1400×900, 1 pin: 1 at 0,1999"},
		{"image", `{"kind": "image", "name": "concept_front.png", ` + shot + `}`, ``, "concept_front.png screenshot 1400×900"},
	} {
		if got := service.AnchorWords(c.role, json.RawMessage(c.anchor), json.RawMessage(c.data)); got != c.want {
			t.Errorf("AnchorWords(%s, %s) = %q, want %q", c.anchor, c.data, got, c.want)
		}
	}
}

// A video's Screenshot in words: its size, its frame and its pins from the
// root comment's data, each at its point or off the frame; a sound's, its
// range and its pins, each at its time and pitch.
func TestAnchorWordsMediaScreenshot(t *testing.T) {
	panels := `"panels": [{"label": "A", "asset": "clip-01", "version": 1, "role": "video", "name": "clip.mp4", "rect": [0, 0, 1, 1]}]`
	for _, c := range []struct {
		role, anchor, data, want string
	}{
		{"", `{"kind": "video", "frames": [120, 120], "rate": [24, 1], "screenshot": {"image": [1080, 1920], ` + panels + `}}`,
			`{"pins": [{"n": 1, "screen": [270, 768], "text": "", "panel": 0, "pin": {"frame": 120, "point": [0.25, 0.4]}},
			{"n": 2, "screen": [10, 10], "text": "", "panel": 0, "pin": null}], "shapes": [{"type": "arrow", "points": [[0.1, 0.1], [0.2, 0.2]], "space": "frame"}]}`,
			"screenshot 1080×1920 of 00:05.000 (frame 120 at 24 fps), 2 pins: 1 at 25%, 40%, 2 off the frame"},
		{"video", `{"kind": "video", "frames": [120, 120], "rate": [24, 1], "screenshot": {"image": [1080, 1920], ` + panels + `}}`, ``,
			"screenshot 1080×1920 of 00:05.000 (frame 120 at 24 fps) on its video file"},
		{"", `{"kind": "audio", "start": 12, "end": 14.5, "low": 200, "high": 800, "screenshot": {"image": [1400, 600], ` + panels + `}}`,
			`{"pins": [{"n": 1, "screen": [700, 300], "text": "", "panel": 0, "pin": {"time": 13.25, "hz": 1200}}]}`,
			"00:12.000–00:14.500, 200–800 Hz, 1 pin: 1 00:13.250 at 1200 Hz"},
		{"mix:today", `{"kind": "audio", "name": "near.wav", "start": 12, "screenshot": {"image": [1400, 600], ` + panels + `}}`,
			`{"pins": [{"n": 1, "pin": {"time": 13.25}}, {"n": 2, "pin": null}]}`,
			"00:12.000, 2 pins: 1 00:13.250, 2 off the sound on its mix:today file near.wav"},
	} {
		if got := service.AnchorWords(c.role, json.RawMessage(c.anchor), json.RawMessage(c.data)); got != c.want {
			t.Errorf("AnchorWords(%s, %s) = %q, want %q", c.anchor, c.data, got, c.want)
		}
	}
}

// A Screenshot in words: its size, its pins from the root comment's data,
// each on its node at its point in Blender's axes or off the model, and the
// camera's side.
func TestAnchorWordsScreenshot(t *testing.T) {
	camera := `"camera": {"position": [1, 0, 1], "target": [0, 0, 0], "fov": 28, "projection": "perspective"}`
	anchor := `{"kind": "model", ` + camera + `, "view": {"role": "model", "size": [1400, 900]}, "screenshot": {"image": [1400, 900], "panels": [{"label": "A", "asset": "hero", "version": 1, "role": "model"}]}}`
	twoPins := `{"pins": [{"n": 1, "screen": [400, 300], "text": "the ear", "panel": 0, "pin": {"point": [0.02, 1.61, 0.11], "node": "figure/head_L"}},
		{"n": 2, "screen": [1300, 80], "text": "", "panel": 0, "pin": null}], "shapes": [{"type": "arrow", "points": [[0.1, 0.1], [0.2, 0.2]]}]}`
	for _, c := range []struct {
		anchor, data, want string
	}{
		{anchor, twoPins, "screenshot 1400×900, 2 pins: 1 head_L (0.020, -0.110, 1.610), 2 off the model; camera front-3/4 left"},
		{anchor, `{"pins": [{"n": 3, "screen": [1, 2], "pin": {"point": [0, 0, 0], "node": "box"}}]}`, "screenshot 1400×900, 1 pin: 3 box (0.000, 0.000, 0.000); camera front-3/4 left"},
		{anchor, `{"shapes": [{"type": "rect", "points": [[0.1, 0.1], [0.2, 0.2]]}]}`, "screenshot 1400×900; camera front-3/4 left"},
		{anchor, ``, "screenshot 1400×900; camera front-3/4 left"},
		{`{"kind": "model", "screenshot": {"image": [800, 600]}}`, `{"pins": [{"screen": [1, 2], "pin": null}]}`, "screenshot 800×600, 1 pin: 1 off the model"},
	} {
		if got := service.AnchorWords("model", json.RawMessage(c.anchor), json.RawMessage(c.data)); got != c.want {
			t.Errorf("AnchorWords(%s, %s) = %q, want %q", c.anchor, c.data, got, c.want)
		}
	}
}

// A note written at a pose says it in words: the clip and the time, and
// the shapes set by hand when it has them, after the pin or the
// Screenshot's pins and before the camera.
func TestAnchorWordsPose(t *testing.T) {
	camera := `"camera": {"position": [1, 0, 1], "target": [0, 0, 0], "fov": 28, "projection": "perspective"}`
	pin := `"pin": {"point": [0.02, 1.61, 0.11], "node": "figure/hand_L"}`
	screenshot := `"screenshot": {"image": [1400, 900], "panels": [{"label": "A", "asset": "hero", "version": 1, "role": "model"}]}`
	twoPins := `{"pins": [{"n": 1, "screen": [400, 300], "text": "the ear", "panel": 0, "pin": {"point": [0.02, 1.61, 0.11], "node": "figure/head_L"}},
		{"n": 2, "screen": [1300, 80], "text": "", "panel": 0, "pin": null}], "shapes": []}`
	for _, c := range []struct {
		anchor, data, want string
	}{
		{`{"kind": "model", ` + pin + `, ` + camera + `, "pose": {"clip": "wave", "time": 1.24, "shapes": "rules"}}`, ``,
			"surface: hand_L at (0.020, -0.110, 1.610) Blender, pose wave 1.240 s, camera front-3/4 left"},
		{`{"kind": "model", ` + camera + `, ` + screenshot + `, "pose": {"clip": "wave", "time": 1.24, "shapes": "rules"}}`, twoPins,
			"screenshot 1400×900, 2 pins: 1 head_L (0.020, -0.110, 1.610), 2 off the model; pose wave 1.240 s; camera front-3/4 left"},
		{`{"kind": "model", ` + pin + `, ` + camera + `, "pose": {"clip": "wave", "time": 1.24, "shapes": "manual", "morphs": {"Grip.R": 1}}}`, ``,
			"surface: hand_L at (0.020, -0.110, 1.610) Blender, pose wave 1.240 s (shapes set by hand), camera front-3/4 left"},
		{`{"kind": "model", ` + pin + `, ` + camera + `, "pose": {"clip": "wave", "time": 1.24, "shapes": "rules", "morphs": {"HatOff": 1}}}`, ``,
			"surface: hand_L at (0.020, -0.110, 1.610) Blender, pose wave 1.240 s (the look's rules, other shapes set by hand), camera front-3/4 left"},
		{`{"kind": "model", ` + pin + `, ` + camera + `, "pose": {"clip": "wave", "time": 1.24, "shapes": "manual", "morphs": {}}}`, ``,
			"surface: hand_L at (0.020, -0.110, 1.610) Blender, pose wave 1.240 s, camera front-3/4 left"},
		{`{"kind": "model", ` + camera + `, "pose": {"clip": "idle", "time": 0, "shapes": "rules"}}`, ``, "pose idle 0.000 s, camera front-3/4 left"},
		{`{"kind": "model", "adjust": {"mirror": true, "parts": {"shoe_R": {"t_blender": [0, 0.01, 0], "euler_blender_deg": [0, 12, 0], "scale": 1}}}, ` +
			`"pose": {"clip": "wave", "time": 1.24, "shapes": "rules"}}`, ``,
			"adjust: shoe_R move (0.0, 1.0, 0.0) cm, turn (0.0, 12.0, 0.0)° Blender, size 1.00; mirror on; pose wave 1.240 s"},
	} {
		if got := service.AnchorWords("model", json.RawMessage(c.anchor), json.RawMessage(c.data)); got != c.want {
			t.Errorf("AnchorWords(%s, %s) = %q, want %q", c.anchor, c.data, got, c.want)
		}
	}
}

// An Adjust in words: each part it changes, by name, with its move in
// centimetres and its turn in degrees, both in Blender's axes, and its
// size, then whether the partner mirrors it, and the camera's side when the
// anchor has a camera.
func TestAdjustWords(t *testing.T) {
	part := func(move, turn, size string) string {
		return `{"pivot_gltf": [0.1, 0.08, 0], "pivot_blender": [0.1, 0, 0.08], "t_gltf": [0, 0, 0], "t_blender": ` + move +
			`, "q_gltf": [0, 0, 0, 1], "q_blender": [0, 0, 0, 1], "euler_blender_deg": ` + turn + `, "scale": ` + size + `}`
	}
	camera := `"camera": {"position": [1, 0, 1], "target": [0, 0, 0], "fov": 28, "projection": "perspective"}`
	for _, c := range []struct {
		anchor, want string
	}{
		{`{"kind": "model", "adjust": {"mirror": true, "parts": {"shoe_R": ` + part("[0, 0.01, 0]", "[0, 12, 0]", "1") + `}}}`,
			"adjust: shoe_R move (0.0, 1.0, 0.0) cm, turn (0.0, 12.0, 0.0)° Blender, size 1.00; mirror on"},
		{`{"kind": "model", ` + camera + `, "adjust": {"mirror": false, "parts": {"shoe_R": ` + part("[-0.0123, -0.0004, 0.0251]", "[-0.04, -5.26, 90]", "1.25") +
			`, "shoe_L": ` + part("[0.0123, -0.0004, 0.0251]", "[-0.04, 5.26, -90]", "1.25") + `}}}`,
			"adjust: shoe_L move (1.2, 0.0, 2.5) cm, turn (0.0, 5.3, -90.0)° Blender, size 1.25; " +
				"shoe_R move (-1.2, 0.0, 2.5) cm, turn (0.0, -5.3, 90.0)° Blender, size 1.25; mirror off; camera front-3/4 left"},
		{`{"kind": "model", "adjust": {"mirror": true, "parts": {"cap": {"scale": 1}}}}`, `{"kind":"model","adjust":{"mirror":true,"parts":{"cap":{"scale":1}}}}`},
	} {
		if got := service.AnchorWords("", json.RawMessage(c.anchor), nil); got != c.want {
			t.Errorf("AnchorWords(%s) = %q, want %q", c.anchor, got, c.want)
		}
	}
}

// A version as one line, as spiffa versions and get_asset list it: its
// number and status, marked a draft or withdrawn, then each of its author,
// time, label and the first line of its note that it has.
func TestVersionLine(t *testing.T) {
	const at = "2026-12-08 10:00"
	for _, c := range []struct {
		v    api.VersionBrief
		want string
	}{
		{api.VersionBrief{Number: 2, Status: "in_review", Draft: true, Author: "Claude Code", Note: "lighter cap\nand a brim"},
			"v2 in_review (draft) · Claude Code · " + at + " · lighter cap"},
		{api.VersionBrief{Number: 3, Status: "approved", Withdrawn: true}, "v3 approved (withdrawn) · " + at},
		{api.VersionBrief{Number: 1, Status: "superseded", Author: "Codex", Label: "lite"}, "v1 superseded · Codex · " + at + " · lite"},
	} {
		if got := service.VersionLine(c.v, at); got != c.want {
			t.Errorf("VersionLine(%+v) = %q, want %q", c.v, got, c.want)
		}
	}
}

// An Adjust tells agents, beside its words, what to apply in Blender: per
// part, its move, its turn as a quaternion and its size, about its pivot,
// all in Blender's axes, or what the part misses; and whether the change
// mirrors. Other anchors have nothing to apply.
func TestAdjustApplyWords(t *testing.T) {
	anchor := `{"kind": "model", "adjust": {"mirror": true, "parts": {"shoe_R": {"pivot_gltf": [-0.1, 0.08, 0], "pivot_blender": [-0.1, 0, 0.08],
		"t_gltf": [0, 0, -0.01], "t_blender": [0, 0.01, 0], "q_gltf": [0, 0, -0.104528, 0.994522], "q_blender": [0, 0.104528, 0, 0.994522],
		"euler_blender_deg": [0, 12, 0], "scale": 1}, "shoe_L": {"pivot_gltf": [0.1, 0.08, 0], "pivot_blender": [0.1, 0, 0.08],
		"t_gltf": [0, 0, -0.01], "t_blender": [0, 0.01, 0], "q_gltf": [0, 0, 0.104528, 0.994522], "q_blender": [0, -0.104528, 0, 0.994522],
		"euler_blender_deg": [0, -12, 0], "scale": 1.25}}}}`
	want := "Apply in Blender's axes, each part about its pivot_blender (metres; q_blender is x, y, z, w); mirror on:\n" +
		"- shoe_L: t_blender (0.0000, 0.0100, 0.0000), q_blender (0.000000, -0.104528, 0.000000, 0.994522), scale 1.250, pivot_blender (0.1000, 0.0000, 0.0800)\n" +
		"- shoe_R: t_blender (0.0000, 0.0100, 0.0000), q_blender (0.000000, 0.104528, 0.000000, 0.994522), scale 1.000, pivot_blender (-0.1000, 0.0000, 0.0800)"
	if got := service.AdjustApply(json.RawMessage(anchor)); got != want {
		t.Errorf("AdjustApply = %q, want %q", got, want)
	}
	// a part without its fields is named with what it misses, and the
	// others are still applied; a part without a scale keeps its size
	partial := `{"kind": "model", "adjust": {"mirror": false, "parts": {"cap": {"scale": 1}, "hand_L": {"pivot_blender": [0.2, 0, 1],
		"t_blender": [0, 0, 0.02], "q_blender": [0, 0, 0]}, "shoe_R": {"pivot_blender": [-0.1, 0, 0.08], "t_blender": [0, 0.01, 0],
		"q_blender": [0, 0.104528, 0, 0.994522]}}}}`
	want = "Apply in Blender's axes, each part about its pivot_blender (metres; q_blender is x, y, z, w); mirror off:\n" +
		"- cap: missing t_blender, q_blender, pivot_blender: nothing to apply\n" +
		"- hand_L: missing q_blender: nothing to apply\n" +
		"- shoe_R: t_blender (0.0000, 0.0100, 0.0000), q_blender (0.000000, 0.104528, 0.000000, 0.994522), scale 1, pivot_blender (-0.1000, 0.0000, 0.0800)"
	if got := service.AdjustApply(json.RawMessage(partial)); got != want {
		t.Errorf("AdjustApply of parts without their fields = %q, want %q", got, want)
	}
	for _, other := range []string{``, `null`, pinOn("figure/head"), `{"kind": "model", "adjust": {"mirror": false, "parts": {}}}`} {
		if got := service.AdjustApply(json.RawMessage(other)); got != "" {
			t.Errorf("AdjustApply(%s) = %q, want nothing", other, got)
		}
	}
}

// A scene thread's spot in words is scene.Words' line, from its anchor and
// its root comment's data; a scene anchor scene.ParseAnchor refuses is its
// JSON, as any other unknown shape (TestAnchorWords).
func TestAnchorWordsScene(t *testing.T) {
	camera := `"camera": {"projection": "orthographic", "position": [12.3, 80, -18], "target": [12.3, 0, -18], "height": 60}`
	pins := `{"pins": [{"n": 1, "screen": [400, 300], "text": "", "panel": 0, "pin": {"point": [12.3, 0.4, -18], "path": {"along": 54.2, "side": "left", "fromEdge": 2.1}}},
		{"n": 2, "screen": [1300, 80], "text": "", "panel": 0, "pin": null}], "shapes": []}`
	for _, c := range []struct {
		anchor, data, want string
	}{
		{`{"kind": "scene", "shape": "point", "point": [12.3, 0.4, -18.0], "target": {"kind": "ground"}, "path": {"along": 54.2, "side": "left", "fromEdge": 2.1}, ` + camera + `}`, ``,
			"scene:7 at (12.3, 0.4, -18.0), 54.2 m along the path, 2.1 m off its left edge, on ground; camera map"},
		{`{"kind": "scene", "shape": "screenshot", ` + camera + `, "screenshot": {"image": [1400, 900], "panels": [{"label": "A", "asset": "scene-yard-t", "version": 7, "role": "scene:7"}]}}`, pins,
			"scene:7 screenshot 1400×900, 2 pins: 1 54.2 m along the path, left, 2 off the scene; camera map"},
	} {
		a, err := scene.ParseAnchor(json.RawMessage(c.anchor))
		if err != nil {
			t.Fatal(err)
		}
		got := service.AnchorWords("scene:7", json.RawMessage(c.anchor), json.RawMessage(c.data))
		if want := scene.Words("scene:7", a, json.RawMessage(c.data)); got != want || got != c.want {
			t.Errorf("AnchorWords(%s) = %q, want scene.Words' %q", c.anchor, got, c.want)
		}
	}
}

// Under a note, an agent reads where it stands on the version it was placed
// on, by its anchor's kind: whether a model note's mesh changed or its stats
// are made; whether a scene note's spot moved with the path or with the
// prop it is on, cannot be matched on the draw list (which may be missing,
// so no change is claimed) or a draw list cannot be read; nothing for a
// thread with nothing to place; a picture's note outdated or not known; a
// passage's moved, outdated or not known.
func TestPlacementWords(t *testing.T) {
	model := json.RawMessage(pinOn("figure/head"))
	scene := json.RawMessage(`{"kind": "scene", "shape": "point", "point": [12.3, 0.4, -18.0], "path": {"along": 54.2, "side": "left", "fromEdge": 2.1}}`)
	onGround := json.RawMessage(`{"kind": "scene", "shape": "point", "point": [12.3, 0.4, -18.0], "target": {"kind": "ground"}, "path": {"along": 54.2, "side": "left", "fromEdge": 2.1}}`)
	span := json.RawMessage(`{"kind": "scene", "shape": "span", "span": {"from": 20, "to": 60, "side": "left"}}`)
	onBarn := json.RawMessage(`{"kind": "scene", "shape": "point", "point": [10.5, 2, 4.2], "target": {"kind": "barn", "id": "barn-3"}, "path": {"along": 54.2, "side": "left", "fromEdge": 8.5}}`)
	turnBarn := json.RawMessage(`{"kind": "scene", "shape": "adjust", "point": [10, 0, 4], "path": {"along": 54, "side": "left", "fromEdge": 8}, "adjust": {"id": "barn-3", "yaw": -30}}`)
	picture := json.RawMessage(`{"kind": "image", "name": "concept_front.png", "point": [0.5, 0.5]}`)
	passage := json.RawMessage(`{"kind": "text", "name": "plan.md", "quote": "the hat"}`)
	video := json.RawMessage(`{"kind": "video", "frames": [120, 179], "rate": [24, 1]}`)
	sound := json.RawMessage(`{"kind": "audio", "start": 12, "end": 14.5}`)
	const byPath = "Moved on v3: the path moved, and the note's spot with it"
	const byProp = "Moved on v3: the prop it is on moved, and the note with it"
	const notMatched = "Outdated on v3: the note's spot cannot be matched on that version's draw list, or the draw list is missing"
	for _, c := range []struct {
		anchor    json.RawMessage
		placement string
		want      string
	}{
		{model, "current", "Current on v3"},
		{model, "outdated", "Outdated on v3: the mesh changed since the note"},
		{model, "unknown", "Unknown on v3: the model's stats are pending, or the note names no mesh"},
		{scene, "current", "Current on v3"},
		{scene, "moved", byPath},
		{onGround, "moved", byPath},
		{span, "moved", byPath},
		{onBarn, "moved", byProp},
		{turnBarn, "moved", byProp},
		{scene, "outdated", notMatched},
		{onBarn, "outdated", notMatched},
		{scene, "unknown", "Unknown on v3: a draw list cannot be read"},
		{picture, "current", "Current on v3"},
		{picture, "outdated", "Outdated on v3: the picture changed there since the note"},
		{picture, "unknown", "Unknown on v3: the pictures are not compared yet"},
		{passage, "moved", "Moved on v3: the passage moved, and the note with it"},
		{passage, "outdated", "Outdated on v3: the passage is not in that version as it was"},
		{passage, "unknown", "Unknown on v3: the passage is not looked for yet"},
		{video, "current", "Current on v3"},
		{video, "unknown", "Unknown on v3: the frames are not compared yet"},
		{sound, "unknown", "Unknown on v3: the sounds are not compared yet"},
		{model, "none", ""},
		{nil, "none", ""},
		{model, "", ""},
	} {
		th := api.Thread{Anchor: c.anchor, Placement: c.placement, PlacedOn: 3}
		if got := service.PlacementWords(th); got != c.want {
			t.Errorf("PlacementWords of a %s placed %q = %q, want %q", c.anchor, c.placement, got, c.want)
		}
	}
	// a passage found elsewhere on the version says where it is now
	for _, c := range []struct {
		placement, placed, want string
	}{
		{"moved", `{"lines": [130, 132]}`, "Moved on v3, now lines 130–132: the passage moved, and the note with it"},
		{"current", `{"lines": [7, 7]}`, "Current on v3, now line 7"},
	} {
		th := api.Thread{Anchor: passage, Placement: c.placement, PlacedOn: 3, PlacedAnchor: json.RawMessage(c.placed)}
		if got := service.PlacementWords(th); got != c.want {
			t.Errorf("PlacementWords of a passage placed %q at %s = %q, want %q", c.placement, c.placed, got, c.want)
		}
	}
	// a passage found at another start but on the lines its anchor names says no "now"
	named := json.RawMessage(`{"kind": "text", "name": "plan.md", "quote": "the hat", "lines": [7, 8]}`)
	for _, c := range []struct {
		placement, placed, want string
	}{
		{"current", `{"lines": [7, 8]}`, "Current on v3"},
		{"moved", `{"lines": [7, 8]}`, "Moved on v3: the passage moved, and the note with it"},
		{"current", `{"lines": [9, 10]}`, "Current on v3, now lines 9–10"},
	} {
		th := api.Thread{Anchor: named, Placement: c.placement, PlacedOn: 3, PlacedAnchor: json.RawMessage(c.placed)}
		if got := service.PlacementWords(th); got != c.want {
			t.Errorf("PlacementWords of a passage on lines 7–8 placed %q at %s = %q, want %q", c.placement, c.placed, got, c.want)
		}
	}
}

// A passage's quote is given in full, a line of the source to a line, and
// its source where it was found when it reads otherwise there.
func TestQuoteWords(t *testing.T) {
	note := json.RawMessage(`{"kind": "text", "name": "plan.md", "quote": "the box\nis empty"}`)
	th := api.Thread{Anchor: note, Placement: "moved", PlacedOn: 2, PlacedAnchor: json.RawMessage(`{"kind": "text", "quote": "the boxes\nare empty"}`)}
	if got, want := service.QuoteWords(th), "Quote, as the source has it:\n> the box\n> is empty"; got != want {
		t.Errorf("QuoteWords = %q, want %q", got, want)
	}
	if got, want := service.SourceThereWords(th), "Its source there:\n> the boxes\n> are empty"; got != want {
		t.Errorf("SourceThereWords = %q, want %q", got, want)
	}
	for _, th := range []api.Thread{
		{Anchor: note, Placement: "current", PlacedOn: 2, PlacedAnchor: note},
		{Anchor: note, Placement: "current", PlacedOn: 2},
		{Anchor: json.RawMessage(`{"kind": "image", "name": "a.png", "point": [0.5, 0.5]}`)},
	} {
		if got := service.SourceThereWords(th); got != "" {
			t.Errorf("SourceThereWords of %s placed at %s = %q, want none", th.Anchor, th.PlacedAnchor, got)
		}
	}
	if got := service.QuoteWords(api.Thread{Anchor: json.RawMessage(`{"kind": "image", "name": "a.png", "point": [0.5, 0.5]}`)}); got != "" {
		t.Errorf("QuoteWords of a note on a picture = %q, want none", got)
	}
}

// An attachment is named, in the words of a thread, by its name, when it
// has one, and its role.
func TestAttachmentWords(t *testing.T) {
	for _, c := range []struct {
		attachment api.Attachment
		want       string
	}{
		{api.Attachment{Role: "attachment", Meta: json.RawMessage(`{"name": "notes.txt"}`)}, "notes.txt (attachment)"},
		{api.Attachment{Role: "screenshot", Meta: json.RawMessage(`{"clean": true}`)}, "screenshot"},
		{api.Attachment{Role: "preview"}, "preview"},
	} {
		if got := service.AttachmentWords(c.attachment); got != c.want {
			t.Errorf("AttachmentWords(%+v) = %q, want %q", c.attachment, got, c.want)
		}
	}
}

// A note on a video or a sound placed on another version says where it
// moved to, or why it is outdated or unknown there.
func TestPlacementWordsMedia(t *testing.T) {
	video := json.RawMessage(`{"kind": "video", "name": "clip.mp4", "frames": [120, 179], "rate": [24, 1], "point": [0.25, 0.4]}`)
	sound := json.RawMessage(`{"kind": "audio", "start": 2, "end": 3, "low": 200, "high": 800}`)
	for _, c := range []struct {
		anchor            json.RawMessage
		placement, placed string
		want              string
	}{
		{video, "moved", `{"kind": "video", "name": "clip.mp4", "frames": [108, 167], "rate": [24, 1], "point": [0.25, 0.4]}`,
			"Moved on v4 to 00:04.500–00:06.958 (frames 108–167 at 24 fps): the same frames sit there"},
		{video, "moved", `{"kind": "video", "frames": [36, 36], "rate": [24, 1]}`,
			"Moved on v4 to 00:01.500 (frame 36 at 24 fps): the same frames sit there"},
		{video, "outdated", "", "Outdated on v4: the frames changed there since the note"},
		{video, "unknown", "", "Unknown on v4: the frames are not compared yet"},
		{video, "current", "", "Current on v4"},
		{sound, "moved", `{"kind": "audio", "start": 3, "end": 4, "low": 200, "high": 800}`,
			"Moved on v4 to 00:03.000–00:04.000: the same sound sits there"},
		{sound, "moved", `{"kind": "audio", "start": 0.55}`, "Moved on v4 to 00:00.550: the same sound sits there"},
		{sound, "outdated", "", "Outdated on v4: the sound changed there since the note"},
		{sound, "unknown", "", "Unknown on v4: the sounds are not compared yet"},
		{sound, "current", "", "Current on v4"},
	} {
		th := api.Thread{Anchor: c.anchor, Placement: c.placement, PlacedOn: 4}
		if c.placed != "" {
			th.PlacedAnchor = json.RawMessage(c.placed)
		}
		if got := service.PlacementWords(th); got != c.want {
			t.Errorf("PlacementWords of %s placed %q at %s = %q, want %q", c.anchor, c.placement, c.placed, got, c.want)
		}
	}
}

// A note's picture of a video or a sound in words, as agents get it with
// the picture: a frame of the playable copy, or the sound around a range
// with its range and band outlined; none for a Screenshot, which is its
// own picture, or another medium.
func TestMediaPictureWords(t *testing.T) {
	for _, c := range []struct {
		anchor, want string
	}{
		{`{"kind": "video", "name": "clip.mp4", "frames": [120, 179], "rate": [24, 1], "point": [0.25, 0.4]}`, "Frame 120 of the playable copy, 1280 px wide"},
		{`{"kind": "video", "frames": [7, 7], "rate": [30000, 1001]}`, "Frame 7 of the playable copy, 1280 px wide"},
		{`{"kind": "audio", "start": 1.25, "end": 3.25, "low": 200, "high": 800}`, "Picture of the sound from 00:01.250 to 00:03.250, the note's range and band outlined"},
		{`{"kind": "audio", "start": 1.25, "end": 3.25}`, "Picture of the sound from 00:01.250 to 00:03.250, the note's range outlined"},
		{`{"kind": "audio", "start": 2}`, "Picture of the sound from 00:02.000 to 00:02.500, the note's range outlined"},
		{`{"kind": "video", "frames": [1, 2], "rate": [24, 1], "screenshot": {"image": [800, 450], "panels": []}}`, ""},
		{`{"kind": "audio", "start": 1, "screenshot": {"image": [800, 450], "panels": []}}`, ""},
		{`{"kind": "image", "name": "a.png", "point": [0.5, 0.5]}`, ""},
		{`{"kind": "video"}`, ""},
	} {
		if got := service.MediaPictureWords(api.Thread{Anchor: json.RawMessage(c.anchor)}); got != c.want {
			t.Errorf("MediaPictureWords of %s = %q, want %q", c.anchor, got, c.want)
		}
	}
	if got := service.MediaPictureWords(api.Thread{}); got != "" {
		t.Errorf("MediaPictureWords of a general comment = %q", got)
	}
}

// A sound's loudness in words, for agents: integrated loudness and true
// peak once measured, a dash for a value there is none of, as of silence;
// while measured, failed, or of a file without sound, said so.
func TestLoudnessWords(t *testing.T) {
	for _, c := range []struct {
		stats api.MediaStats
		want  string
	}{
		{api.MediaStats{State: "done", Stats: json.RawMessage(`{"spiffaMedia": 1, "duration": 4, "video": null,
			"audio": {"codec": "pcm_s16le", "rate": 48000, "channels": 2, "integrated": -14.2, "lra": 3.1, "truePeak": -1}}`)},
			"Integrated −14.2 LUFS, true peak −1.0 dBTP on v4"},
		{api.MediaStats{State: "done", Stats: json.RawMessage(`{"spiffaMedia": 1, "duration": 4, "video": null,
			"audio": {"codec": "pcm_s16le", "rate": 48000, "channels": 2, "integrated": -23.04, "lra": null, "truePeak": 0.5}}`)},
			"Integrated −23.0 LUFS, true peak 0.5 dBTP on v4"},
		{api.MediaStats{State: "done", Stats: json.RawMessage(`{"spiffaMedia": 1, "duration": 4, "video": null,
			"audio": {"codec": "pcm_s16le", "rate": 48000, "channels": 2, "integrated": null, "lra": null, "truePeak": -0.04}}`)},
			"Integrated —, true peak 0.0 dBTP on v4"},
		{api.MediaStats{State: "done", Stats: json.RawMessage(`{"spiffaMedia": 1, "duration": 4, "video": null, "audio": null}`)},
			"No sound track on v4"},
		{api.MediaStats{State: "pending"}, "Loudness on v4: being measured"},
		{api.MediaStats{State: "failed", Error: "Invalid data found when processing input"},
			"Loudness on v4: Spiffa could not measure it: Invalid data found when processing input"},
	} {
		if got := service.LoudnessWords(c.stats, 4); got != c.want {
			t.Errorf("LoudnessWords of %+v = %q, want %q", c.stats, got, c.want)
		}
	}
}

// A video's UI zones in words, for agents, who see no guide: each video
// file of the role and name asked for (any when "") with its zones, each
// named with its rectangle in percent of the frame; nothing for files
// without zones, or of another type.
func TestUIZoneWords(t *testing.T) {
	zones := json.RawMessage(`{"uiZones": [{"name": "caption", "top": 0.8, "bottom": 0.95, "left": 0.05, "right": 0.95},
		{"name": "score", "top": 0, "bottom": 0.125, "left": 0.6667, "right": 1}]}`)
	files := []api.File{
		{Role: "video", Name: "clip.mp4", MIME: "video/mp4", Meta: zones},
		{Role: "video", Name: "plain.mp4", MIME: "video/mp4"},
		{Role: "video:alt", Name: "alt.mp4", MIME: "video/mp4", Meta: json.RawMessage(`{"uiZones": [{"name": "logo", "top": 0.02, "bottom": 0.1, "left": 0.02, "right": 0.2}]}`)},
		{Role: "image", Name: "still.png", MIME: "image/png", Meta: zones},
	}
	clip := "UI zones of video (clip.mp4) on v3, read from the project's source, as parts of the frame from its top left:\n" +
		"- caption: left 5% to right 95%, top 80% to bottom 95%\n" +
		"- score: left 66.7% to right 100%, top 0% to bottom 12.5%"
	alt := "UI zones of video:alt (alt.mp4) on v3, read from the project's source, as parts of the frame from its top left:\n" +
		"- logo: left 2% to right 20%, top 2% to bottom 10%"
	for _, c := range []struct{ role, name, want string }{
		{"video", "clip.mp4", clip},
		{"video", "", clip},
		{"video", "plain.mp4", ""},
		{"", "", clip + "\n" + alt},
		{"image", "", ""},
		{"audio", "", ""},
	} {
		if got := service.UIZoneWords(files, 3, c.role, c.name); got != c.want {
			t.Errorf("UIZoneWords(%q, %q) = %q, want %q", c.role, c.name, got, c.want)
		}
	}
	if got := service.UIZoneWords(nil, 3, "", ""); got != "" {
		t.Errorf("UIZoneWords of no files = %q", got)
	}
}
