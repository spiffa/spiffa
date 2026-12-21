package media

import (
	"math"
	"path/filepath"
	"testing"
)

// loudness is ffmpeg's EBU R128 measure of a fixture, read.
func loudness(t *testing.T, name string) Loudness {
	t.Helper()
	return loudnessAt(t, fixture(t, name))
}

// loudnessAt is ffmpeg's EBU R128 measure of the sound at path, read.
func loudnessAt(t *testing.T, path string) Loudness {
	t.Helper()
	name := filepath.Base(path)
	_, stderr := ffmpeg(t, "-nostats", "-i", path, "-map", "0:a:0", "-af", "ebur128=peak=true", "-f", "null", "-")
	l, err := ParseEBUR128(stderr)
	if err != nil {
		t.Fatalf("%s: %v\n%s", name, err, stderr)
	}
	return l
}

func near(v *float64, want, within float64) bool { return v != nil && math.Abs(*v-want) <= within }

func TestParseEBUR128(t *testing.T) {
	tone := loudness(t, "tone-1k.wav")
	if !near(tone.Integrated, -41.1, 0.1) || !near(tone.LRA, 0, 0) || !near(tone.TruePeak, -41.1, 0.1) {
		t.Errorf("tone-1k.wav = %s; want I −41.1 LUFS, LRA 0.0, TP −41.1 dBFS", tone)
	}
	// ffmpeg prints I −70.0, LRA 0.0 and Peak −inf for silence
	if silence := loudness(t, "silence.wav"); silence.Integrated != nil || silence.LRA != nil || silence.TruePeak != nil {
		t.Errorf("silence.wav = %s; want all null", silence)
	}
	// a sound of no samples, for which ffmpeg prints Peak 0.0, has nothing
	// to measure either
	empty := filepath.Join(t.TempDir(), "empty.wav")
	ffmpeg(t, "-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo", "-t", "0", empty)
	if l := loudnessAt(t, empty); l.Integrated != nil || l.LRA != nil || l.TruePeak != nil {
		t.Errorf("a sound of no samples = %s; want all null", l)
	}
	if _, err := ParseEBUR128([]byte("[wav @ 0x1] no 'fmt ' or 'XMA2' tag found\n")); err == nil {
		t.Error("ParseEBUR128 read a summary from output without one")
	}
}
