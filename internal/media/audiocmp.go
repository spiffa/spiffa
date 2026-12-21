package media

import "math"

// AudioTolerance is the most, in dBFS, a range of two sounds may differ by
// and still be the same sound: conservative until real versions tune it
// (docs/notes/measurements.md, *Sound: loudness and comparisons*).
const AudioTolerance = -60.0

// AudioSearch is how far, in seconds each way, CompareAudio looks for a
// range that differs at its own place.
const AudioSearch = 10.0

// silentDB is the difference of two signals that do not differ.
const silentDB = -200.0

// AudioCompare is how a range of an old sound compares with a new one: the
// least difference found, in dBFS, and the shift in ms it was found at
// (positive when the range sits later in the new sound).
type AudioCompare struct {
	DiffDB   float64 `json:"diffDb"`
	OffsetMs int     `json:"offsetMs"`
}

// DiffDB is the difference of a and b over the shorter's length: the RMS
// of a − b in dBFS, at least −200, which two silences, or a signal and
// itself, read.
func DiffDB(a, b []float32) float64 {
	n := min(len(a), len(b))
	var sum float64
	for i := range n {
		d := float64(a[i]) - float64(b[i])
		sum += d * d
	}
	if sum == 0 {
		return silentDB
	}
	return max(silentDB, 10*math.Log10(sum/float64(n)))
}

// BestOffset is the shift s, from −maxShift to maxShift samples, at which
// b[maxShift+s:][:len(a)] differs least from a, b being a's span with
// maxShift samples more on each side, at rate samples a second. It
// cross-correlates the 10 ms RMS envelopes of the two, then looks one
// envelope step either side of the best on the samples; a tie goes to the
// shift nearer 0.
func BestOffset(a, b []float32, rate, maxShift int) int {
	hop := max(1, rate/100)
	steps := maxShift / hop
	// envelope steps of b lined up with a's at each whole step of shift
	envA := envelope(a, hop)
	envB := envelope(b[maxShift-steps*hop:], hop)
	best, bestScore := 0, math.Inf(-1)
	for step := -steps; step <= steps; step++ {
		from := steps + step
		if from+len(envA) > len(envB) {
			break
		}
		score := correlation(envA, envB[from:from+len(envA)])
		if score > bestScore || score == bestScore && abs(step) < abs(best) {
			best, bestScore = step, score
		}
	}

	shift, least := 0, math.Inf(1)
	for s := max(-maxShift, (best-1)*hop); s <= min(maxShift, (best+1)*hop); s++ {
		var sum float64
		for i, v := range a {
			d := float64(v) - float64(b[maxShift+s+i])
			sum += d * d
		}
		if sum < least || sum == least && abs(s) < abs(shift) {
			shift, least = s, sum
		}
	}
	return shift
}

// CompareAudio compares the range from start to end seconds of old with
// new, both at rate samples a second and starting at the same moment;
// what lies outside either is silence. The range is compared at its own
// place, and when it differs there by more than AudioTolerance it is
// looked for within AudioSearch either way (BestOffset); the shift that
// differs least is the answer. The range ends at the longer sound's end
// at the latest, so a range far past both (seconds given as milliseconds)
// holds no gigabytes of silence and its difference is not thinned by it.
func CompareAudio(old, new []float32, rate int, start, end float64) AudioCompare {
	from := int(math.Round(start * float64(rate)))
	to := min(int(math.Round(end*float64(rate))), max(len(old), len(new)))
	a := span(old, from, to)
	here := AudioCompare{DiffDB: DiffDB(a, span(new, from, to))}
	if here.DiffDB <= AudioTolerance {
		return here
	}
	reach := int(AudioSearch * float64(rate))
	b := span(new, from-reach, to+reach)
	s := BestOffset(a, b, rate, reach)
	there := AudioCompare{DiffDB: DiffDB(a, b[reach+s:]), OffsetMs: int(math.Round(float64(s) * 1000 / float64(rate)))}
	if there.DiffDB < here.DiffDB {
		return there
	}
	return here
}

// span is x from sample from to sample to, silence where x has none.
func span(x []float32, from, to int) []float32 {
	out := make([]float32, max(0, to-from))
	if from < len(x) && to > 0 {
		copy(out[max(0, -from):], x[max(0, from):min(len(x), to)])
	}
	return out
}

// envelope is the RMS of x over each whole step of hop samples.
func envelope(x []float32, hop int) []float64 {
	out := make([]float64, len(x)/hop)
	for k := range out {
		var sum float64
		for _, v := range x[k*hop : (k+1)*hop] {
			sum += float64(v) * float64(v)
		}
		out[k] = math.Sqrt(sum / float64(hop))
	}
	return out
}

// flatness is how little, relative to its mean, an envelope may vary and
// still be flat: a steady tone's envelope varies only by rounding, and the
// correlation of rounding would find a periodic sound anywhere it plays.
const flatness = 1e-3

// correlation is the Pearson correlation of x and y, of one length; 0
// when either is flat (flatness), as a flat envelope places nothing.
func correlation(x, y []float64) float64 {
	n := float64(len(x))
	var sx, sy float64
	for i := range x {
		sx, sy = sx+x[i], sy+y[i]
	}
	mx, my := sx/n, sy/n
	var xy, xx, yy float64
	for i := range x {
		dx, dy := x[i]-mx, y[i]-my
		xy, xx, yy = xy+dx*dy, xx+dx*dx, yy+dy*dy
	}
	if xx <= sq(flatness*mx)*n || yy <= sq(flatness*my)*n {
		return 0
	}
	return xy / math.Sqrt(xx*yy)
}

func abs(n int) int { return max(n, -n) }

func sq(x float64) float64 { return x * x }
