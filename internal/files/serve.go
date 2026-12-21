package files

import (
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ServeBlob answers a request for a blob with http.ServeContent, so Range
// and conditional requests work. A blob never changes, so its hash is its
// ETag and it may be cached for a year. name is the file name the answer
// carries, and its extension the Content-Type when Spiffa knows it; otherwise
// ServeContent decides. The answer is sandboxed: an SVG or HTML file opened
// from it runs no script. A blob that cannot be opened, as an unknown one
// (fs.ErrNotExist), is returned as an error before anything is written, so
// the caller answers it.
//
// gz, when given, is the blob's gzip twin (Gzip): a request that may get it
// (WantsGzip), for a name whose type Spiffa knows, gets the twin's bytes with
// Content-Encoding gzip and the ETag "<hash>.gz"; any other, or one whose
// twin is not stored, gets the blob.
func (f *Files) ServeBlob(w http.ResponseWriter, r *http.Request, hash, name, gz string) error {
	return f.serve(w, r, hash, name, gz, true)
}

// unsandboxed are the extensions of a profile build's files that go
// without the sandbox (ServeBuildFile): scripts, and the WebAssembly, JSON
// and styles they load.
var unsandboxed = []string{".js", ".mjs", ".wasm", ".json", ".css"}

// ServeBuildFile answers a request for a file of a profile's build, the
// blob hash named name in the build, as ServeBlob does, but a script, or
// what a script loads, goes without the sandbox: a Worker the build starts
// from its own files would otherwise run with an opaque origin, from which
// its fetches of the files beside it fail. That grants nothing the build
// does not have: its entry module runs with Spiffa's origin on the page, and
// a script opened as a page is text (nosniff). Any other file, a page or an
// SVG of the build, is sandboxed.
func (f *Files) ServeBuildFile(w http.ResponseWriter, r *http.Request, hash, name, gz string) error {
	return f.serve(w, r, hash, name, gz, !slices.Contains(unsandboxed, strings.ToLower(filepath.Ext(name))))
}

// serve is ServeBlob, sandboxed when sandbox is true.
func (f *Files) serve(w http.ResponseWriter, r *http.Request, hash, name, gz string, sandbox bool) error {
	file, err := f.Open(hash)
	if err != nil {
		return err
	}
	defer file.Close()

	h := w.Header()
	h.Set("ETag", `"`+hash+`"`)
	if gz != "" && WantsGzip(r) && MIMEFor(name) != "" {
		if twin, err := f.Open(gz); err == nil {
			defer twin.Close()
			file = twin
			h.Set("ETag", `"`+hash+`.gz"`)
			h.Set("Content-Encoding", "gzip")
			h.Set("Vary", "Accept-Encoding")
		}
	}
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	if sandbox {
		h.Add("Content-Security-Policy", "sandbox")
	}
	disposition := "inline"
	if name != "" {
		// RFC 5987: the name in UTF-8, percent-encoded.
		disposition += "; filename*=UTF-8''" + url.PathEscape(name)
	}
	h.Set("Content-Disposition", disposition)
	if t := MIMEFor(name); t != "" {
		h.Set("Content-Type", t)
	}
	http.ServeContent(w, r, name, time.Time{}, file)
	return nil
}
