package media

import (
	"encoding/json"
	"strings"
	"testing"
)

// A video anchor counts frames on the review timeline at its rate, with a
// point, a rectangle or a Screenshot of the frame at most; the older start
// in seconds, a range that runs backwards, a rate of no frames, a spot off
// the frame and a field it does not have are refused, naming the field.
func TestParseVideoAnchor(t *testing.T) {
	shot := `"screenshot": {"image": [1080, 1920], "panels": [{"label": "A", "asset": "clip-01", "version": 1, "role": "video", "name": "clip.mp4", "rect": [0, 0, 1, 1]}]}`
	for _, c := range []struct {
		why, anchor, refusal string
	}{
		{"a range", `{"kind": "video", "frames": [120, 179], "rate": [24, 1]}`, ""},
		{"one frame named", `{"kind": "video", "name": "clip.mp4", "frames": [120, 120], "rate": [30000, 1001]}`, ""},
		{"a point", `{"kind": "video", "frames": [0, 0], "rate": [24, 1], "point": [0.25, 0.4]}`, ""},
		{"a rect", `{"kind": "video", "frames": [0, 3], "rate": [24, 1], "rect": [0.1, 0.2, 0.3, 0.45]}`, ""},
		{"a Screenshot", `{"kind": "video", "frames": [120, 120], "rate": [24, 1], ` + shot + `}`, ""},
		{"a pin in panel B", `{"kind": "video", "frames": [1, 1], "rate": [24, 1], "point": [1, 1], "page": {"asset": "clip-01", "version": 2}}`, ""},
		{"the older start in seconds", `{"kind": "video", "start": 133.04}`, "a video anchor counts frames: frames [first, last] and rate [num, den]"},
		{"no rate", `{"kind": "video", "frames": [1, 2]}`, "a video anchor counts frames"},
		{"last before first", `{"kind": "video", "frames": [10, 9], "rate": [24, 1]}`, "frames"},
		{"a frame before 0", `{"kind": "video", "frames": [-1, 9], "rate": [24, 1]}`, "frames"},
		{"three frames", `{"kind": "video", "frames": [1, 2, 3], "rate": [24, 1]}`, "frames"},
		{"a rate of den 0", `{"kind": "video", "frames": [1, 2], "rate": [24, 0]}`, "rate"},
		{"a rate of one number", `{"kind": "video", "frames": [1, 2], "rate": [24]}`, "rate"},
		{"a point past 1", `{"kind": "video", "frames": [1, 2], "rate": [24, 1], "point": [1.2, 0.5]}`, "point"},
		{"a rect past the frame", `{"kind": "video", "frames": [1, 2], "rate": [24, 1], "rect": [0.8, 0.2, 0.3, 0.4]}`, "rect"},
		{"a rect 0 high", `{"kind": "video", "frames": [1, 2], "rate": [24, 1], "rect": [0.1, 0.2, 0.3, 0]}`, "rect"},
		{"a point and a rect", `{"kind": "video", "frames": [1, 2], "rate": [24, 1], "point": [0.5, 0.5], "rect": [0.1, 0.1, 0.2, 0.2]}`, "point"},
		{"a region field", `{"kind": "video", "frames": [1, 2], "rate": [24, 1], "region": {"x": 0.1, "y": 0.1, "w": 0.2, "h": 0.2}}`, "region"},
		{"a Screenshot without panels", `{"kind": "video", "frames": [1, 1], "rate": [24, 1], "screenshot": {"image": [1080, 1920], "panels": []}}`, "screenshot.panels"},
		{"a page without its version", `{"kind": "video", "frames": [1, 1], "rate": [24, 1], "page": {"asset": "clip-01"}}`, "page"},
		{"another kind", `{"kind": "audio", "start": 1}`, "kind"},
	} {
		a, err := ParseVideoAnchor(json.RawMessage(c.anchor))
		if c.refusal == "" {
			if err != nil {
				t.Errorf("%s: %v", c.why, err)
			} else if a.Frames[1] < a.Frames[0] || a.Rate.Den == 0 {
				t.Errorf("%s: %+v", c.why, a)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.refusal) {
			t.Errorf("%s: %v, want a refusal naming %q", c.why, err, c.refusal)
		}
	}
}

// An audio anchor is a moment or a range in seconds, with a band in Hz of
// both bounds or none; a band of one bound, a band that runs backwards, an
// end at or before the start and a field it does not have are refused.
func TestParseAudioAnchor(t *testing.T) {
	for _, c := range []struct {
		why, anchor, refusal string
	}{
		{"a moment", `{"kind": "audio", "start": 0}`, ""},
		{"a range with a band", `{"kind": "audio", "name": "near.wav", "start": 12, "end": 14.5, "low": 200, "high": 800}`, ""},
		{"a Screenshot", `{"kind": "audio", "start": 12, "end": 14.5, "screenshot": {"image": [1400, 600], "panels": [{"label": "A", "asset": "sound-01", "version": 1, "role": "audio", "name": "a.wav", "rect": [0, 0, 1, 1]}]}}`, ""},
		{"no start", `{"kind": "audio", "end": 2}`, "start"},
		{"a start before 0", `{"kind": "audio", "start": -1}`, "start"},
		{"a band of one bound", `{"kind": "audio", "start": 1, "low": 200}`, "low"},
		{"low at high", `{"kind": "audio", "start": 1, "low": 800, "high": 800}`, "low"},
		{"low above high", `{"kind": "audio", "start": 1, "low": 900, "high": 800}`, "low"},
		{"end at start", `{"kind": "audio", "start": 2, "end": 2}`, "end"},
		{"end before start", `{"kind": "audio", "start": 2, "end": 1}`, "end"},
		{"an unknown field", `{"kind": "audio", "start": 1, "point": [0.5, 0.5]}`, "point"},
		{"another kind", `{"kind": "video", "frames": [1, 1], "rate": [24, 1]}`, "kind"},
	} {
		_, err := ParseAudioAnchor(json.RawMessage(c.anchor))
		if c.refusal == "" {
			if err != nil {
				t.Errorf("%s: %v", c.why, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.refusal) {
			t.Errorf("%s: %v, want a refusal naming %q", c.why, err, c.refusal)
		}
	}
}

// A file's UI zones are its meta's uiZones, each named, with its edges from
// 0 to 1 and top above bottom, left of right; a meta without them has none.
func TestUIZones(t *testing.T) {
	zones, err := UIZones(json.RawMessage(`{"uiZones": [{"name": "caption", "top": 0.8, "bottom": 0.95, "left": 0.05, "right": 0.95}], "pixels": [1, 2]}`))
	if err != nil || len(zones) != 1 || zones[0] != (Zone{Name: "caption", Top: 0.8, Bottom: 0.95, Left: 0.05, Right: 0.95}) {
		t.Errorf("UIZones = %+v, %v", zones, err)
	}
	for _, meta := range []string{``, `null`, `{}`, `{"models": ["model"]}`} {
		if zones, err := UIZones(json.RawMessage(meta)); zones != nil || err != nil {
			t.Errorf("UIZones(%s) = %+v, %v; want none", meta, zones, err)
		}
	}
	for _, c := range []struct{ meta, refusal string }{
		{`{"uiZones": [{"name": "caption", "top": 0.9, "bottom": 0.8, "left": 0, "right": 1}]}`, "caption"},
		{`{"uiZones": [{"name": "caption", "top": 0.8, "bottom": 0.8, "left": 0, "right": 1}]}`, "top"},
		{`{"uiZones": [{"name": "side", "top": 0, "bottom": 1, "left": 0.5, "right": 0.5}]}`, "left"},
		{`{"uiZones": [{"name": "side", "top": 0, "bottom": 1.5, "left": 0, "right": 1}]}`, "side"},
		{`{"uiZones": [{"top": 0, "bottom": 1, "left": 0, "right": 1}]}`, "name"},
		{`{"uiZones": [{"name": "side", "top": 0, "bottom": 1, "left": 0}]}`, "right"},
		{`{"uiZones": [{"name": "side", "top": 0, "bottom": 1, "left": 0, "right": 1, "colour": "red"}]}`, "colour"},
		{`{"uiZones": {"name": "side"}}`, "uiZones"},
	} {
		if _, err := UIZones(json.RawMessage(c.meta)); err == nil || !strings.Contains(err.Error(), c.refusal) {
			t.Errorf("UIZones(%s): %v, want a refusal naming %q", c.meta, err, c.refusal)
		}
	}
}
