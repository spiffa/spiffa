package server

import (
	"compress/gzip"
	"net/http"
	"strings"

	"github.com/spiffa/spiffa/internal/files"
)

// compress answers the API's JSON gzip-compressed to a client that accepts
// it, as a diff is text that shrinks several times on its way to a
// remote device. Blobs and the files of profile builds go as their routes serve
// them, with their ranges (a JSON, JS or CSS file as its stored gzip twin);
// a socket is not an answer to compress; the page's JS and CSS go gzipped
// from copies made once (sendPageFile), its other files as they are.
func compress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead || r.URL.Path == "/api/ws" || stored(r.URL.Path) || !files.AcceptsGzip(r.Header.Get("Accept-Encoding")) {
			next.ServeHTTP(w, r)
			return
		}
		g := &gzipWriter{ResponseWriter: w}
		defer g.close()
		next.ServeHTTP(g, r)
	})
}

// stored tells whether a path is of a file served as it is stored: a blob,
// or a file of a profile's build (/api/profiles/<id>/builds/<b>/files/…).
func stored(path string) bool {
	if strings.HasPrefix(path, "/api/blobs/") {
		return true
	}
	rest, ok := strings.CutPrefix(path, "/api/profiles/")
	parts := strings.SplitN(rest, "/", 5)
	return ok && len(parts) == 5 && parts[1] == "builds" && parts[3] == "files"
}

// gzipWriter compresses an answer whose type is JSON; it decides when the
// header is written.
type gzipWriter struct {
	http.ResponseWriter
	decided bool
	gz      *gzip.Writer
}

func (g *gzipWriter) WriteHeader(status int) {
	if !g.decided {
		g.decided = true
		h := g.Header()
		if strings.HasPrefix(h.Get("Content-Type"), "application/json") && h.Get("Content-Encoding") == "" &&
			status != http.StatusNoContent && status != http.StatusNotModified {
			h.Set("Content-Encoding", "gzip")
			h.Add("Vary", "Accept-Encoding")
			h.Del("Content-Length")
			g.gz = gzip.NewWriter(g.ResponseWriter)
		}
	}
	g.ResponseWriter.WriteHeader(status)
}

func (g *gzipWriter) Write(p []byte) (int, error) {
	if !g.decided {
		g.WriteHeader(http.StatusOK)
	}
	if g.gz != nil {
		return g.gz.Write(p)
	}
	return g.ResponseWriter.Write(p)
}

// close ends the compressed answer.
func (g *gzipWriter) close() {
	if g.gz != nil {
		_ = g.gz.Close() // a client that went away has nothing to read
	}
}

// Unwrap lets http.ResponseController reach the connection's writer.
func (g *gzipWriter) Unwrap() http.ResponseWriter {
	return g.ResponseWriter
}
