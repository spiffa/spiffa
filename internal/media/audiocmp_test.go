package media

import (
	"math"
	"math/rand/v2"
	"runtime"
	"testing"
)

// noiseOf is seconds of white noise at 48 kHz, amplitude 0.1, the same
// for a seed.
func noiseOf(seed uint64, seconds float64) []float32 {
	r := rand.New(rand.NewPCG(seed, seed))
	out := make([]float32, int(seconds*48000))
	for i := range out {
		out[i] = float32(0.1 * (2*r.Float64() - 1))
	}
	return out
}

// delayed is x after n samples of silence.
func delayed(x []float32, n int) []float32 { return append(make([]float32, n), x...) }

// The difference of two signals is the RMS of their difference in dBFS,
// −200 for no difference; the range's offset is found to the sample within
// AudioSearch, and only when the range differs at offset 0.
func TestAudioCompareSignals(t *testing.T) {
	silence, noise := make([]float32, 4800), noiseOf(1, 4)
	half := make([]float32, 4800)
	for i := range half {
		half[i] = 0.1
	}
	for _, c := range []struct {
		name string
		a, b []float32
		want float64
	}{
		{"two silences", silence, silence, -200},
		{"the same noise", noise, noise, -200},
		{"0.1 against silence", half, silence, -20},
	} {
		if got := DiffDB(c.a, c.b); math.Abs(got-c.want) > 1e-6 {
			t.Errorf("DiffDB of %s = %g, want %g", c.name, got, c.want)
		}
	}

	// b holds a's span and 1000 samples more on each side
	a := noise[48000:96000]
	if got := BestOffset(a, noise[48000-1000-237:96000+1000-237], 48000, 1000); got != 237 {
		t.Errorf("BestOffset of noise 237 samples later = %d, want 237", got)
	}
	if got := BestOffset(a, noise[48000-1000+512:96000+1000+512], 48000, 1000); got != -512 {
		t.Errorf("BestOffset of noise 512 samples earlier = %d, want -512", got)
	}

	for _, c := range []struct {
		name     string
		old, new []float32
		start    float64
		end      float64
		want     AudioCompare
	}{
		{"the same noise", noise, noise, 1, 2, AudioCompare{DiffDB: -200, OffsetMs: 0}},
		{"noise 0.7234 s later", noise, delayed(noise, 34723), 1, 2, AudioCompare{DiffDB: -200, OffsetMs: 723}},
		{"noise 1.5 s earlier", delayed(noise, 72000), noise, 2, 3, AudioCompare{DiffDB: -200, OffsetMs: -1500}},
	} {
		if got := CompareAudio(c.old, c.new, 48000, c.start, c.end); got != c.want {
			t.Errorf("CompareAudio of %s = %+v, want %+v", c.name, got, c.want)
		}
	}
	// other noise has no offset to find: the difference stays above the
	// tolerance, at the offset that differs least
	if got := CompareAudio(noise, noiseOf(2, 4), 48000, 1, 2); got.DiffDB <= AudioTolerance {
		t.Errorf("CompareAudio of other noise = %+v, want above %g", got, AudioTolerance)
	}
	// a steady tone plays everywhere, so its gap is a change, not a move
	tone, gap := make([]float32, 4*48000), make([]float32, 4*48000)
	for i := range tone {
		tone[i] = float32(0.0125 * math.Sin(2*math.Pi*1000*float64(i)/48000))
		if i < 2*48000 || i >= 5*48000/2 {
			gap[i] = tone[i]
		}
	}
	if got := CompareAudio(tone, gap, 48000, 1.8, 2.7); got.DiffDB <= AudioTolerance || abs(got.OffsetMs) >= 10 {
		t.Errorf("CompareAudio of a tone and its gap = %+v, want above %g, unmoved", got, AudioTolerance)
	}
	// a range moved further than AudioSearch is not found
	if got := CompareAudio(noise, delayed(noise, 11*48000), 48000, 1, 2); got.DiffDB <= AudioTolerance {
		t.Errorf("CompareAudio of noise 11 s later = %+v, want above %g", got, AudioTolerance)
	}
}

// A range whose end lies far past both sounds (seconds given as
// milliseconds) is compared up to the longer sound's end: no silence the
// length of the range is held, and the answer is the one of the range cut
// there.
func TestAudioComparePastTheEnd(t *testing.T) {
	noise, other := noiseOf(1, 3), noiseOf(2, 3)
	for _, c := range []struct {
		name       string
		old, new   []float32
		start, end float64
		want       AudioCompare
	}{
		{"nothing decoded", nil, nil, 10, 3010, AudioCompare{DiffDB: -200}},
		{"the same noise", noise, noise, 0.5, 3000, AudioCompare{DiffDB: -200}},
		{"other noise", noise, other, 0.5, 3000, CompareAudio(noise, other, 48000, 0.5, 3)},
	} {
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		got := CompareAudio(c.old, c.new, 48000, c.start, c.end)
		runtime.ReadMemStats(&m1)
		if got != c.want {
			t.Errorf("CompareAudio of %s = %+v, want %+v", c.name, got, c.want)
		}
		if mb := (m1.TotalAlloc - m0.TotalAlloc) >> 20; mb > 16 {
			t.Errorf("CompareAudio of %s allocated %d MB, want a few", c.name, mb)
		}
	}
}
