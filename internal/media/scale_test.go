package media

import (
	"encoding/json"
	"image"
	"image/color"
	"math"
	"os"
	"testing"
)

func TestHzScaleTable(t *testing.T) {
	data, err := os.ReadFile("testdata/hzscale.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		H    int     `json:"h"`
		Low  float64 `json:"low"`
		High float64 `json:"high"`
		Hz   float64 `json:"hz"`
		Y    float64 `json:"y"`
	}
	if err := json.Unmarshal(data, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		t.Fatal("hzscale.json has no rows")
	}
	for _, r := range rows {
		if y := HzToY(r.Hz, r.H, r.Low, r.High); math.Abs(y-r.Y) > 1e-5 {
			t.Errorf("HzToY(%g, %d, %g, %g) = %g, want %g", r.Hz, r.H, r.Low, r.High, y, r.Y)
		}
		if hz := YToHz(r.Y, r.H, r.Low, r.High); math.Abs(hz-r.Hz) > 1e-6*r.Hz {
			t.Errorf("YToHz(%g, %d, %g, %g) = %g, want %g", r.Y, r.H, r.Low, r.High, hz, r.Hz)
		}
	}
}

// A linear spectrogram's bright row, remapped to the log scale, lands on
// HzToY's row for its frequency.
func TestSpectrogramRemapLog(t *testing.T) {
	const nyquist = 24000.0
	// the rows of 105.47, 996.09 and 9996.09 Hz: row r is
	// (2047 − r)·nyquist/2048 Hz
	for _, bin := range []int{9, 85, 853} {
		hz := float64(bin) * nyquist / 2048
		src := image.NewGray(image.Rect(0, 0, 4, 2048))
		row := 2047 - bin
		for x := range 4 {
			src.SetGray(x, row, color.Gray{Y: 255})
		}
		out := RemapLog(src, nyquist, 256, 20, 20000)
		if b := out.Bounds(); b.Dx() != 4 || b.Dy() != 256 {
			t.Fatalf("RemapLog's size = %v, want 4 × 256", b)
		}
		brightest, at := uint8(0), -1
		for y := range 256 {
			if v := out.GrayAt(1, y).Y; v > brightest {
				brightest, at = v, y
			}
		}
		if want := HzToY(hz, 256, 20, 20000); brightest == 0 || math.Abs(float64(at)+0.5-want) > 1 {
			t.Errorf("%g Hz: brightest row %d (%d), want near %.1f", hz, at, brightest, want)
		}
	}
}
