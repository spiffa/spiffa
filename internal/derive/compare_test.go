package derive

import (
	"encoding/json"
	"math"
	"os"
	"testing"

	"github.com/spiffa/spiffa/internal/media"
	"github.com/spiffa/spiffa/internal/store"
)

// band is a band's low and high for AudioCompare.
func band(low, high float64) (*float64, *float64) { return &low, &high }

// The difference of a range of a sound against another, with the offset
// found where it differs at offset 0: the same file does not differ, noise
// a second later is found a second later, a gap in a tone differs, and a
// band hears a gap in it but not a hum below it.
func TestAudioCompare(t *testing.T) {
	h, q := mediaQueue(t, FFmpegLane)
	stored := map[string]string{}
	for _, name := range []string{"tone-1k.wav", "tone-1k-gap.wav", "noise.wav", "noise-shift.wav", "noise-gap.wav", "noise-hum.wav"} {
		stored[name] = h.store(t, mediaFixture(t, name))
	}
	low, high := band(2000, 4000)
	type check func(c media.AudioCompare) bool
	below := func(c media.AudioCompare) bool { return c.DiffDB <= media.AudioTolerance && c.OffsetMs == 0 }
	above := func(c media.AudioCompare) bool { return c.DiffDB > media.AudioTolerance }
	cases := []struct {
		name          string
		source, other string
		params        AudioCompare
		want          check
	}{
		{"the same file", "tone-1k.wav", "tone-1k.wav", AudioCompare{Start: 1, End: 2},
			func(c media.AudioCompare) bool { return c == media.AudioCompare{DiffDB: -200} }},
		{"noise a second later", "noise.wav", "noise-shift.wav", AudioCompare{Start: 2, End: 3},
			func(c media.AudioCompare) bool {
				return c.DiffDB <= media.AudioTolerance && math.Abs(float64(c.OffsetMs)-1000) <= 10
			}},
		{"a gap in the tone", "tone-1k.wav", "tone-1k-gap.wav", AudioCompare{Start: 1.8, End: 2.7}, above},
		{"the tone without its gap", "tone-1k-gap.wav", "tone-1k.wav", AudioCompare{Start: 1.8, End: 2.7}, above},
		{"a gap in noise, in the band", "noise.wav", "noise-gap.wav", AudioCompare{Start: 1.8, End: 2.7, Low: low, High: high}, above},
		{"a hum under the band", "noise.wav", "noise-hum.wav", AudioCompare{Start: 1.8, End: 2.7, Low: low, High: high}, below},
		{"a hum without a band", "noise.wav", "noise-hum.wav", AudioCompare{Start: 1.8, End: 2.7}, above},
		{"a range past the sound's end", "tone-1k.wav", "tone-1k-gap.wav", AudioCompare{Start: 1000, End: 1003}, below},
	}
	asked := make([]store.Derivative, len(cases))
	for i, c := range cases {
		c.params.Other = stored[c.other]
		asked[i] = request(t, q, Request{Source: stored[c.source], Recipe: AudioCompareRecipe, Params: c.params})
	}
	start(t, q)
	for i, c := range cases {
		d := h.ended(t, asked[i].DerivativeKey)
		if d.State != "done" {
			t.Errorf("%s: %+v, want done", c.name, d)
			continue
		}
		text := h.blobText(t, d.Output)
		var got media.AudioCompare
		if err := json.Unmarshal([]byte(text), &got); err != nil {
			t.Fatalf("%s: %v\n%s", c.name, err, text)
		}
		if !c.want(got) {
			t.Errorf("%s: %s", c.name, text)
		}
	}
}

// A range is decoded as far as the sound goes, never padded past its end:
// a note whose end lies far past a 4 s sound's (seconds given as
// milliseconds) holds no more than the sound in memory.
func TestDecodeRangeStopsAtTheSoundsEnd(t *testing.T) {
	tone := mediaFixture(t, "tone-1k.wav")
	j := Job{SourcePath: tone, Dir: t.TempDir(), Tools: checkoutTools(t)}
	for _, c := range []struct {
		name          string
		from, seconds float64
		want          int
	}{
		{"inside the sound", 1, 2, 2 * pcmRate},
		{"over its end", 2, 1000, 2 * pcmRate},
		{"past its end", 990, 1020, 0},
	} {
		got, err := decodeRange(t.Context(), j, tone, c.from, c.seconds, 0, 0)
		if err != nil || len(got) < c.want-pcmRate/100 || len(got) > c.want+pcmRate/100 {
			t.Errorf("%s: %d samples, %v; want about %d", c.name, len(got), err, c.want)
		}
	}
}

// An other file that was never stored, or whose blob a collection removed
// after its version was purged, fails the comparison at once, for good.
func TestAudioCompareOtherGone(t *testing.T) {
	h, q := mediaQueue(t, FFmpegLane)
	source, purged := h.store(t, mediaFixture(t, "noise.wav")), h.store(t, mediaFixture(t, "noise-gap.wav"))
	if err := os.Remove(h.fs.Path(purged)); err != nil {
		t.Fatal(err)
	}
	never := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	var asked []store.Derivative
	for _, other := range []string{never, purged} {
		asked = append(asked, request(t, q, Request{Source: source, Recipe: AudioCompareRecipe, Params: AudioCompare{Other: other, Start: 1, End: 2}}))
	}
	start(t, q)
	for i, other := range []string{never, purged} {
		if d := h.ended(t, asked[i].DerivativeKey); d.State != "failed" || d.Error != "the other file is gone: "+other[:8] ||
			d.Attempts != 1 || d.NotBefore != "" {
			t.Errorf("a comparison with %s gone = %+v, want failed for good, once", other[:8], d)
		}
	}
}

// A band is four cascaded 2-pole high-passes at its low, then four
// low-passes at its high, 48 dB an octave on each side.
func TestBandFilter(t *testing.T) {
	want := "highpass=f=2000:p=2,highpass=f=2000:p=2,highpass=f=2000:p=2,highpass=f=2000:p=2," +
		"lowpass=f=4000:p=2,lowpass=f=4000:p=2,lowpass=f=4000:p=2,lowpass=f=4000:p=2"
	if got := bandFilter(2000, 4000); got != want {
		t.Errorf("bandFilter(2000, 4000) = %q, want %q", got, want)
	}
	if got := bandFilter(0, 0); got != "" {
		t.Errorf("bandFilter without a band = %q, want none", got)
	}
}
