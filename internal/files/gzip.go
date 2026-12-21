package files

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// gzipped are the extensions of the files Spiffa keeps a gzip twin of: the
// text a page or a profile loads. Never a GLB, whose Range and ETag stay
// exact.
var gzipped = []string{".json", ".js", ".mjs", ".css"}

// Gzipped tells whether Spiffa keeps a gzip twin of a file named name.
func Gzipped(name string) bool {
	return slices.Contains(gzipped, strings.ToLower(filepath.Ext(name)))
}

// Gzip stores the gzip of the blob hash at level 9 and returns it: the twin
// a text file goes as to a client that takes gzip (ServeBlob). The same
// bytes give the same twin, so it is stored once.
func (f *Files) Gzip(ctx context.Context, hash string) (Blob, error) {
	src, err := f.Open(hash)
	if err != nil {
		return Blob{}, err
	}
	defer src.Close()
	r, w := io.Pipe()
	compressed := make(chan struct{})
	go func() {
		defer close(compressed)
		z, _ := gzip.NewWriterLevel(w, gzip.BestCompression) // a level gzip has
		_, err := io.Copy(z, src)
		if err == nil {
			err = z.Close()
		}
		w.CloseWithError(err)
	}()
	b, err := f.ingest(ctx, r, "")
	// an ingest that stopped early leaves the compression nothing to write to
	r.CloseWithError(errors.New("the gzip twin is not being stored"))
	<-compressed
	return b, err
}

// AcceptsGzip tells whether an Accept-Encoding header takes gzip: named,
// with no q or a q above 0.
func AcceptsGzip(header string) bool {
	for part := range strings.SplitSeq(header, ",") {
		coding, params, _ := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			continue
		}
		q, weighted := strings.CutPrefix(strings.TrimSpace(params), "q=")
		if !weighted {
			return true
		}
		weight, err := strconv.ParseFloat(q, 64)
		return err == nil && weight > 0
	}
	return false
}

// WantsGzip tells whether a request for a blob may get its gzip twin: it
// takes gzip and asks for no range, as a range is of the blob's own bytes.
func WantsGzip(r *http.Request) bool {
	return AcceptsGzip(r.Header.Get("Accept-Encoding")) && r.Header.Get("Range") == ""
}
