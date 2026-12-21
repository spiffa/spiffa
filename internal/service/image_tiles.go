package service

import (
	"errors"
	"io/fs"
	"net/http"

	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/store"
)

// dziEntry is the entry of a picture's zoom tiles a viewer reads first, the
// pyramid's description.
const dziEntry = "image.dzi"

// ServeTile answers a request for the entry named entry, such as image.dzi
// or a tile, of a picture's zoom tiles, the zip blob hash
// (files.Files.ServeZipEntry). hash must be the output of a done
// image-tiles: no other blob is served this way. Serving image.dzi notes
// the tiles' use, at most once an hour, so the collection keeps tiles a
// viewer opens.
func (s *Service) ServeTile(w http.ResponseWriter, r *http.Request, hash, entry string) error {
	missing := notFoundf("no zoom tile %s in %s", entry, hash)
	if !files.ValidHash(hash) {
		return missing
	}
	d, err := s.st.MadeAs(r.Context(), derive.TilesRecipe, hash)
	if errors.Is(err, store.ErrNotFound) {
		return missing
	}
	if err != nil {
		return err
	}
	err = s.fs.ServeZipEntry(w, r, hash, entry)
	if errors.Is(err, fs.ErrNotExist) {
		return missing
	}
	if err == nil && entry == dziEntry {
		s.touch(r.Context(), d.DerivativeKey)
	}
	return err
}
