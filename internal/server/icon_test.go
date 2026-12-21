package server

import (
	"bytes"
	"image/png"
	"testing"
)

func TestIconFiles(t *testing.T) {
	for _, icon := range icons {
		img, err := png.Decode(bytes.NewReader(iconPNG(icon.path)))
		if err != nil {
			t.Fatalf("%s: %v", icon.path, err)
		}
		if b := img.Bounds(); b.Dx() != icon.size || b.Dy() != icon.size {
			t.Errorf("%s: %v, want %d px", icon.path, b, icon.size)
		}
	}
}
