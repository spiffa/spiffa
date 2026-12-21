package store

import (
	"context"
	"encoding/json"
	"fmt"
)

// SetFilePicture records what a version file's bytes are as a picture
// (files.ImageInfo): its MIME type, as its bytes say, its size in pixels
// upright, as meta.pixels [w, h], and its EXIF orientation, as
// meta.orientation (1 for none), merged into the file's meta. A file that
// is not there is an ErrNotFound.
func (tx *Tx) SetFilePicture(fileID int64, mime string, w, h, orientation int) error {
	if mime == "" || w <= 0 || h <= 0 || orientation < 1 || orientation > 8 {
		return invalidf("a picture needs its type, a size above 0 and an orientation from 1 to 8, not %q %d × %d, %d", mime, w, h, orientation)
	}
	res, err := tx.tx.ExecContext(tx.ctx, `UPDATE version_files SET mime = ?,
		meta = json_set(meta, '$.pixels', json_array(?, ?), '$.orientation', ?) WHERE id = ?`, mime, w, h, orientation, fileID)
	if err != nil {
		return fmt.Errorf("recording file %d's picture: %w", fileID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("recording file %d's picture: %w", fileID, err)
	}
	if n == 0 {
		return fmt.Errorf("file %d: %w", fileID, ErrNotFound)
	}
	return nil
}

// UnturnedPictures are the version files whose size Spiffa recorded
// (meta.pixels) before it recorded pictures' orientations (no
// meta.orientation), as stored and not upright, and whose bytes it holds:
// the ones service.TurnPicturesUpright reads again.
func (s *Store) UnturnedPictures(ctx context.Context) ([]File, error) {
	return s.files(ctx, `json_type(f.meta, '$.pixels') IS NOT NULL AND json_type(f.meta, '$.orientation') IS NULL
		AND f.blob_hash IS NOT NULL`)
}

// SetThreadAnchor replaces a thread's anchor, as Spiffa moves it to another
// frame of the same file (service.TurnPicturesUpright); it emits nothing.
func (tx *Tx) SetThreadAnchor(threadID string, anchor json.RawMessage) error {
	if !json.Valid(anchor) {
		return invalidf("the anchor is not JSON")
	}
	if err := tx.exec("UPDATE threads SET anchor = ? WHERE id = ?", string(anchor), threadID); err != nil {
		return fmt.Errorf("moving thread %s's anchor: %w", threadID, err)
	}
	return nil
}

// SetCommentData replaces a comment's data, as Spiffa moves a Screenshot's
// pins to another frame of the pictures they are on
// (service.TurnPicturesUpright); it emits nothing.
func (tx *Tx) SetCommentData(commentID string, data json.RawMessage) error {
	if !json.Valid(data) {
		return invalidf("the comment's data is not JSON")
	}
	if err := tx.exec("UPDATE comments SET data = ? WHERE id = ?", string(data), commentID); err != nil {
		return fmt.Errorf("moving comment %s's pins: %w", commentID, err)
	}
	return nil
}

// DropDerivativesBelow drops the derived files of recipe made from the
// blob source at a rev below rev, in any state, so none of them is shown
// while the current rev's is made; a collection removes their files.
func (tx *Tx) DropDerivativesBelow(source, recipe string, rev int) error {
	key, err := blobKey(source)
	if err != nil {
		return err
	}
	if err := tx.exec("DELETE FROM derivatives WHERE source_hash = ? AND recipe = ? AND recipe_rev < ?", key, recipe, rev); err != nil {
		return fmt.Errorf("dropping %s of %s below rev %d: %w", recipe, source, rev, err)
	}
	return nil
}
