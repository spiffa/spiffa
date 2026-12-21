package media

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"
)

// f32le is samples as f32le bytes.
func f32le(samples ...float32) []byte {
	out := make([]byte, 0, 4*len(samples))
	for _, s := range samples {
		out = binary.LittleEndian.AppendUint32(out, math.Float32bits(s))
	}
	return out
}

// Peaks are each bucket's max and min, per channel, however the bytes are
// split across writes; a last bucket only partly filled counts.
func TestPeaksOfSplitFrames(t *testing.T) {
	// 2 channels at 8 samples a second, 4 buckets a second: 2 frames a
	// bucket, 5 frames
	p := NewPeaker(2, 8, 4)
	data := f32le(0.5, -0.1, -0.25, 0.2, 0.123456, 0, 0.3, -0.9, 1, 1)
	for _, cut := range [][2]int{{0, 3}, {3, 9}, {9, 30}, {30, len(data)}} {
		if n, err := p.Write(data[cut[0]:cut[1]]); err != nil || n != cut[1]-cut[0] {
			t.Fatalf("Write = %d, %v", n, err)
		}
	}
	got, err := json.Marshal(p.Peaks())
	if err != nil {
		t.Fatal(err)
	}
	want := `{"spiffaPeaks":1,"rate":4,"channels":2,"duration":0.625,"data":[[0.5,-0.25,0.3,0.1235,1,1],[0.2,-0.1,0,-0.9,1,1]]}`
	if string(got) != want {
		t.Errorf("Peaks = %s,\nwant %s", got, want)
	}
	if none, _ := json.Marshal(NewPeaker(0, 48000, 200).Peaks()); string(none) != `{"spiffaPeaks":1,"rate":200,"channels":0,"duration":0,"data":[]}` {
		t.Errorf("Peaks without sound = %s", none)
	}
}

// 200 buckets a second, but never over 120,000 in a file.
func TestPeaksPerSecond(t *testing.T) {
	for _, c := range []struct {
		duration float64
		want     int
	}{{4, 200}, {600, 200}, {601, 199}, {3600, 33}, {1e7, 1}, {0, 200}} {
		if got := PeaksPerSecond(c.duration); got != c.want {
			t.Errorf("PeaksPerSecond(%g) = %d, want %d", c.duration, got, c.want)
		}
	}
}
