package server

import (
	"net/http"
	"strconv"
)

// mediaCallerRoutes adds to mux, the routes of both listeners
// (callerRoutes), the video and sound viewers' own: a tile of a sound's
// spectrogram.
func (s *Server) mediaCallerRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/media/{hash}/spectrogram", handle(s.spectrogram))
}

// spectrogram answers tile ?tile= of ?s= seconds of the spectrogram of a
// version's video or sound file (service.Spectrogram): the PNG once drawn,
// which like a blob may be cached for good, as the page's address of it
// carries its recipe's rev (?r=); else, after the wait, 202 and its state.
func (s *Server) spectrogram(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	tile, err := number("tile", q.Get("tile"), 0)
	if err != nil {
		return err
	}
	seconds, err := strconv.ParseFloat(q.Get("s"), 64)
	if err != nil {
		return badRequest("s must be a power of two from 0.5 to 64")
	}
	d, err := s.svc.Spectrogram(r.Context(), r.PathValue("hash"), int(tile), seconds)
	if err != nil {
		return err
	}
	if d.State == "done" {
		return s.svc.ServeBlob(w, r, d.Output, "spectrogram.png")
	}
	sendJSON(w, http.StatusAccepted, struct {
		State string `json:"state"`
		Error string `json:"error,omitempty"`
	}{d.State, d.Error})
	return nil
}

// mediaAssetRoutes adds to mux, the routes under /api/assets/<slug>/-/
// (assetRoutes), the video and sound viewers' own: the stats of a
// version's video or sound file.
func (s *Server) mediaAssetRoutes(mux *http.ServeMux) {
	mux.Handle("GET /versions/{n}/media-stats", handle(s.mediaStats))
}

// mediaStats answers the stats of version n's video or sound file of
// ?role= named ?name= (the role's first when left out), with the change
// since the version before (service.MediaStats).
func (s *Server) mediaStats(w http.ResponseWriter, r *http.Request) error {
	n, err := versionOf(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	stats, err := s.svc.MediaStats(r.Context(), projectOf(r), r.PathValue("slug"), n, q.Get("role"), q.Get("name"))
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, stats)
	return nil
}
