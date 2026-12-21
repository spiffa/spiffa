package media

import (
	"encoding/binary"
	"math"
)

// Waveform buckets: peaksRate a second, but never more than maxPeaks in a
// file.
const (
	peaksRate = 200
	maxPeaks  = 120_000
)

// PeaksPerSecond is how many buckets a second a waveform of a file
// duration seconds long has: peaksRate, or fewer, so the file has at most
// maxPeaks; at least 1.
func PeaksPerSecond(duration float64) int {
	if duration*peaksRate <= maxPeaks {
		return peaksRate
	}
	return max(1, int(maxPeaks/duration))
}

// Peaks is the audio-peaks recipe's JSON, a waveform: spiffaPeaks is its
// format's version, 1; Rate its buckets a second; Channels how many
// channels it has, 0 for a file without sound; Duration the seconds of
// sound it read; and Data, per channel, each bucket's max and min, in
// turn, to 4 decimals.
type Peaks struct {
	SpiffaPeaks int         `json:"spiffaPeaks"`
	Rate        int         `json:"rate"`
	Channels    int         `json:"channels"`
	Duration    float64     `json:"duration"`
	Data        [][]float64 `json:"data"`
}

// Peaker reads interleaved f32le samples (io.Writer), as ffmpeg's -f
// f32le writes them, into a waveform's buckets (Peaks).
type Peaker struct {
	channels, sampleRate, perSecond int
	frames                          int64       // the frames read
	bucket                          int64       // the bucket being filled, -1 before the first
	data                            [][]float64 // per channel, max and min of each bucket
	part                            []byte      // a frame's bytes split across writes
}

// NewPeaker is a Peaker of channels channels at sampleRate frames a
// second, perSecond buckets a second.
func NewPeaker(channels, sampleRate, perSecond int) *Peaker {
	return &Peaker{channels: channels, sampleRate: sampleRate, perSecond: perSecond, bucket: -1, data: make([][]float64, channels)}
}

// Write reads the frames in b, keeping a frame split across writes for
// the next.
func (p *Peaker) Write(b []byte) (int, error) {
	n := len(b)
	if p.channels == 0 {
		return n, nil
	}
	frameSize := 4 * p.channels
	if len(p.part) > 0 {
		take := min(frameSize-len(p.part), len(b))
		p.part = append(p.part, b[:take]...)
		b = b[take:]
		if len(p.part) < frameSize {
			return n, nil
		}
		p.frame(p.part)
		p.part = p.part[:0]
	}
	for len(b) >= frameSize {
		p.frame(b[:frameSize])
		b = b[frameSize:]
	}
	p.part = append(p.part, b...)
	return n, nil
}

// frame adds a frame, one sample of each channel, to its bucket.
func (p *Peaker) frame(b []byte) {
	bucket := p.frames * int64(p.perSecond) / int64(p.sampleRate)
	p.frames++
	fresh := bucket != p.bucket
	p.bucket = bucket
	for c := range p.channels {
		v := float64(math.Float32frombits(binary.LittleEndian.Uint32(b[4*c:])))
		if fresh {
			p.data[c] = append(p.data[c], v, v)
			continue
		}
		last := p.data[c][len(p.data[c])-2:]
		last[0], last[1] = max(last[0], v), min(last[1], v)
	}
}

// Peaks is the waveform of what was written.
func (p *Peaker) Peaks() Peaks {
	data := make([][]float64, p.channels)
	for c, values := range p.data {
		data[c] = make([]float64, len(values))
		for i, v := range values {
			data[c][i] = math.Round(v*1e4) / 1e4
		}
	}
	var duration float64
	if p.sampleRate > 0 {
		duration = float64(p.frames) / float64(p.sampleRate)
	}
	return Peaks{SpiffaPeaks: 1, Rate: p.perSecond, Channels: p.channels, Duration: duration, Data: data}
}
