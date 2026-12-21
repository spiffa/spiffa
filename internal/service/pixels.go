package service

import (
	"cmp"
	"context"
	"errors"
	"log"

	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/store"
)

// namesPicture tells whether a version file is a picture Spiffa reads, by its
// name's type or its row's (files.IsPictureType): a JPEG named .png too.
func namesPicture(f store.File) bool {
	return files.IsPictureType(f.MIME) || files.IsPictureType(files.MIMEFor(f.Name))
}

// pictureOf is a version file's type and its size upright as a picture
// (files.Picture). A row that has meta.pixels (derive.Pixels) answers from
// the row. Any other, such as one written before Spiffa recorded sizes (an
// older build's publish, the import), is read from its blob
// (files.ImageInfo), and its row gets the type, the size and the
// orientation (SetFilePicture), so the next read need not decode it. A file
// Spiffa holds no bytes of, or cannot read as a picture, is a
// store.ErrInvalid and stays as it is; one it cannot read is logged, once
// per row.
func (s *Service) pictureOf(ctx context.Context, f store.File) (mime string, w, h int, err error) {
	if w, h, ok := derive.Pixels(f.Meta); ok {
		return f.MIME, w, h, nil
	}
	if f.Hash == "" {
		return "", 0, 0, invalidf("Spiffa holds no bytes of %s", f.Name)
	}
	p, err := files.ImageInfo(s.fs.Path(f.Hash))
	if err != nil {
		if _, logged := s.undecodable.LoadOrStore(f.ID, true); !logged {
			log.Printf("%s (file %d) is no picture Spiffa reads (%v): it keeps no size", f.Name, f.ID, cmp.Or(errors.Unwrap(err), err))
		}
		return "", 0, 0, invalidf("%s is no picture Spiffa reads", f.Name)
	}
	err = s.st.Write(ctx, func(tx *store.Tx) error { return tx.SetFilePicture(f.ID, p.MIME, p.W, p.H, p.Orientation) })
	if err != nil {
		return "", 0, 0, err
	}
	return p.MIME, p.W, p.H, nil
}

// withPictures is a version's files, rows, with the type and size of each
// picture whose row has no size yet filled in (pictureOf), so the files a
// read answers and its extras (fileExtras) see them. A picture Spiffa cannot
// read stays as it is.
func (s *Service) withPictures(ctx context.Context, versionID string, rows []store.File) ([]store.File, error) {
	filled := false
	for _, f := range rows {
		if _, _, ok := derive.Pixels(f.Meta); ok || f.Hash == "" || !namesPicture(f) {
			continue
		}
		_, _, _, err := s.pictureOf(ctx, f)
		switch {
		case err == nil:
			filled = true
		case !errors.Is(err, store.ErrInvalid):
			return nil, err
		}
	}
	if !filled {
		return rows, nil
	}
	return s.st.Files(ctx, versionID)
}

// sniffPictures are what each of a publish's files whose bytes are a
// picture is (files.ImageInfo), by its place in list; the type is "" for
// any other file.
func (s *Service) sniffPictures(list []store.File) []files.Picture {
	out := make([]files.Picture, len(list))
	for i, f := range list {
		if p, err := files.ImageInfo(s.fs.Path(f.Hash)); err == nil {
			out[i] = p
		}
	}
	return out
}
