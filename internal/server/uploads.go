package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/tus/tusd/v2/pkg/filelocker"
	"github.com/tus/tusd/v2/pkg/filestore"
	"github.com/tus/tusd/v2/pkg/handler"
	"golang.org/x/exp/slog"

	"github.com/spiffa/spiffa/internal/files"
)

// The owner's files go to Spiffa through tus (resumable uploads) at
// /api/uploads on both listeners: a file is sent in PATCHes that resume
// where a dropped one stopped, and once every byte is there it is moved
// into the store. Partial uploads wait in <home>/tmp/uploads, where they
// survive a restart.

// requestBodyMax is the most one tus request's body may carry.
const requestBodyMax = 64 << 20

// newTus is the one tus handler of both listeners, on the uploads folder
// of the server's home, which it makes. It answers on paths with
// /api/uploads stripped (uploads).
func (s *Server) newTus() (http.Handler, error) {
	dir := files.UploadsDir(s.cfg.Home)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("creating %s: %w", dir, err)
	}
	composer := handler.NewStoreComposer()
	filestore.New(dir).UseIn(composer)
	filelocker.New(dir).UseIn(composer)
	h, err := handler.NewHandler(handler.Config{
		// tusd builds Location from it
		BasePath:             "/api/uploads/",
		StoreComposer:        composer,
		MaxSize:              s.cfg.UploadMax,
		DisableDownload:      true,
		DisableConcatenation: true,
		// uploads sets the only forwarded header tusd reads
		RespectForwardedHeaders: true,
		Cors:                    &handler.CorsConfig{Disable: true},
		// tusd logs through x/exp's slog; its warnings and errors go to
		// Spiffa's log
		Logger:                    slog.New(slog.NewTextHandler(logLines{}, &slog.HandlerOptions{Level: slog.LevelWarn})),
		PreUploadCreateCallback:   refuseUpload,
		PreFinishResponseCallback: s.storeUpload,
	})
	if err != nil {
		return nil, fmt.Errorf("making the tus handler: %w", err)
	}
	return http.StripPrefix("/api/uploads", h), nil
}

// uploadRoutes adds to mux, the routes of both listeners (callerRoutes),
// tus at /api/uploads and under it.
func (s *Server) uploadRoutes(mux *http.ServeMux) {
	uploads := s.uploads()
	mux.Handle("/api/uploads", uploads)
	mux.Handle("/api/uploads/", uploads)
}

// uploads is tus for the owner only. No forwarded header a client sends
// reaches tus: on the remote listener Spiffa says https itself, so Location
// is https://<remote address>/api/uploads/<id> there, and
// http://<Host>/api/uploads/<id> locally. One request's body is cut at
// requestBodyMax, which tus answers with 413 and keeps what arrived.
func (s *Server) uploads() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := s.svc.MayUpload(whoOf(r)); err != nil {
			fail(w, r, err)
			return
		}
		for _, name := range []string{"X-Forwarded-Host", "X-Forwarded-Proto", "Forwarded"} {
			r.Header.Del(name)
		}
		if s.atRemote(r) {
			r.Header.Set("X-Forwarded-Proto", "https")
		}
		r.Body = http.MaxBytesReader(w, r.Body, requestBodyMax)
		s.tus.ServeHTTP(w, r)
	})
}

// refuseUpload refuses an upload without its name, with a name that is
// not a plain file name of at most 255 bytes, or without its length.
func refuseUpload(hook handler.HookEvent) (handler.HTTPResponse, handler.FileInfoChanges, error) {
	name := hook.Upload.MetaData["name"]
	switch {
	case name == "":
		return handler.HTTPResponse{}, handler.FileInfoChanges{}, handler.NewError("ERR_UPLOAD_NAME_MISSING", "an upload needs its name", http.StatusBadRequest)
	case len(name) > 255 || strings.Contains(name, "/"):
		return handler.HTTPResponse{}, handler.FileInfoChanges{}, handler.NewError("ERR_UPLOAD_NAME_INVALID", "a file name is at most 255 bytes and has no /", http.StatusBadRequest)
	case hook.Upload.SizeIsDeferred:
		return handler.HTTPResponse{}, handler.FileInfoChanges{}, handler.NewError("ERR_UPLOAD_LENGTH_MISSING", "an upload needs its length", http.StatusBadRequest)
	}
	return handler.HTTPResponse{}, handler.FileInfoChanges{}, nil
}

// storeUpload moves a finished upload into the store as its caller's file
// (service.FinishUpload), removes its .info and answers the blob in the
// header Spiffa-Blob. A file the store cannot take is a 500 that leaves the
// upload as it is, for GC: tus never finishes an upload twice, so the
// page deletes it and uploads the file afresh. Storing has a bound of its
// own: a slow body may have spent the request's (door), and with it the
// hook's context, before the last byte arrived.
func (s *Server) storeUpload(hook handler.HookEvent) (handler.HTTPResponse, error) {
	up := hook.Upload
	ctx, cancel := context.WithTimeout(context.WithoutCancel(hook.Context), requestTimeout)
	defer cancel()
	b, err := s.svc.FinishUpload(ctx, whoIn(ctx), up.Storage[filestore.StorageKeyPath], up.MetaData["name"])
	if err != nil {
		status, msg := statusOf(err)
		if status == http.StatusInternalServerError {
			log.Printf("storing upload %s: %v", up.ID, err)
		}
		return handler.HTTPResponse{}, handler.NewError("ERR_UPLOAD_NOT_STORED", msg, status)
	}
	// the file is stored; an .info left behind is GC's
	if err := os.Remove(up.Storage[filestore.StorageKeyInfoPath]); err != nil {
		log.Printf("removing upload %s's info: %v", up.ID, err)
	}
	header, err := json.Marshal(b)
	if err != nil {
		return handler.HTTPResponse{}, err
	}
	return handler.HTTPResponse{Header: handler.HTTPHeader{"Spiffa-Blob": string(header)}}, nil
}

// logLines passes tusd's log lines to the log Spiffa's lines go to.
type logLines struct{}

func (logLines) Write(p []byte) (int, error) {
	log.Print(string(p))
	return len(p), nil
}
