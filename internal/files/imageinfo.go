package files

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	_ "image/gif"  // DecodeConfig reads GIF
	_ "image/jpeg" // and JPEG
	_ "image/png"  // and PNG
	"io"
	"os"

	_ "golang.org/x/image/tiff" // and TIFF
	_ "golang.org/x/image/webp" // and WebP
)

// pictureTypes are the MIME types of the picture formats ImageInfo reads,
// by the name image.DecodeConfig gives the format.
var pictureTypes = map[string]string{
	"png":  "image/png",
	"jpeg": "image/jpeg",
	"gif":  "image/gif",
	"webp": "image/webp",
	"tiff": "image/tiff",
}

// Picture is what a file's bytes are as a picture: its MIME type, its
// size in pixels upright, W × H, as it is shown, and its EXIF orientation
// (1 to 8; 1 for none), which says how the stored pixels turn to show
// upright. Spiffa's frame is the upright one: its sizes, its notes' spots
// and its derived files' pixels are all of the picture turned as its
// orientation says (derive/tool.mjs), as its thumbnail always was.
type Picture struct {
	MIME        string
	W, H        int
	Orientation int
}

// ImageInfo is what the picture at path is (Picture), as its bytes say,
// whatever its name: a JPEG named .png is image/jpeg. Only its header and,
// for a PNG or a WebP, the heads of its chunks are read. Its orientation
// is the EXIF one of a JPEG (APP1), a PNG (eXIf), a WebP (EXIF) or a
// TIFF, as sharp reads it; one of 5 to 8 turns a quarter, so the stored
// width is the upright height. A file that is no PNG, JPEG, GIF, WebP or
// TIFF, or whose header cannot be read, is an error.
func ImageInfo(path string) (Picture, error) {
	f, err := os.Open(path)
	if err != nil {
		return Picture{}, err
	}
	defer f.Close()
	cfg, format, err := image.DecodeConfig(bufio.NewReader(f))
	if err != nil {
		return Picture{}, fmt.Errorf("reading %s as a picture: %w", path, err)
	}
	mime, ok := pictureTypes[format]
	if !ok {
		return Picture{}, fmt.Errorf("reading %s as a picture: %s is not a format Spiffa reads", path, format)
	}
	p := Picture{MIME: mime, W: cfg.Width, H: cfg.Height, Orientation: 1}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return Picture{}, fmt.Errorf("reading %s as a picture: %w", path, err)
	}
	if o := orientationOf(f, format); o >= 1 && o <= 8 {
		p.Orientation = o
	}
	if p.Orientation >= 5 {
		p.W, p.H = p.H, p.W
	}
	return p, nil
}

// UprightPoint is where the point (x, y) of a picture as stored, 0–1 from
// its top left, shows once the picture is turned upright as its EXIF
// orientation says (1: as stored; 2 mirrored; 3 turned a half; 4 flipped;
// 5 mirrored across its main diagonal; 6 turned a quarter clockwise; 7
// mirrored across its other diagonal; 8 turned a quarter anticlockwise).
func UprightPoint(orientation int, x, y float64) (float64, float64) {
	switch orientation {
	case 2:
		return 1 - x, y
	case 3:
		return 1 - x, 1 - y
	case 4:
		return x, 1 - y
	case 5:
		return y, x
	case 6:
		return 1 - y, x
	case 7:
		return 1 - y, 1 - x
	case 8:
		return y, 1 - x
	}
	return x, y
}

// headLimit is the most of a JPEG's head orientationOf reads before it
// gives up (its EXIF comes before its pixels), and the largest EXIF chunk
// of a PNG or a WebP it reads.
const headLimit = 1 << 20

// orientationOf is the EXIF orientation of the picture f holds, of the
// format image.DecodeConfig named; 0 when it has none or it cannot be read.
func orientationOf(f *os.File, format string) int {
	switch format {
	case "jpeg":
		return jpegOrientation(bufio.NewReader(io.LimitReader(f, headLimit)))
	case "png":
		return pngOrientation(f)
	case "webp":
		return webpOrientation(f)
	case "tiff":
		return tiffOrientation(f)
	}
	return 0
}

// jpegOrientation reads a JPEG's markers up to its first scan for an APP1
// segment of EXIF.
func jpegOrientation(r *bufio.Reader) int {
	var soi [2]byte
	if _, err := io.ReadFull(r, soi[:]); err != nil || soi != [2]byte{0xff, 0xd8} {
		return 0
	}
	for {
		b, err := r.ReadByte()
		if err != nil || b != 0xff {
			return 0
		}
		marker, err := r.ReadByte()
		for err == nil && marker == 0xff { // fill bytes
			marker, err = r.ReadByte()
		}
		if err != nil || marker == 0xda || marker == 0xd9 { // a scan or the end: no EXIF before it
			return 0
		}
		if marker == 0x01 || (marker >= 0xd0 && marker <= 0xd7) { // no length
			continue
		}
		var size [2]byte
		if _, err := io.ReadFull(r, size[:]); err != nil {
			return 0
		}
		n := int(binary.BigEndian.Uint16(size[:])) - 2
		if n < 0 {
			return 0
		}
		seg := make([]byte, n)
		if _, err := io.ReadFull(r, seg); err != nil {
			return 0
		}
		if marker == 0xe1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return tiffOrientation(bytes.NewReader(seg[6:]))
		}
	}
}

// pngOrientation reads a PNG's chunk heads for its eXIf chunk, before its
// pixels or after them, skipping each chunk's data, up to the image's end.
func pngOrientation(r io.ReadSeeker) int {
	if _, err := r.Seek(8, io.SeekStart); err != nil {
		return 0
	}
	for { // each turn moves on by at least a chunk's head, until the end
		var head [8]byte
		if _, err := io.ReadFull(r, head[:]); err != nil {
			return 0
		}
		n, kind := int64(binary.BigEndian.Uint32(head[:4])), string(head[4:])
		switch kind {
		case "eXIf":
			if n > headLimit {
				return 0
			}
			data := make([]byte, n)
			if _, err := io.ReadFull(r, data); err != nil {
				return 0
			}
			return tiffOrientation(bytes.NewReader(bytes.TrimPrefix(data, []byte("Exif\x00\x00"))))
		case "IEND":
			return 0
		}
		if _, err := r.Seek(n+4, io.SeekCurrent); err != nil { // the data and its CRC
			return 0
		}
	}
}

// webpOrientation reads a WebP's RIFF chunk heads for its EXIF chunk.
func webpOrientation(r io.ReadSeeker) int {
	var riff [12]byte
	if _, err := io.ReadFull(r, riff[:]); err != nil || string(riff[:4]) != "RIFF" || string(riff[8:]) != "WEBP" {
		return 0
	}
	for { // each turn moves on by at least a chunk's head, until the end
		var head [8]byte
		if _, err := io.ReadFull(r, head[:]); err != nil {
			return 0
		}
		n, kind := int64(binary.LittleEndian.Uint32(head[4:])), string(head[:4])
		if kind == "EXIF" {
			if n > headLimit {
				return 0
			}
			data := make([]byte, n)
			if _, err := io.ReadFull(r, data); err != nil {
				return 0
			}
			return tiffOrientation(bytes.NewReader(bytes.TrimPrefix(data, []byte("Exif\x00\x00"))))
		}
		if _, err := r.Seek(n+n%2, io.SeekCurrent); err != nil { // chunks are padded to even sizes
			return 0
		}
	}
}

// tiffOrientation is the Orientation tag (274) of the first IFD of the
// TIFF data r holds, as EXIF and a TIFF file hold it; 0 when it has none.
// The IFD may be anywhere in r, as a TIFF file's often follows its pixels.
func tiffOrientation(r io.ReaderAt) int {
	var head [8]byte
	if _, err := r.ReadAt(head[:], 0); err != nil {
		return 0
	}
	var order binary.ByteOrder
	switch string(head[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 0
	}
	if order.Uint16(head[2:]) != 42 {
		return 0
	}
	at := int64(order.Uint32(head[4:]))
	var count [2]byte
	if at < 8 {
		return 0
	}
	if _, err := r.ReadAt(count[:], at); err != nil {
		return 0
	}
	n := int(order.Uint16(count[:]))
	entries := make([]byte, 12*n)
	if _, err := r.ReadAt(entries, at+2); err != nil {
		return 0
	}
	for e := 0; e+12 <= len(entries); e += 12 {
		if order.Uint16(entries[e:]) == 274 && order.Uint16(entries[e+2:]) == 3 { // Orientation, a SHORT
			return int(order.Uint16(entries[e+8:]))
		}
	}
	return 0
}

// IsPictureType tells whether ImageInfo reads pictures of the MIME type
// mime: PNG, JPEG, GIF, WebP and TIFF.
func IsPictureType(mime string) bool {
	for _, t := range pictureTypes {
		if t == mime {
			return true
		}
	}
	return false
}
