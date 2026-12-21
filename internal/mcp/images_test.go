package mcp

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"runtime"
	"strings"
	"testing"
)

// A picture keeps its format, PNG or JPEG, and fits in maxSide on its long
// side; a small one is sent as it is; others become PNGs; a file that is no
// picture, or claims too many pixels, is not shown.
func TestPicturesAreScaledInTheirFormat(t *testing.T) {
	encode := func(w, h int, write func(*bytes.Buffer, image.Image) error) []byte {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		img.Set(0, 0, color.RGBA{G: 255, A: 255})
		var buf bytes.Buffer
		if err := write(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	pngOf := func(b *bytes.Buffer, img image.Image) error { return png.Encode(b, img) }
	jpegOf := func(b *bytes.Buffer, img image.Image) error { return jpeg.Encode(b, img, nil) }
	gifOf := func(b *bytes.Buffer, img image.Image) error { return gif.Encode(b, img, nil) }

	small := encode(400, 300, pngOf)
	for name, c := range map[string]struct {
		data       []byte
		mime       string
		w, h       int
		sameAsSent bool
	}{
		"a wide JPEG":   {encode(2000, 600, jpegOf), "image/jpeg", 1568, 470, false},
		"a tall PNG":    {encode(500, 3136, pngOf), "image/png", 250, 1568, false},
		"a small PNG":   {small, "image/png", 400, 300, true},
		"a GIF":         {encode(100, 50, gifOf), "image/png", 100, 50, false},
		"a narrow line": {encode(4000, 1, pngOf), "image/png", 1568, 1, false},
	} {
		data, mime, err := scaled(bytes.NewReader(c.data))
		if err != nil || mime != c.mime {
			t.Errorf("%s: %s, %v; want %s", name, mime, err, c.mime)
			continue
		}
		if c.sameAsSent && !bytes.Equal(data, c.data) {
			t.Errorf("%s was written again", name)
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || "image/"+format != mime || cfg.Width != c.w || cfg.Height != c.h {
			t.Errorf("%s: %s %d×%d, %v; want %s %d×%d", name, format, cfg.Width, cfg.Height, err, c.mime, c.w, c.h)
		}
	}

	if _, _, err := scaled(strings.NewReader("see the hat")); !errors.Is(err, errNotPicture) {
		t.Errorf("text: %v, want errNotPicture", err)
	}
}

// counted is a file that counts the bytes read from it.
type counted struct {
	*bytes.Reader
	n int
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.n += n
	return n, err
}

// A picture's header is read first, from at most its first maxHeader
// bytes, and a file that is no picture, or a picture that would take more
// than maxDecoded bytes decoded (16 megapixels at 4 bytes a pixel, half
// that at 16 bits a channel), is refused before the rest is read.
func TestPicturesAreCheckedBeforeTheyAreRead(t *testing.T) {
	tail := make([]byte, 8<<20) // what must not be read
	for name, c := range map[string]struct {
		header []byte
		want   error
	}{
		"text that claims to be a PNG": {[]byte("see the hat"), errNotPicture},
		"a 20-megapixel PNG":           {PNGClaiming(5000, 4000, 8, 6), errTooBig},
		"a 16-bit 9-megapixel PNG":     {PNGClaiming(3000, 3000, 16, 6), errTooBig},
		"a 10000×10000 PNG":            {PNGClaiming(10000, 10000, 8, 2), errTooBig},
	} {
		file := &counted{Reader: bytes.NewReader(append(c.header, tail...))}
		if _, _, err := scaled(file); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		if file.n > maxHeader {
			t.Errorf("%s: %d bytes read, want at most the header's %d", name, file.n, maxHeader)
		}
	}
	// up to the limit a picture's header passes: what follows it is read
	// (and here fails, as it holds no pixels)
	for name, header := range map[string][]byte{
		"a 16-megapixel PNG":         PNGClaiming(4096, 4096, 8, 6),
		"a 16-bit 8-megapixel PNG":   PNGClaiming(4096, 2048, 16, 6),
		"a 16-bit grey 16 megapixel": PNGClaiming(4096, 4096, 16, 0),
	} {
		if _, _, err := scaled(bytes.NewReader(header)); !errors.Is(err, errNotPicture) {
			t.Errorf("%s: %v, want errNotPicture for its missing pixels", name, err)
		}
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(PNGClaiming(10000, 20, 16, 6))); err != nil || cfg.Width != 10000 || cfg.Height != 20 {
		t.Fatalf("a forged PNG header: %+v, %v", cfg, err)
	}
}

// Scaling a 16-megapixel picture down to maxSide takes no more than about
// 64 MB beside the decoded picture itself (TotalAlloc, which bounds the
// peak): no buffer of every source row, which x/image's Kernel.Scale makes
// at 32 bytes for each of dw×sh, 200 MB here. The scaled size is exact,
// and a picture of one colour stays that colour, edges included.
func TestScalingABigPictureTakesBoundedMemory(t *testing.T) {
	const side = 4000
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	for y := range side {
		for x := range side {
			img.SetRGBA(x, y, color.RGBA{R: 200, G: 80, B: 40, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	img = nil
	file := bytes.NewReader(buf.Bytes())

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	data, mime, err := scaled(file)
	runtime.ReadMemStats(&after)
	if err != nil || mime != "image/png" {
		t.Fatalf("%s, %v", mime, err)
	}
	decoded := int64(side * side * 4)
	extra := int64(after.TotalAlloc-before.TotalAlloc) - decoded
	if extra > 64<<20 {
		t.Errorf("scaling a %d×%d picture allocated %d MB beside its %d MB decoded, want at most 64 MB", side, side, extra>>20, decoded>>20)
	}
	t.Logf("%d MB allocated beside the %d MB decoded", extra>>20, decoded>>20)

	out, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if b := out.Bounds(); b.Dx() != maxSide || b.Dy() != maxSide {
		t.Errorf("scaled to %v, want %d×%d", b, maxSide, maxSide)
	}
	for _, p := range []image.Point{{0, 0}, {maxSide / 2, maxSide / 3}, {maxSide - 1, maxSide - 1}} {
		r, g, b, _ := out.At(p.X, p.Y).RGBA()
		if r>>8 != 200 || g>>8 != 80 || b>>8 != 40 {
			t.Errorf("the pixel at %v is %d,%d,%d, want 200,80,40", p, r>>8, g>>8, b>>8)
		}
	}
}
