package service

import (
	"context"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/store"
)

// MayUpload refuses a caller who may not upload files through tus: only
// the owner may. The server asks before tus reads a request.
func (s *Service) MayUpload(who Who) error {
	return ownerOnly(who, "upload files")
}

// FinishUpload stores a finished tus upload, the file at path under the
// home's tmp folder, as the owner's file called name, as Upload stores a
// file sent in one request: the file is moved into the store, not copied
// (files.IngestOwned), and its blob is recorded, touched now.
func (s *Service) FinishUpload(ctx context.Context, who Who, path, name string) (api.Blob, error) {
	if err := s.MayUpload(who); err != nil {
		return api.Blob{}, err
	}
	release := s.fs.Hold()
	defer release()
	b, err := s.fs.IngestOwned(ctx, path, name)
	if err != nil {
		return api.Blob{}, err
	}
	if err := s.st.Write(ctx, func(tx *store.Tx) error { return tx.AddBlob(b) }); err != nil {
		return api.Blob{}, err
	}
	return api.Blob{Hash: b.Hash, Size: b.Size, MIME: b.MIME}, nil
}
