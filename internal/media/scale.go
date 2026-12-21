package media

import (
	"image"
	"math"
)

// The frequency scale of Spiffa's spectrograms is pure log: a
// scale h rows high from low Hz at its bottom edge to high Hz at its top
// edge puts hz at y = h·(1 − ln(hz/low)/ln(high/low)) from the top, so a
// note's band in Hz lands on the same rows in every picture. The page's
// scale reads the same table (testdata/hzscale.json).

// HzToY is where hz lies on a scale h rows high from low to high Hz, in
// rows from the top edge.
func HzToY(hz float64, h int, low, high float64) float64 {
	return float64(h) * (1 - math.Log(hz/low)/math.Log(high/low))
}

// YToHz is the frequency y rows from the top edge of a scale h rows high
// from low to high Hz (HzToY's inverse).
func YToHz(y float64, h int, low, high float64) float64 {
	return low * math.Exp((1-y/float64(h))*math.Log(high/low))
}

// RemapLog redraws src, a spectrogram on a linear frequency axis as
// ffmpeg's showspectrumpic draws one, its bottom row 0 Hz and each row up
// nyquist/rows Hz more, on the log scale of HzToY, h rows high from low to
// high Hz, as wide as src. Where an output row spans more than one row of
// src it takes their brightest, so a tone never falls between rows; where
// it spans less, it interpolates between the two nearest.
func RemapLog(src *image.Gray, nyquist float64, h int, low, high float64) *image.Gray {
	b := src.Bounds()
	w, srcH := b.Dx(), b.Dy()
	out := image.NewGray(image.Rect(0, 0, w, h))
	// srcY is where hz lies in src, in rows from its top edge: row r's
	// centre, r + 0.5, is (rows − 1 − r)·nyquist/rows Hz
	srcY := func(hz float64) float64 { return float64(srcH)*(1-hz/nyquist) - 0.5 }
	for y := range h {
		top, bottom := srcY(YToHz(float64(y), h, low, high)), srcY(YToHz(float64(y+1), h, low, high))
		first, last := int(math.Ceil(top-0.5)), int(math.Floor(bottom-0.5))
		for x := range w {
			var v float64
			if last-first >= 1 {
				for r := max(first, 0); r <= min(last, srcH-1); r++ {
					v = max(v, float64(src.GrayAt(b.Min.X+x, b.Min.Y+r).Y))
				}
			} else {
				// the centre of the row, between the centres of two rows of src
				at := (top+bottom)/2 - 0.5
				r0 := min(max(int(math.Floor(at)), 0), srcH-1)
				r1 := min(r0+1, srcH-1)
				f := min(max(at-float64(r0), 0), 1)
				v = (1-f)*float64(src.GrayAt(b.Min.X+x, b.Min.Y+r0).Y) + f*float64(src.GrayAt(b.Min.X+x, b.Min.Y+r1).Y)
			}
			out.Pix[y*out.Stride+x] = uint8(math.Round(v))
		}
	}
	return out
}
