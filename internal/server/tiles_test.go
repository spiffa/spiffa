package server

import (
	"archive/zip"
	"bytes"
	"net/http"
	"testing"

	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/store"
)

// madeTiles stores a zip with an image.dzi and one tile as the image-tiles
// of the blob source, done, as the queue leaves them, and returns the
// zip's hash.
func (s *testServer) madeTiles(source string, dzi, tile []byte) string {
	s.t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range map[string][]byte{"image.dzi": dzi, "image_files/0/0_0.webp": tile} {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			s.t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			s.t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		s.t.Fatal(err)
	}
	fs, err := files.Open(s.cfg.Home)
	if err != nil {
		s.t.Fatal(err)
	}
	out, err := fs.IngestReader(s.t.Context(), bytes.NewReader(buf.Bytes()), "tiles.zip", int64(buf.Len()))
	if err != nil {
		s.t.Fatal(err)
	}
	key := store.DerivativeKey{Source: source, Recipe: "image-tiles", Rev: 1}
	err = s.st.Write(s.t.Context(), func(tx *store.Tx) error {
		if _, err := tx.EnqueueDerivative(store.Derivative{DerivativeKey: key, Lane: "vips"}); err != nil {
			return err
		}
		if _, err := tx.ClaimDerivative("vips", store.Now()); err != nil {
			return err
		}
		return tx.FinishDerivative(key, out, "test")
	})
	if err != nil {
		s.t.Fatal(err)
	}
	return out.Hash
}

// The tiles route serves the entries of a done image-tiles zip, on both
// listeners: a paired device gets them remotely, an unpaired one a
// 401; any other blob, the picture itself included, and an entry the zip
// lacks are a 404.
func TestTileRouteRefusesOtherBlobs(t *testing.T) {
	s := newTestServer(t)
	source := s.publishImage("sheet").Files[0].Hash
	dzi, tile := []byte(`<?xml version="1.0"?><Image TileSize="510" Overlap="1" Format="webp"/>`), []byte("RIFF tile")
	zipHash := s.madeTiles(source, dzi, tile)

	res, body := s.do(http.MethodGet, "/api/tiles/"+zipHash+"/image.dzi", nil)
	if res.StatusCode != http.StatusOK || !bytes.Equal(body, dzi) || res.Header.Get("Cache-Control") != "private, max-age=31536000, immutable" {
		t.Errorf("image.dzi: %d %q %v", res.StatusCode, body, res.Header)
	}
	// serving image.dzi notes the tiles' use, so a collection keeps them
	if d, err := s.st.Derivative(t.Context(), store.DerivativeKey{Source: source, Recipe: "image-tiles", Rev: 1}); err != nil || d.LastUsed == "" {
		t.Errorf("the tiles once image.dzi was served: %+v, %v; want their use noted", d, err)
	}
	for _, path := range []string{"/api/tiles/" + source + "/image.dzi", "/api/tiles/" + zipHash + "/image_files/0/1_0.webp"} {
		if res, body := s.do(http.MethodGet, path, nil); res.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: %d %s, want 404", path, res.StatusCode, body)
		}
	}
	if e := s.errorOf(http.MethodGet, "/api/tiles/abc/image.dzi", nil, http.StatusNotFound); e == "" {
		t.Error("a hash that is not one: no error")
	}

	paired := s.device("203.0.113.7")
	if msg := paired.errorOf(http.MethodGet, "/api/tiles/"+zipHash+"/image_files/0/0_0.webp", nil, http.StatusUnauthorized); msg != notPaired {
		t.Errorf("an unpaired device: %q, want %q", msg, notPaired)
	}
	paired.pair("paired")
	res, body = paired.do(http.MethodGet, "/api/tiles/"+zipHash+"/image_files/0/0_0.webp", nil)
	if res.StatusCode != http.StatusOK || !bytes.Equal(body, tile) || res.Header.Get("ETag") != `"`+zipHash+`/image_files/0/0_0.webp"` {
		t.Errorf("a paired device's tile: %d %q %v", res.StatusCode, body, res.Header)
	}
}
