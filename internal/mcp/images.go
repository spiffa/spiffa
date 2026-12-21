package mcp

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // pictures attached as GIF are read, and answered as PNG
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // and as WebP

	"github.com/spiffa/spiffa/internal/api"
)

const (
	// maxSide is the longest side, in pixels, of a picture a tool answers
	// with: the most models take in without scaling it down themselves.
	maxSide = 1568
	// maxHeader is how much of a file is read for its picture's header,
	// before the rest: a header is a few bytes, or a few hundred KB with a
	// JPEG's metadata and colour profile before its frame.
	maxHeader = 1 << 20
	// maxDecoded is the most memory, in bytes, one picture may take
	// decoded: 16 megapixels at 4 bytes a pixel. A larger one is named with
	// its address, as a file that is no picture is.
	maxDecoded = 64 << 20
	// jpegQuality is the quality a scaled JPEG is written with.
	jpegQuality = 85
)

var (
	// errNotPicture is an attachment Go cannot show as a picture.
	errNotPicture = errors.New("not a picture")
	// errTooBig is a picture that would take more than maxDecoded bytes
	// decoded.
	errTooBig = errors.New("a picture too large to show")
)

// picture is an attachment that is a picture, as image content of at most
// maxSide pixels on its long side: a PNG stays a PNG and a JPEG a JPEG
// (quality 85); other pictures become PNGs. One that fits is sent as it
// is stored. A picture too large to decode is errTooBig, and any other file
// errNotPicture.
func (t *tools) picture(a api.Attachment) (mcp.Content, error) {
	if !strings.HasPrefix(a.MIME, "image/") {
		return nil, errNotPicture
	}
	f, err := t.svc.OpenBlob(a.Hash)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, mime, err := scaled(f)
	if err != nil {
		return nil, err
	}
	return &mcp.ImageContent{Data: data, MIMEType: mime}, nil
}

// scaled is the picture in file, with no side longer than maxSide, and its
// MIME type. It reads the picture's header first, from the first maxHeader
// bytes, and reads the rest only for a picture it can decode within
// maxDecoded bytes: errNotPicture or errTooBig otherwise.
func scaled(file io.ReadSeeker) ([]byte, string, error) {
	cfg, format, err := image.DecodeConfig(io.LimitReader(file, maxHeader))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 {
		return nil, "", errNotPicture
	}
	if decodedSize(cfg) > maxDecoded {
		return nil, "", errTooBig
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, "", err
	}
	long := max(cfg.Width, cfg.Height)
	if long <= maxSide && (format == "png" || format == "jpeg") {
		data, err := io.ReadAll(file)
		if err != nil {
			return nil, "", err
		}
		return data, "image/" + format, nil
	}
	src, _, err := image.Decode(file)
	if err != nil {
		return nil, "", errNotPicture
	}
	w, h := cfg.Width, cfg.Height
	if long > maxSide {
		// rounded, and never 0
		w, h = max(1, (w*maxSide+long/2)/long), max(1, (h*maxSide+long/2)/long)
	}
	dst := resized(src, w, h)
	var out bytes.Buffer
	if format == "jpeg" {
		err = jpeg.Encode(&out, dst, &jpeg.Options{Quality: jpegQuality})
	} else {
		format, err = "png", png.Encode(&out, dst)
	}
	if err != nil {
		return nil, "", fmt.Errorf("writing a scaled picture: %w", err)
	}
	return out.Bytes(), "image/" + format, nil
}

// resized is src scaled to w×h with the Catmull-Rom kernel, which is
// widened on a side it shrinks, as x/image's is. x/image's Kernel.Scale
// keeps 32 bytes for each destination column of every source row (200 MB
// for 4000×4000 to 1568×1568), and its Transform, which keeps none, reads
// every source pixel under a destination pixel's whole square: this goes
// across each source row once, converted to RGBA a row at a time, and keeps
// a row only while a destination row needs it, a few hundred KB.
func resized(src image.Image, w, h int) *image.RGBA {
	b := src.Bounds()
	xs, ys := spans(b.Dx(), w), spans(b.Dy(), h)
	window := 0
	for _, s := range ys {
		window = max(window, len(s.weights))
	}
	line := image.NewRGBA(image.Rect(0, 0, b.Dx(), 1))
	// across[i] is source row held[i] scaled across: w pixels of 4
	// channels, premultiplied as RGBA's are. Row r sits at r % window,
	// so the rows one destination row needs, which follow each other,
	// never share a place.
	across := make([][]float64, window)
	held := make([]int, window)
	for i := range across {
		across[i], held[i] = make([]float64, 4*w), -1
	}
	row := func(r int) []float64 {
		i := r % window
		if held[i] == r {
			return across[i]
		}
		draw.Draw(line, line.Bounds(), src, image.Pt(b.Min.X, b.Min.Y+r), draw.Src)
		out := across[i]
		for x, s := range xs {
			var c [4]float64
			for k, wt := range s.weights {
				p := line.Pix[4*(s.first+k) : 4*(s.first+k)+4]
				c[0] += wt * float64(p[0])
				c[1] += wt * float64(p[1])
				c[2] += wt * float64(p[2])
				c[3] += wt * float64(p[3])
			}
			copy(out[4*x:4*x+4], c[:])
		}
		held[i] = r
		return out
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	sum := make([]float64, 4*w)
	for y, s := range ys {
		clear(sum)
		for k, wt := range s.weights {
			for i, v := range row(s.first + k) {
				sum[i] += wt * v
			}
		}
		out := dst.Pix[y*dst.Stride : y*dst.Stride+4*w]
		for x := range w {
			// the kernel's negative lobes can overshoot: a channel stays
			// within 0-255, and a colour within its alpha
			a := min(max(sum[4*x+3], 0), 255)
			for c := range 3 {
				out[4*x+c] = uint8(min(max(sum[4*x+c], 0), a) + 0.5)
			}
			out[4*x+3] = uint8(a + 0.5)
		}
	}
	return dst
}

// span is the source pixels one destination pixel is made of: from first,
// with these weights, which add up to 1.
type span struct {
	first   int
	weights []float64
}

// spans are the spans of the m destination pixels made from n source
// pixels on one side, with the Catmull-Rom kernel (B = 0, C = ½) at pixel
// centres, widened by n/m when it shrinks.
func spans(n, m int) []span {
	scale := float64(n) / float64(m)
	reach, arg := 2.0, 1.0
	if scale > 1 {
		reach, arg = 2*scale, 1/scale
	}
	out := make([]span, m)
	for i := range out {
		centre := (float64(i) + 0.5) * scale
		first := max(0, int(math.Floor(centre-reach)))
		last := min(n, int(math.Ceil(centre+reach)))
		weights := make([]float64, last-first)
		var total float64
		for k := range weights {
			x := math.Abs((float64(first+k) + 0.5 - centre) * arg)
			switch {
			case x < 1:
				weights[k] = (1.5*x-2.5)*x*x + 1
			case x < 2:
				weights[k] = ((-0.5*x+2.5)*x-4)*x + 2
			}
			total += weights[k]
		}
		for k := range weights {
			weights[k] /= total
		}
		out[i] = span{first, weights}
	}
	return out
}

// decodedSize is about how many bytes a picture with header cfg takes
// decoded: 8 a pixel at 16 bits a channel, else at most 4. It is computed
// in 64 bits, so that no header can make it wrap around.
func decodedSize(cfg image.Config) int64 {
	perPixel := int64(4)
	if cfg.ColorModel == color.RGBA64Model || cfg.ColorModel == color.NRGBA64Model {
		perPixel = 8
	}
	return int64(cfg.Width) * int64(cfg.Height) * perPixel
}
