package media

import (
	"encoding/json"
	"slices"
	"testing"
)

// A note's run of frame hashes is current at its own frames, moved to the
// nearest place it is found at, and outdated where it is not found: on the
// lossless fixtures, frames 40–50 of count-24 sit at 28–38 of count-24-trim
// (12 frames trimmed off its start) and stay at 40–50 of count-24-edit,
// whose frame 30 changed. A range past the end of either is outdated, even
// where its run is found earlier (the brief's rule).
func TestReanchorVideo(t *testing.T) {
	count, trim, edit := frameHashes(t, "count-24.mp4"), frameHashes(t, "count-24-trim.mp4"), frameHashes(t, "count-24-edit.mp4")
	for _, c := range []struct {
		what     string
		frames   []int
		old, new FrameHashes
		state    string
		moved    []int
	}{
		{"frames trimmed off the start", []int{40, 50}, count, trim, "moved", []int{28, 38}},
		{"a range over the changed frame", []int{28, 32}, count, edit, "outdated", nil},
		{"a range away from the changed frame", []int{40, 50}, count, edit, "current", nil},
		{"one frame, the same", []int{0, 0}, count, edit, "current", nil},
		{"a range past the new end", []int{90, 95}, count, count[:80], "outdated", nil},
		{"a range past the new end, found earlier", []int{90, 95}, count, trim, "outdated", nil},
		{"a range past the old end", []int{90, 99}, trim, count, "outdated", nil},
		{"a run found twice, nearer the second", []int{5, 6}, FrameHashes{"x", "y", "z", "w", "v", "b", "b", "u"},
			FrameHashes{"b", "b", "y", "z", "w", "v", "b", "b"}, "moved", []int{6, 7}},
		{"a run found twice, as near each", []int{3, 4}, FrameHashes{"x", "y", "z", "b", "b", "w", "v"},
			FrameHashes{"x", "b", "b", "z", "y", "b", "b"}, "moved", []int{1, 2}},
	} {
		a := VideoAnchor{Kind: "video", Name: "clip.mp4", Frames: c.frames, Rate: &Rate{24, 1}, Point: []float64{0.25, 0.4}}
		got := ReanchorVideo(a, c.old, c.new)
		if got.State != c.state {
			t.Errorf("%s: %s, want %s", c.what, got.State, c.state)
			continue
		}
		if c.moved == nil {
			if got.Anchor != nil {
				t.Errorf("%s: anchor %s, want none", c.what, got.Anchor)
			}
			continue
		}
		placed, err := ParseVideoAnchor(got.Anchor)
		if err != nil {
			t.Errorf("%s: the anchor moved %s: %v", c.what, got.Anchor, err)
			continue
		}
		if !slices.Equal(placed.Frames, c.moved) || placed.Name != "clip.mp4" || *placed.Rate != (Rate{24, 1}) || !slices.Equal(placed.Point, a.Point) {
			t.Errorf("%s: moved to %s, want frames %v and the rest as it was", c.what, got.Anchor, c.moved)
		}
	}
	if slices.Equal(count[28:33], edit[28:33]) || !slices.Equal(count[12:], trim[:len(count)-12]) {
		t.Fatal("the fixtures are not as this test reads them: count-24-edit changes frame 30, count-24-trim drops 12 frames")
	}
}

// A note's range of a sound is current where the comparison finds it at its
// place (under 10 ms off), moved by the shift it was found at, and
// outdated when it differs by more than the tolerance anywhere.
func TestReanchorAudio(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	for _, c := range []struct {
		what       string
		a          AudioAnchor
		compare    AudioCompare
		state      string
		start, end *float64
		low        *float64
	}{
		{"the same sound", AudioAnchor{Start: f(2), End: f(3)}, AudioCompare{DiffDB: -200}, "current", nil, nil, nil},
		{"9 ms off", AudioAnchor{Start: f(2), End: f(3)}, AudioCompare{DiffDB: -90, OffsetMs: -9}, "current", nil, nil, nil},
		{"a second later", AudioAnchor{Start: f(2), End: f(3), Low: f(200), High: f(800)}, AudioCompare{DiffDB: -200, OffsetMs: 1000},
			"moved", f(3), f(4), f(200)},
		{"a moment 1.25 s earlier", AudioAnchor{Start: f(1.8)}, AudioCompare{DiffDB: -70, OffsetMs: -1250}, "moved", f(0.55), nil, nil},
		{"cut off before the start", AudioAnchor{Start: f(0.5), End: f(1)}, AudioCompare{DiffDB: -70, OffsetMs: -700}, "moved", f(0), f(0.3), nil},
		{"changed", AudioAnchor{Start: f(1.8), End: f(2.7)}, AudioCompare{DiffDB: -43.5}, "outdated", nil, nil, nil},
		{"changed, its least difference elsewhere", AudioAnchor{Start: f(1.8), End: f(2.7)}, AudioCompare{DiffDB: -49.2, OffsetMs: 1952},
			"outdated", nil, nil, nil},
	} {
		c.a.Kind = "audio"
		got := ReanchorAudio(c.a, c.compare, AudioTolerance)
		if got.State != c.state {
			t.Errorf("%s: %s, want %s", c.what, got.State, c.state)
			continue
		}
		if c.start == nil {
			if got.Anchor != nil {
				t.Errorf("%s: anchor %s, want none", c.what, got.Anchor)
			}
			continue
		}
		placed, err := ParseAudioAnchor(got.Anchor)
		if err != nil {
			t.Errorf("%s: the anchor moved %s: %v", c.what, got.Anchor, err)
			continue
		}
		if *placed.Start != *c.start || (placed.End == nil) != (c.end == nil) || c.end != nil && *placed.End != *c.end ||
			(placed.Low == nil) != (c.low == nil) || c.low != nil && *placed.Low != *c.low {
			raw, _ := json.Marshal(c.a)
			t.Errorf("%s: %s moved to %s, want start %v, end %v", c.what, raw, got.Anchor, *c.start, c.end)
		}
	}
}
