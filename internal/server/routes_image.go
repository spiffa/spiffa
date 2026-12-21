package server

import (
	"net/http"

	"github.com/spiffa/spiffa/internal/service"
)

// imageCallerRoutes adds to mux, the routes of both listeners
// (callerRoutes), the 2D viewer's own: the entries of a picture's zoom
// tiles.
func (s *Server) imageCallerRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/tiles/{hash}/{entry...}", handle(s.tile))
}

// tile answers an entry of a picture's zoom tiles, which like a blob may be
// cached: it never changes.
func (s *Server) tile(w http.ResponseWriter, r *http.Request) error {
	return s.svc.ServeTile(w, r, r.PathValue("hash"), r.PathValue("entry"))
}

// imageAssetRoutes adds to mux, the routes under /api/assets/<slug>/-/
// (assetRoutes), the 2D viewer's own: a part of a picture of a version,
// cut from its master.
func (s *Server) imageAssetRoutes(mux *http.ServeMux) {
	mux.Handle("POST /versions/{n}/regions", handle(s.region))
}

// region answers a part of a picture of a version (service.Region), once
// cut or after its wait.
func (s *Server) region(w http.ResponseWriter, r *http.Request) error {
	n, err := versionOf(r)
	if err != nil {
		return err
	}
	var in service.RegionInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	region, err := s.svc.Region(r.Context(), whoOf(r), projectOf(r), r.PathValue("slug"), n, in)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, region)
	return nil
}
