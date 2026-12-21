package files_test

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/files"
)

func TestMain(m *testing.M) {
	os.Exit(derivetest.Run(m))
}

// A picture's type and size come from its bytes, not its name: a JPEG
// named .png is a JPEG, a 16-bit PNG has its size, and a file that is no
// picture is an error.
func TestImageInfoSniffs(t *testing.T) {
	fixtures := derivetest.Fixtures(t)
	text := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(text, []byte("not a picture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path string
		mime string
		w, h int
	}{
		{filepath.Join(fixtures, "mislabelled.png"), "image/jpeg", 848, 1264},
		{filepath.Join(fixtures, "deep.png"), "image/png", 512, 512},
		{filepath.Join(fixtures, "concept_front.png"), "image/png", 512, 1024},
	} {
		p, err := files.ImageInfo(c.path)
		if err != nil || p != (files.Picture{MIME: c.mime, W: c.w, H: c.h, Orientation: 1}) {
			t.Errorf("ImageInfo(%s) = %+v, %v; want %q, %d × %d, orientation 1", filepath.Base(c.path), p, err, c.mime, c.w, c.h)
		}
	}
	if p, err := files.ImageInfo(text); err == nil {
		t.Errorf("ImageInfo(notes.txt) = %+v; want an error", p)
	}
	if _, err := files.ImageInfo(filepath.Join(t.TempDir(), "gone.png")); err == nil {
		t.Error("ImageInfo of no file: no error")
	}
}

// A picture with an EXIF orientation has its upright size, as it is shown
// (the stored one turned as the orientation says), and its orientation:
// phone photos stored 300 × 200 and turned a quarter (6 and 8) are 200 ×
// 300, in a JPEG, a PNG (eXIf), a WebP and a TIFF alike.
func TestImageInfoTurnsUpright(t *testing.T) {
	fixtures := derivetest.Fixtures(t)
	for _, c := range []struct {
		name, mime  string
		orientation int
	}{
		{"turned-6.jpg", "image/jpeg", 6},
		{"turned-8.jpg", "image/jpeg", 8},
		{"turned-6.png", "image/png", 6},
		{"turned-6.webp", "image/webp", 6},
		{"turned-6.tiff", "image/tiff", 6},
	} {
		p, err := files.ImageInfo(filepath.Join(fixtures, c.name))
		if want := (files.Picture{MIME: c.mime, W: 200, H: 300, Orientation: c.orientation}); err != nil || p != want {
			t.Errorf("ImageInfo(%s) = %+v, %v; want %+v", c.name, p, err, want)
		}
	}
}

// Each orientation turns a point of the stored picture (0–1, from its top
// left) to where it shows upright, as sharp turns the pixels: the stored
// top left corner of turned-6.jpg shows top right, of turned-8.jpg bottom
// left.
func TestUprightPoint(t *testing.T) {
	for _, c := range []struct {
		orientation int
		want        [2]float64
	}{
		{1, [2]float64{0.1, 0.2}},
		{2, [2]float64{0.9, 0.2}},
		{3, [2]float64{0.9, 0.8}},
		{4, [2]float64{0.1, 0.8}},
		{5, [2]float64{0.2, 0.1}},
		{6, [2]float64{0.8, 0.1}},
		{7, [2]float64{0.8, 0.9}},
		{8, [2]float64{0.2, 0.9}},
	} {
		x, y := files.UprightPoint(c.orientation, 0.1, 0.2)
		if math.Abs(x-c.want[0]) > 1e-12 || math.Abs(y-c.want[1]) > 1e-12 {
			t.Errorf("orientation %d turns (0.1, 0.2) to (%g, %g), want %v", c.orientation, x, y, c.want)
		}
	}
}

// The extensions Spiffa names pictures and texts by.
func TestMIMEForMoreNames(t *testing.T) {
	for name, want := range map[string]string{"a.jpeg": "image/jpeg", "b.JPEG": "image/jpeg", "c.tif": "image/tiff", "d.tiff": "image/tiff",
		"e.markdown": "text/markdown"} {
		if got := files.MIMEFor(name); got != want {
			t.Errorf("MIMEFor(%s) = %q, want %q", name, got, want)
		}
	}
}
