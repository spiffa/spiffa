package media

import (
	"encoding/json"
	"maps"
	"math"
	"testing"
)

func ptr(v float64) *float64 { return &v }

func TestStatsChanges(t *testing.T) {
	audio := func(i, lra, tp *float64) *AudioStats {
		return &AudioStats{Codec: "pcm_s16le", Rate: 48000, Channels: 2, Loudness: Loudness{Integrated: i, LRA: lra, TruePeak: tp}}
	}
	prev := Stats{SpiffaMedia: 1, Duration: 4, Audio: audio(ptr(-41.1), ptr(0), ptr(-41.1))}
	cur := Stats{SpiffaMedia: 1, Duration: 4.5, Audio: audio(ptr(-38.1), ptr(1.5), ptr(-38))}
	got := StatsChanges(prev, cur)
	want := map[string]float64{"duration": 0.5, "integrated": 3, "lra": 1.5, "truePeak": 3.1}
	if !maps.EqualFunc(got, want, func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }) {
		t.Errorf("StatsChanges = %v, want %v", got, want)
	}

	// silence measures no loudness, and a video without sound has no audio
	silent := Stats{SpiffaMedia: 1, Duration: 4, Audio: audio(nil, nil, nil)}
	if got := StatsChanges(prev, silent); len(got) != 1 || got["duration"] != 0 {
		t.Errorf("StatsChanges to silence = %v, want only duration 0", got)
	}
	mute := Stats{SpiffaMedia: 1, Duration: 4, Video: &VideoStats{Codec: "h264", Width: 320, Height: 180, Rate: Rate{24, 1}}}
	if got := StatsChanges(mute, cur); len(got) != 1 || math.Abs(got["duration"]-0.5) > 1e-9 {
		t.Errorf("StatsChanges from no audio = %v, want only duration 0.5", got)
	}
}

// Stats is the media-stats recipe's JSON.
func TestStatsJSON(t *testing.T) {
	s := Stats{SpiffaMedia: 1, Duration: 4,
		Video: &VideoStats{Codec: "h264", Width: 320, Height: 180, Rate: Rate{24, 1}, PixFmt: "yuv420p"},
		Audio: &AudioStats{Codec: "aac", Rate: 48000, Channels: 1, Loudness: Loudness{Integrated: ptr(-41.1)}}}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"spiffaMedia":1,"duration":4,` +
		`"video":{"codec":"h264","width":320,"height":180,"rotation":0,"rate":[24,1],"vfr":false,"pixFmt":"yuv420p","transfer":"","hdr":false},` +
		`"audio":{"codec":"aac","rate":48000,"channels":1,"integrated":-41.1,"lra":null,"truePeak":null}}`
	if string(data) != want {
		t.Errorf("Stats as JSON =\n%s\nwant\n%s", data, want)
	}
	if data, _ := json.Marshal(Stats{SpiffaMedia: 1, Duration: 2}); string(data) != `{"spiffaMedia":1,"duration":2,"video":null,"audio":null}` {
		t.Errorf("Stats without streams as JSON = %s", data)
	}
}
