package media

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Loudness is a sound's EBU R128 measure: integrated loudness in LUFS,
// loudness range in LU and true peak in dBFS, each null when there is
// nothing to measure.
type Loudness struct {
	Integrated *float64 `json:"integrated"`
	LRA        *float64 `json:"lra"`
	TruePeak   *float64 `json:"truePeak"`
}

func (l Loudness) String() string {
	show := func(v *float64) string {
		if v == nil {
			return "null"
		}
		return strconv.FormatFloat(*v, 'f', 1, 64)
	}
	return fmt.Sprintf("I %s LUFS, LRA %s LU, TP %s dBFS", show(l.Integrated), show(l.LRA), show(l.TruePeak))
}

// silentGate is the integrated loudness ffmpeg prints when nothing is above
// the absolute gate, as for silence.
const silentGate = -70

var (
	integrated = regexp.MustCompile(`(?m)^\s*I:\s+(\S+) LUFS$`)
	lra        = regexp.MustCompile(`(?m)^\s*LRA:\s+(\S+) LU$`)
	truePeak   = regexp.MustCompile(`(?m)^\s*True peak:\s*\n\s*Peak:\s+(\S+) dBFS$`)
)

// noSamples is what ffmpeg says, as a warning, when it decoded nothing:
// for a sound of no samples it prints a summary with a true peak of 0.0.
const noSamples = "Output file is empty, nothing was encoded"

// ParseEBUR128 reads the summary ffmpeg's ebur128=peak=true filter writes
// to stderr at the end. An integrated loudness of −70 (the gate) or −inf
// is null, and so is the loudness range then, which ffmpeg prints as 0.0
// for silence; a true peak of −inf is null. A sound of no samples
// (noSamples) has all three null.
func ParseEBUR128(stderr []byte) (Loudness, error) {
	at := bytes.LastIndex(stderr, []byte("Summary:"))
	if at < 0 {
		return Loudness{}, errors.New("ffmpeg wrote no EBU R128 summary")
	}
	if bytes.Contains(stderr, []byte(noSamples)) {
		return Loudness{}, nil
	}
	summary := strings.ReplaceAll(string(stderr[at:]), "\r\n", "\n")
	var l Loudness
	for _, f := range []struct {
		re   *regexp.Regexp
		to   **float64
		name string
	}{{integrated, &l.Integrated, "integrated loudness"}, {lra, &l.LRA, "loudness range"}, {truePeak, &l.TruePeak, "true peak"}} {
		m := f.re.FindStringSubmatch(summary)
		if m == nil {
			return Loudness{}, fmt.Errorf("the EBU R128 summary has no %s", f.name)
		}
		v, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			return Loudness{}, fmt.Errorf("the EBU R128 %s %q: %w", f.name, m[1], err)
		}
		if !math.IsInf(v, -1) {
			*f.to = &v
		}
	}
	if l.Integrated != nil && *l.Integrated <= silentGate {
		l.Integrated = nil
	}
	if l.Integrated == nil {
		l.LRA = nil
	}
	return l, nil
}
