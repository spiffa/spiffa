package server

import (
	"net/http"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/service"
)

// textAssetRoutes adds to mux, the routes under /api/assets/<slug>/-/
// (assetRoutes), the text viewer's own.
func (s *Server) textAssetRoutes(mux *http.ServeMux) {
	mux.Handle("GET /versions/{n}/text", handle(s.text))
	mux.Handle("GET /versions/{n}/items/{item}/file", handle(s.itemFile))
}

// text answers the source of a text file of a version, ?role= ("" for
// any) and ?name= (sendText).
func (s *Server) text(w http.ResponseWriter, r *http.Request) error {
	n, err := versionOf(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	return s.sendText(w, r, n, service.TextSel{Role: q.Get("role"), Name: q.Get("name")})
}

// itemFile answers the source of a file of an item of a code review's
// version, ?path= and ?side= (new: at the item's head; old: where it left
// its base), as the text route does (sendText).
func (s *Server) itemFile(w http.ResponseWriter, r *http.Request) error {
	n, err := versionOf(r)
	if err != nil {
		return err
	}
	item, err := number("item", r.PathValue("item"), 0)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	return s.sendText(w, r, n, service.TextSel{Item: int(item), Path: q.Get("path"), Side: q.Get("side")})
}

// sendText answers the text file sel names in version n, as plain text, or
// markdown as text/markdown. Its key names its bytes for good
// (service.TextFile), so it is its ETag and the browser keeps it.
func (s *Server) sendText(w http.ResponseWriter, r *http.Request, n int, sel service.TextSel) error {
	f, err := s.svc.Text(r.Context(), projectOf(r), r.PathValue("slug"), n, sel)
	if err != nil {
		return err
	}
	h := w.Header()
	h.Set("Content-Type", f.MIME+"; charset=utf-8")
	h.Set("ETag", `"`+f.Key+`"`)
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, "", time.Time{}, strings.NewReader(f.Source))
	return nil
}
