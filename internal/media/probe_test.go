package media

import "testing"

// probe is ffprobe's JSON of a fixture, as the media-stats recipe asks.
func probe(t *testing.T, name string) []byte {
	t.Helper()
	out, _ := ffprobe(t, "-v", "error", "-print_format", "json", "-show_format", "-show_streams", fixture(t, name))
	return out
}

func TestParseProbe(t *testing.T) {
	info, err := ParseProbe(probe(t, "count-24.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	v, a := info.Video, info.Audio
	if v == nil || a == nil {
		t.Fatalf("count-24.mp4: video %v, audio %v; want both", v, a)
	}
	if v.Codec != "h264" || v.Width != 320 || v.Height != 180 || v.Rotation != 0 ||
		v.RFrameRate != (Rate{24, 1}) || v.AvgFrameRate != (Rate{24, 1}) || v.PixFmt != "yuv420p" {
		t.Errorf("count-24.mp4 video = %+v", *v)
	}
	if a.Codec != "aac" || a.SampleRate != 48000 || a.Channels != 1 {
		t.Errorf("count-24.mp4 audio = %+v", *a)
	}
	if info.Duration < 3.99 || info.Duration > 4.05 {
		t.Errorf("count-24.mp4 duration = %v, want about 4 s", info.Duration)
	}

	if info, err := ParseProbe(probe(t, "count-24-noaudio.mp4")); err != nil || info.Audio != nil || info.Video == nil {
		t.Errorf("count-24-noaudio.mp4 = %+v, %v; want video and no audio", info, err)
	}
	if info, err := ParseProbe(probe(t, "rotated.mov")); err != nil || info.Video == nil ||
		info.Video.Rotation != 90 || info.Video.Width != 180 || info.Video.Height != 320 {
		t.Errorf("rotated.mov = %+v, %v; want 180 × 320, rotation 90", info.Video, err)
	}
	if info, err := ParseProbe(probe(t, "hlg.mp4")); err != nil || info.Video == nil ||
		info.Video.Transfer != "arib-std-b67" || info.Video.Codec != "hevc" {
		t.Errorf("hlg.mp4 = %+v, %v; want hevc, transfer arib-std-b67", info.Video, err)
	}
	if info, err := ParseProbe(probe(t, "tone-1k.wav")); err != nil || info.Video != nil || info.Audio == nil ||
		info.Audio.Codec != "pcm_s16le" || info.Audio.Channels != 2 || info.Audio.SampleRate != 48000 {
		t.Errorf("tone-1k.wav = %+v, %v; want stereo 48 kHz pcm_s16le and no video", info, err)
	}
	if _, err := ParseProbe([]byte("moov atom not found")); err == nil {
		t.Error("ParseProbe took text that is not JSON")
	}
}

func TestReviewRate(t *testing.T) {
	for _, c := range []struct {
		r, avg Rate
		want   Rate
		vfr    bool
	}{
		{Rate{24, 1}, Rate{24, 1}, Rate{24, 1}, false},
		{Rate{30000, 1001}, Rate{30000, 1001}, Rate{30000, 1001}, false},
		{Rate{30, 1}, Rate{30, 1}, Rate{30, 1}, false},
		{Rate{90000, 1}, Rate{30000, 1001}, Rate{30000, 1001}, true}, // r above 120: a timebase
		{Rate{30, 1}, Rate{2996, 100}, Rate{30000, 1001}, true},
		{Rate{90000, 1}, Rate{172, 10}, Rate{17, 1}, true}, // no standard rate within 2 %
	} {
		got, vfr := ReviewRate(VideoInfo{RFrameRate: c.r, AvgFrameRate: c.avg})
		if got != c.want || vfr != c.vfr {
			t.Errorf("ReviewRate(r %v, avg %v) = %v, %v; want %v, %v", c.r, c.avg, got, vfr, c.want, c.vfr)
		}
	}
}

// vfr.mp4's frames come alternately 41.7 and 25 ms apart: it is shown at
// 29.97 fps.
func TestReviewRateOfVFR(t *testing.T) {
	info, err := ParseProbe(probe(t, "vfr.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	if r, vfr := ReviewRate(*info.Video); r != (Rate{30000, 1001}) || !vfr {
		t.Errorf("vfr.mp4 (r %v, avg %v) reviews at %v, vfr %v; want 30000/1001, vfr", info.Video.RFrameRate, info.Video.AvgFrameRate, r, vfr)
	}
}
