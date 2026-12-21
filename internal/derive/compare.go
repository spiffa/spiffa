package derive

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/media"
)

// AudioCompareRecipe compares a range of a sound, the job's source, with
// another sound (AudioCompare, media.CompareAudio), which places a note on
// a sound on another version of it.
const AudioCompareRecipe = "audio-compare"

// AudioCompare is what audio-compare compares, its derived file's params:
// the range from Start to End seconds of the source, and the band from Low
// to High Hz when both are given, with the sound whose blob hash is Other.
type AudioCompare struct {
	Other string   `json:"other"`
	Start float64  `json:"start"`
	End   float64  `json:"end"`
	Low   *float64 `json:"low,omitempty"`
	High  *float64 `json:"high,omitempty"`
}

// audioCompareRecipe compares a range of a sound with another
// (AudioCompareRecipe), in the ffmpeg lane.
func audioCompareRecipe() Recipe {
	return Recipe{Name: AudioCompareRecipe, Rev: 1, Lane: FFmpegLane, Timeout: 2 * time.Minute, Run: audioCompare}
}

// audioCompare decodes the range of both sounds, with AudioSearch
// seconds more on each side, mono at pcmRate through the band's filter
// (decodeRange), and writes media.CompareAudio's answer as JSON. Another
// sound whose blob is gone, never stored or collected after its version
// was purged, fails for good.
func audioCompare(ctx context.Context, j Job) (Result, error) {
	var p AudioCompare
	if err := json.Unmarshal(j.Derivative.Params, &p); err != nil {
		return Result{}, fmt.Errorf("the comparison's params %s: %w", j.Derivative.Params, err)
	}
	if !files.ValidHash(p.Other) {
		return Result{}, fmt.Errorf("the comparison's params %s: give the other file's hash", j.Derivative.Params)
	}
	if err := (AudioShot{Start: p.Start, End: p.End, Low: p.Low, High: p.High}).check(); err != nil {
		return Result{}, fmt.Errorf("the comparison's params %s: %w", j.Derivative.Params, err)
	}
	other := j.Files.Path(p.Other)
	if _, err := os.Stat(other); err != nil {
		return Result{}, fmt.Errorf("the other file is gone: %s", p.Other[:8])
	}
	if err := ffmpegFound(j.Tools); err != nil {
		return Result{}, err
	}
	var low, high float64
	if p.Low != nil {
		low, high = *p.Low, *p.High
	}
	from := max(0, p.Start-media.AudioSearch)
	seconds := p.End + media.AudioSearch - from
	before, err := decodeRange(ctx, j, j.SourcePath, from, seconds, low, high)
	if err != nil {
		return Result{}, err
	}
	after, err := decodeRange(ctx, j, other, from, seconds, low, high)
	if err != nil {
		return Result{}, err
	}
	data, err := json.Marshal(media.CompareAudio(before, after, pcmRate, p.Start-from, p.End-from))
	if err != nil {
		return Result{}, err
	}
	return writeResult(j, "compare.json", data)
}

// decodeRange is seconds of the first sound stream of the file at path
// from from, mono at pcmRate, through the band's filter from low to high
// Hz (bandFilter), as far as the sound goes: never padded past its end,
// so a range far past it (seconds given as milliseconds) holds no
// gigabytes of silence. media.CompareAudio reads silence where it ends
// and cuts the range at the longer sound's end.
func decodeRange(ctx context.Context, j Job, path string, from, seconds, low, high float64) ([]float32, error) {
	chain := []string{"aformat=sample_fmts=flt:sample_rates=" + strconv.Itoa(pcmRate) + ":channel_layouts=mono"}
	if band := bandFilter(low, high); band != "" {
		chain = append(chain, band)
	}
	args := ffmpegArgs("error", "-ss", seconds3(from), "-t", seconds3(seconds), "-i", path, "-map", "0:a:0",
		"-af", strings.Join(chain, ","), "-f", "f32le", "-")
	out, err := Exec(ctx, j.ExecOptions(), j.Tools.FFmpeg, args...)
	if err != nil {
		return nil, err
	}
	samples := make([]float32, len(out)/4)
	for i := range samples {
		samples[i] = math.Float32frombits(binary.LittleEndian.Uint32(out[4*i:]))
	}
	return samples, nil
}

// bandFilter is the ffmpeg filter that keeps the band from low to high Hz:
// four cascaded 2-pole high-passes at low, then four 2-pole low-passes at
// high, 48 dB an octave on each side; "" without a band (0, 0).
func bandFilter(low, high float64) string {
	if low == 0 && high == 0 {
		return ""
	}
	var stages []string
	for _, f := range []string{"highpass=f=" + hz(low), "lowpass=f=" + hz(high)} {
		for range 4 {
			stages = append(stages, f+":p=2")
		}
	}
	return strings.Join(stages, ",")
}

// hz is a frequency as ffmpeg takes it.
func hz(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
